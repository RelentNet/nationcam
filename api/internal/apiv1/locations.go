package apiv1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

const (
	scopeReadLocations  = "read:locations"
	scopeWriteLocations = "write:locations"
)

// Location is a location as the API shows it: a place that holds cameras.
type Location struct {
	ID          int32        `json:"id"`
	AccountID   *int32       `json:"account_id,omitempty" doc:"The account the location belongs to; absent for one NationCam runs itself"`
	Name        string       `json:"name"`
	Slug        string       `json:"slug" doc:"The location's name in web addresses"`
	Description string       `json:"description" doc:"Plain text; may be empty"`
	Status      string       `json:"status" enum:"pending,approved,rejected" doc:"Where the location is in review. Only an approved location is shown publicly"`
	ReviewNote  string       `json:"review_note,omitempty" doc:"What the reviewer wrote, if anything"`
	Visibility  string       `json:"visibility" enum:"public,private" doc:"private: only the account's members can see the location and watch its cameras"`
	State       CameraState  `json:"state" doc:"The US state the location is in"`
	Address     string       `json:"address" doc:"Street address; may be empty"`
	Coordinates *Coordinates `json:"coordinates,omitempty" doc:"Where it is on the map; these also turn on the weather panel. Absent if not set"`
	Host        *Host        `json:"host,omitempty" doc:"Who hosts the cameras here. Absent if not set"`
	CameraCount int32        `json:"camera_count" doc:"How many cameras are at the location, in any status"`
	// Read-only for the account: only staff set it.
	ProjectEndDate string    `json:"project_end_date,omitempty" format:"date" doc:"The day the project at this location ends, as YYYY-MM-DD; it decides how long photos are kept on a plan that counts from the end of the project. Absent if not set: the account's own date is used. Only NationCam staff set it" example:"2027-03-31"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Coordinates is a point on the map.
type Coordinates struct {
	Lat float64 `json:"lat" minimum:"-90" maximum:"90"`
	Lng float64 `json:"lng" minimum:"-180" maximum:"180"`
}

// Host is who hosts a location's cameras.
type Host struct {
	Name  string `json:"name,omitempty" maxLength:"200"`
	URL   string `json:"url,omitempty" maxLength:"500" doc:"The host's website: an http or https address"`
	Since string `json:"since,omitempty" format:"date" doc:"The day the host joined, as YYYY-MM-DD" example:"2024-05-01"`
}

// State is a US state a location can be in.
type State struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

func location(r db.ListLocationsV1Row) Location {
	l := Location{
		ID: r.SublocationID, AccountID: r.AccountID, Name: r.Name, Slug: r.Slug, Description: r.Description,
		Status: r.Status, ReviewNote: r.ReviewNote, Visibility: r.Visibility,
		State:   CameraState{ID: r.StateID, Name: r.StateName, Slug: r.StateSlug},
		Address: r.Address, CameraCount: r.CameraCount, ProjectEndDate: dateString(r.ProjectEndDate),
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
	if r.Lat.Valid && r.Lng.Valid {
		l.Coordinates = &Coordinates{Lat: r.Lat.Float64, Lng: r.Lng.Float64}
	}
	if r.HostName != "" || r.HostUrl != "" || r.HostSince.Valid {
		l.Host = &Host{Name: r.HostName, URL: r.HostUrl}
		if r.HostSince.Valid {
			l.Host.Since = r.HostSince.Time.Format(time.DateOnly)
		}
	}
	return l
}

// ── A field that can be left out, set, or set to null ────────────────

// optional is a request field with three states: left out (leave the value
// alone), null (clear it), or a value (replace it). Go's JSON decoding alone
// cannot tell the first two apart.
type optional[T any] struct {
	Sent  bool
	Null  bool
	Value T
}

func (o *optional[T]) UnmarshalJSON(b []byte) error {
	o.Sent = true
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		o.Null = true
		return nil
	}
	return json.Unmarshal(b, &o.Value)
}

// Schema documents the field as its value's schema, or null.
func (o optional[T]) Schema(r huma.Registry) *huma.Schema {
	s := *huma.SchemaFromType(r, reflect.TypeOf(o.Value))
	s.Nullable = true
	return &s
}

// ── Who sees which locations ─────────────────────────────────────────

// viewOf says how the caller sees an account's rows: ok false if not at all
// (the account is then not shown to exist), otherwise pickedFor is their user
// id when they are a restricted viewer and "" when they see everything.
func viewOf(ctx context.Context, store Store, accountID *int32) (pickedFor string, ok bool, err error) {
	p := caller(ctx)
	switch {
	case p.Kind == "token":
		return "", accountID != nil && *accountID == p.AccountID, nil
	case p.Admin:
		return "", true, nil
	case accountID == nil:
		return "", false, nil
	}
	m, err := store.GetAccountMember(ctx, db.GetAccountMemberParams{AccountID: *accountID, UserID: p.UserID})
	if isNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if m.Role != "admin" && !m.AllCameras {
		return p.UserID, true, nil
	}
	return "", true, nil
}

// oneLocation loads a location the caller may see; anything else is 404.
func oneLocation(ctx context.Context, store Store, id int32) (db.ListLocationsV1Row, error) {
	none := db.ListLocationsV1Row{}
	arg := db.ListLocationsV1Params{LocationID: &id, RowLimit: 1}
	for pass := 0; ; pass++ {
		rows, err := store.ListLocationsV1(ctx, arg)
		if err != nil {
			return none, fail(ctx, http.StatusInternalServerError, "location lookup failed", err)
		}
		if len(rows) == 0 {
			return none, fail(ctx, http.StatusNotFound, "location not found")
		}
		if pass == 1 {
			return rows[0], nil
		}
		picked, ok, err := viewOf(ctx, store, rows[0].AccountID)
		if err != nil {
			return none, fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
		}
		if !ok {
			return none, fail(ctx, http.StatusNotFound, "location not found")
		}
		if picked == "" {
			return rows[0], nil
		}
		arg.PickedFor = picked // a restricted viewer: ask again, narrowed
	}
}

// writableLocation loads a location the caller may change.
func writableLocation(ctx context.Context, store Store, id int32) (db.ListLocationsV1Row, error) {
	row, err := oneLocation(ctx, store, id)
	if err != nil || row.AccountID == nil { // only staff see one with no account
		return row, err
	}
	return row, mayWriteAccount(ctx, store, *row.AccountID)
}

// ── Checking what was written ────────────────────────────────────────

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

func pgFloat(v *float64) pgtype.Float8 {
	if v == nil {
		return pgtype.Float8{}
	}
	return pgtype.Float8{Float64: *v, Valid: true}
}

// hostColumns checks a host and turns it into its three columns; nil clears
// all three.
func hostColumns(ctx context.Context, h *Host) (name, link string, since pgtype.Date, err error) {
	if h == nil {
		return "", "", pgtype.Date{}, nil
	}
	name, link = strings.TrimSpace(h.Name), strings.TrimSpace(h.URL)
	if link != "" {
		if !IsHTTPURL(link) {
			return "", "", since, invalid(ctx, "body.host.url", "must be an http or https address")
		}
	}
	if h.Since != "" {
		t, perr := time.Parse(time.DateOnly, h.Since)
		if perr != nil {
			return "", "", since, invalid(ctx, "body.host.since", "must be a date, YYYY-MM-DD")
		}
		since = pgtype.Date{Time: t, Valid: true}
	}
	return name, link, since, nil
}

// ── Operations ───────────────────────────────────────────────────────

type listLocationsInput struct {
	AccountID int32  `path:"account_id" minimum:"1" doc:"The account"`
	Limit     int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"How many to return"`
	Cursor    string `query:"cursor" doc:"The next_cursor of the previous page; leave out for the first page"`
}

type listLocationsOutput struct {
	Body struct {
		Data       []Location `json:"data"`
		NextCursor string     `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

type locationPath struct {
	LocationID int32 `path:"location_id" minimum:"1" doc:"The location"`
}

type locationOutput struct{ Body Location }

type createLocationInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	Body      struct {
		Name        string       `json:"name" minLength:"1" maxLength:"120"`
		StateID     int32        `json:"state_id" minimum:"1" doc:"The US state it is in; see the states list"`
		Description string       `json:"description,omitempty" maxLength:"2000" doc:"Plain text"`
		Address     string       `json:"address,omitempty" maxLength:"500"`
		Coordinates *Coordinates `json:"coordinates,omitempty"`
		Host        *Host        `json:"host,omitempty"`
		Visibility  string       `json:"visibility,omitempty" enum:"public,private" doc:"Who can see the location and its cameras. Left out: private on an account that pays for private cameras, public on any other. private is refused (403) on an account that does not pay for it. It cannot be changed afterwards except by NationCam staff"`
	}
}

type createLocationOutput struct {
	Location string `header:"Location"`
	Body     Location
}

type updateLocationInput struct {
	LocationID int32 `path:"location_id" minimum:"1" doc:"The location"`
	Body       struct {
		Name        *string               `json:"name,omitempty" minLength:"1" maxLength:"120"`
		StateID     *int32                `json:"state_id,omitempty" minimum:"1"`
		Description *string               `json:"description,omitempty" maxLength:"2000" doc:"An empty string clears it"`
		Address     *string               `json:"address,omitempty" maxLength:"500" doc:"An empty string clears it"`
		Coordinates optional[Coordinates] `json:"coordinates,omitempty" doc:"Replaces both numbers; null removes the location from the map"`
		Host        optional[Host]        `json:"host,omitempty" doc:"Replaces the whole host; null clears it"`
	}
}

type listStatesOutput struct {
	Body struct {
		Data []State `json:"data"`
	}
}

func registerLocations(api huma.API, d Deps) {
	store := d.Store
	tags := []string{"Locations"}

	reread := func(ctx context.Context, id int32) (Location, error) {
		rows, err := store.ListLocationsV1(ctx, db.ListLocationsV1Params{LocationID: &id, RowLimit: 1})
		if err != nil || len(rows) == 0 {
			return Location{}, fail(ctx, http.StatusInternalServerError, "location lookup failed", err)
		}
		return location(rows[0]), nil
	}
	changed := func(ctx context.Context) {
		if d.CatalogChanged != nil {
			d.CatalogChanged(ctx)
		}
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-states",
		Method:      http.MethodGet,
		Path:        "/states",
		Summary:     "List the US states",
		Description: "Every state a location can be in, by name. Needs a credential but no particular scope.",
		Tags:        tags,
		Security:    requires(),
	}, func(ctx context.Context, _ *struct{}) (*listStatesOutput, error) {
		rows, err := store.ListStatesV1(ctx)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "state list failed", err)
		}
		out := &listStatesOutput{}
		out.Body.Data = make([]State, len(rows))
		for i, r := range rows {
			out.Body.Data[i] = State{ID: r.StateID, Name: r.Name, Slug: r.Slug}
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-account-locations",
		Method:      http.MethodGet,
		Path:        "/accounts/{account_id}/locations",
		Summary:     "List an account's locations",
		Description: "The account's locations in every status, oldest first. A token sees all of them, as do an account admin and a viewer of all cameras; " +
			"a restricted viewer sees only the locations that hold a camera picked for them.",
		Tags:     tags,
		Security: requires(scopeReadLocations),
	}, func(ctx context.Context, in *listLocationsInput) (*listLocationsOutput, error) {
		picked, ok, err := viewOf(ctx, store, &in.AccountID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
		}
		if !ok {
			return nil, fail(ctx, http.StatusNotFound, "account not found")
		}
		after, err := decodeCursor(ctx, in.Cursor)
		if err != nil {
			return nil, err
		}
		limit := in.Limit
		if limit == 0 {
			limit = defaultPageSize
		}
		rows, err := store.ListLocationsV1(ctx, db.ListLocationsV1Params{
			AccountID: &in.AccountID, PickedFor: picked, AfterID: after, RowLimit: int32(limit) + 1,
		})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "location list failed", err)
		}
		out := &listLocationsOutput{}
		if len(rows) > limit {
			rows = rows[:limit]
			out.Body.NextCursor = encodeCursor(rows[limit-1].SublocationID)
		}
		out.Body.Data = make([]Location, len(rows))
		for i, r := range rows {
			out.Body.Data[i] = location(r)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-location",
		Method:      http.MethodGet,
		Path:        "/locations/{location_id}",
		Summary:     "Get a location",
		Description: "One location the caller may see. A location in another account answers 404, the same as one that does not exist.",
		Tags:        tags,
		Security:    requires(scopeReadLocations),
	}, func(ctx context.Context, in *locationPath) (*locationOutput, error) {
		row, err := oneLocation(ctx, store, in.LocationID)
		if err != nil {
			return nil, err
		}
		return &locationOutput{Body: location(row)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "create-account-location",
		Method:        http.MethodPost,
		Path:          "/accounts/{account_id}/locations",
		Summary:       "Add a location",
		DefaultStatus: http.StatusCreated,
		Description: "Adds a location to the account. A public location is `pending`: it is not shown publicly until NationCam has reviewed it. Cameras can be added to it straight away. " +
			"On an account that pays for private cameras a location is `private` unless `visibility: public` is sent, and a private one is `approved` at once with no review: only the account's members see it, it is on no public page, and only NationCam staff can make it public. " +
			"`visibility: private` on any other account answers 403. An account that has not been paid for yet, or is frozen for non-payment, cannot add a location (403).",
		Tags:     tags,
		Security: requires(scopeWriteLocations),
	}, func(ctx context.Context, in *createLocationInput) (*createLocationOutput, error) {
		if err := mayWriteAccount(ctx, store, in.AccountID); err != nil {
			return nil, err
		}
		rule, err := d.creating(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		row, refusal := rule.Location(in.Body.Visibility)
		if refusal != "" {
			return nil, fail(ctx, http.StatusForbidden, refusal)
		}
		name := strings.TrimSpace(in.Body.Name)
		if name == "" {
			return nil, invalid(ctx, "body.name", "must not be blank")
		}
		hostName, hostURL, hostSince, err := hostColumns(ctx, in.Body.Host)
		if err != nil {
			return nil, err
		}
		// A location NationCam turned down on this account before is held
		// for a review instead of going live.
		if row, err = billing.Reviewed(ctx, store, in.AccountID, billing.BlockLocation, plans.LocationKey(name), row); err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "review block lookup failed", err)
		}
		arg := db.CreateOwnerSublocationParams{
			Name: name, Description: strings.TrimSpace(in.Body.Description), StateID: in.Body.StateID,
			Address:  strings.TrimSpace(in.Body.Address),
			HostName: hostName, HostUrl: hostURL, HostSince: hostSince,
			OwnerID: actor(caller(ctx)), AccountID: &in.AccountID,
			Status: row.Status, Visibility: row.Visibility, AutoApproved: row.AutoApproved,
			ReviewReason: row.ReviewReason,
		}
		if c := in.Body.Coordinates; c != nil {
			arg.Lat, arg.Lng = pgFloat(&c.Lat), pgFloat(&c.Lng)
		}
		id, err := store.CreateOwnerSublocation(ctx, arg)
		if isForeignKeyViolation(err) {
			return nil, invalid(ctx, "body.state_id", "is not a state; see the states list")
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "location insert failed", err)
		}
		changed(ctx)
		loc, err := reread(ctx, id)
		if err != nil {
			return nil, err
		}
		d.emit(ctx, &in.AccountID, "location.created", loc)
		return &createLocationOutput{Location: fmt.Sprintf("%s/locations/%d", PublicPath, id), Body: loc}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-location",
		Method:      http.MethodPatch,
		Path:        "/locations/{location_id}",
		Summary:     "Edit a location",
		Description: "Changes the fields given; a field left out is left alone. `coordinates` and `host` are each replaced whole, and null clears them. " +
			"The status, the visibility and the account are not changed here.",
		Tags:     tags,
		Security: requires(scopeWriteLocations),
	}, func(ctx context.Context, in *updateLocationInput) (*locationOutput, error) {
		row, err := writableLocation(ctx, store, in.LocationID)
		if err != nil {
			return nil, err
		}
		b := in.Body
		if b.Name == nil && b.StateID == nil && b.Description == nil && b.Address == nil && !b.Coordinates.Sent && !b.Host.Sent {
			return nil, invalid(ctx, "body", "give at least one field to change")
		}
		arg := db.UpdateOwnerSublocationParams{
			SublocationID: row.SublocationID, Name: row.Name, Description: row.Description, StateID: row.StateID,
			Address: row.Address, Lat: row.Lat, Lng: row.Lng,
			HostName: row.HostName, HostUrl: row.HostUrl, HostSince: row.HostSince,
		}
		if b.Name != nil {
			if arg.Name = strings.TrimSpace(*b.Name); arg.Name == "" {
				return nil, invalid(ctx, "body.name", "must not be blank")
			}
		}
		if b.StateID != nil {
			arg.StateID = *b.StateID
		}
		if b.Description != nil {
			arg.Description = strings.TrimSpace(*b.Description)
		}
		if b.Address != nil {
			arg.Address = strings.TrimSpace(*b.Address)
		}
		if b.Coordinates.Sent {
			arg.Lat, arg.Lng = pgtype.Float8{}, pgtype.Float8{}
			if !b.Coordinates.Null {
				arg.Lat, arg.Lng = pgFloat(&b.Coordinates.Value.Lat), pgFloat(&b.Coordinates.Value.Lng)
			}
		}
		if b.Host.Sent {
			var h *Host
			if !b.Host.Null {
				h = &b.Host.Value
			}
			if arg.HostName, arg.HostUrl, arg.HostSince, err = hostColumns(ctx, h); err != nil {
				return nil, err
			}
		}
		err = store.UpdateOwnerSublocation(ctx, arg)
		if isForeignKeyViolation(err) {
			return nil, invalid(ctx, "body.state_id", "is not a state; see the states list")
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "location update failed", err)
		}
		changed(ctx)
		loc, err := reread(ctx, row.SublocationID)
		if err != nil {
			return nil, err
		}
		d.emit(ctx, row.AccountID, "location.updated", loc)
		return &locationOutput{Body: loc}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "delete-location",
		Method:        http.MethodDelete,
		Path:          "/locations/{location_id}",
		Summary:       "Delete a location",
		DefaultStatus: http.StatusNoContent,
		Description:   "Removes a location that has no cameras. One that still has cameras, in any status, answers 409: delete those first. This cannot be undone.",
		Tags:          tags,
		Security:      requires(scopeWriteLocations),
	}, func(ctx context.Context, in *locationPath) (*struct{}, error) {
		row, err := writableLocation(ctx, store, in.LocationID)
		if err != nil {
			return nil, err
		}
		id := row.SublocationID
		if err := d.deleteEmptyLocation(ctx, id, "delete them first"); err != nil {
			return nil, err
		}
		changed(ctx)
		d.emit(ctx, row.AccountID, "location.deleted", map[string]any{"id": id, "name": row.Name})
		return nil, nil
	})
}

// deleteEmptyLocation removes a location that holds no camera, and answers
// 409 while it holds any, in any status. hint ends the 409's message with
// what the caller can do about it.
//
// The rule is not a courtesy. A camera's location is ON DELETE SET NULL and a
// camera with no location is public on its own status and visibility, so
// deleting a private, pending or rejected location from under its cameras
// would publish every active one. The count and the delete therefore run in
// one transaction with the location row locked: adding a camera to it needs a
// key-share lock on that row, so none can appear in between.
func (d Deps) deleteEmptyLocation(ctx context.Context, id int32, hint string) error {
	return d.Tx(ctx, func(q Store) error {
		if _, err := q.LockSublocation(ctx, id); err != nil {
			if isNotFound(err) {
				return fail(ctx, http.StatusNotFound, "location not found")
			}
			return fail(ctx, http.StatusInternalServerError, "location lock failed", err)
		}
		n, err := q.CountVideosInSublocation(ctx, &id)
		if err != nil {
			return fail(ctx, http.StatusInternalServerError, "camera count failed", err)
		}
		if n > 0 {
			return fail(ctx, http.StatusConflict, fmt.Sprintf("this location still has %d camera(s); %s", n, hint))
		}
		if err := q.DeleteSublocation(ctx, id); err != nil {
			return fail(ctx, http.StatusInternalServerError, "location delete failed", err)
		}
		return nil
	})
}
