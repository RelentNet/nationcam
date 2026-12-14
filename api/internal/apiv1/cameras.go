package apiv1

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// Scopes for cameras.
const (
	scopeReadCameras = "read:cameras"
)

// Paging defaults for every v1 list (docs/api-v1-conventions.md).
const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// statusProbeConcurrency bounds how many cameras one status request asks the
// streaming server about at once.
const statusProbeConcurrency = 5

// Camera states, as the status operations report them.
const (
	stateLive    = "live"
	stateOffline = "offline"
	statePaused  = "paused"
	statePending = "pending"
	stateUnknown = "unknown"
)

// Camera is a camera as the API shows it. It is its own type on purpose: the
// database row carries the streaming server's address and process id, which
// never leave the server.
type Camera struct {
	ID         int32           `json:"id"`
	AccountID  *int32          `json:"account_id,omitempty" doc:"The account the camera belongs to; absent for a camera NationCam runs itself"`
	Name       string          `json:"name"`
	Slug       string          `json:"slug" doc:"The camera's name in web addresses"`
	About      string          `json:"about" doc:"Plain-text description; may be empty"`
	Status     string          `json:"status" enum:"pending,active,paused,rejected,inactive" doc:"Where the camera is in its life: waiting for review, running, paused by the account, turned down in review, or switched off by NationCam. Whether it is sending video right now is the status operation's answer, not this"`
	ReviewNote string          `json:"review_note,omitempty" doc:"What the reviewer wrote, if anything"`
	Visibility string          `json:"visibility" enum:"public,private" doc:"private if the camera or its location is private: only the account's members can watch it"`
	State      CameraState     `json:"state" doc:"The US state the camera is in"`
	Location   *CameraLocation `json:"location,omitempty" doc:"The location the camera is at; absent if it has none"`
	// LocationStatus is here because a camera is public only once its
	// location is approved too: an interface needs both to say why a camera
	// is not showing yet.
	LocationStatus string          `json:"location_status,omitempty" enum:"pending,approved,rejected" doc:"Where the camera's location is in review; absent without a location. An active camera is shown publicly only once this is approved"`
	Playback       CameraPlayback  `json:"playback"`
	Projection     json.RawMessage `json:"projection" doc:"How a multi-sensor camera's frame is dewarped by the player: an object with a profile and tuning, or null for none. Set by NationCam staff"`
	// CaptureIntervalMinutes is the effective interval, not the stored one:
	// what an account sees must be what it gets.
	CaptureIntervalMinutes int `json:"capture_interval_minutes" enum:"1,5,15" doc:"How often the camera is photographed for the archive, in minutes. 15 unless NationCam set it faster on a plan that allows it"`
	// Service is about billing, not about the stream: see Status and the
	// status operation for those.
	Service   string    `json:"service" enum:"on,frozen" doc:"frozen: the camera is private and its account is not in service (see the account's billing), so it cannot be watched and is not being photographed until the bill is paid; its photos are kept. on: otherwise, always for a public camera"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CameraState is the US state a camera is in.
type CameraState struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// CameraLocation is the location a camera is at.
type CameraLocation struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// CameraPlayback says where the live picture is.
type CameraPlayback struct {
	URL  string `json:"url" doc:"The live stream. An address starting with / is on the NationCam site itself and is meant for players on NationCam and on licensed embedding sites; a private camera's also needs a short-lived stream token. Empty while the camera's service is frozen"`
	Type string `json:"type" doc:"The stream's media type" example:"application/x-mpegURL"`
}

// CameraStatus is whether one camera is sending video.
type CameraStatus struct {
	CameraID int32  `json:"camera_id"`
	State    string `json:"state" enum:"live,offline,paused,pending,unknown" doc:"live: sending video. offline: should be but is not, or was switched off. paused: stopped by the account. pending: not reviewed yet. unknown: the streaming server could not be asked"`
}

func (d Deps) camera(r db.ListCamerasV1Row) Camera {
	c := Camera{
		ID: r.VideoID, AccountID: r.AccountID, Name: r.Title, Slug: r.Slug, About: r.About,
		Status: r.Status, ReviewNote: r.ReviewNote, Visibility: "public",
		State:                  CameraState{ID: r.StateID, Name: r.StateName, Slug: r.StateSlug},
		Playback:               CameraPlayback{URL: r.Src, Type: r.Type},
		Projection:             r.Projection,
		CaptureIntervalMinutes: d.effectiveCaptureMinutes(r),
		Service:                "on",
		CreatedAt:              r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
	if len(c.Projection) == 0 {
		c.Projection = json.RawMessage("null")
	}
	if cameraPrivate(r) {
		c.Visibility = "private"
		if d.cameraFrozen(r) {
			c.Service = "frozen"
		}
	}
	if r.SublocationID != nil {
		c.Location = &CameraLocation{ID: *r.SublocationID, Name: r.SublocationName, Slug: r.SublocationSlug}
		c.LocationStatus = r.SublocationStatus
	}
	if d.PlaybackURL != nil {
		c.Playback.URL = d.PlaybackURL(r.VideoID, r.Src)
	}
	// A frozen camera's address is withheld (DAN-627): a private camera with
	// a source outside NationCam's streaming server plays from that address
	// directly, so refusing the stream token would not stop it. The address
	// is back the moment the account is in service. Staff read it as `source`
	// on the staff shape.
	if c.Service == "frozen" {
		c.Playback.URL = ""
	}
	return c
}

// states works out each row's state, asking the streaming server only about
// cameras that are meant to be running.
func (d Deps) states(ctx context.Context, rows []db.ListCamerasV1Row) []CameraStatus {
	out := make([]CameraStatus, len(rows))
	sem := make(chan struct{}, statusProbeConcurrency)
	var wg sync.WaitGroup
	for i, r := range rows {
		out[i].CameraID = r.VideoID
		switch r.Status {
		case "pending":
			out[i].State = statePending
		case "paused":
			out[i].State = statePaused
		case "active":
			if d.StreamState == nil || !r.StreamID.Valid {
				out[i].State = stateUnknown
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func(i int, streamID string, id int32) {
				defer wg.Done()
				defer func() { <-sem }()
				out[i].State = d.StreamState(ctx, streamID, id)
			}(i, r.StreamID.String, r.VideoID)
		default: // rejected, inactive
			out[i].State = stateOffline
		}
	}
	wg.Wait()
	return out
}

// ── Paging ───────────────────────────────────────────────────────────

func encodeCursor(lastID int32) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(int(lastID))))
}

// decodeCursor turns a cursor back into the id it stands for. "" is the
// first page.
func decodeCursor(ctx context.Context, cursor string) (int32, error) {
	if cursor == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err == nil {
		var n int
		if n, err = strconv.Atoi(string(b)); err == nil && n > 0 && n <= 1<<31-1 {
			return int32(n), nil
		}
	}
	return 0, fail(ctx, http.StatusBadRequest, "cursor is not one this API issued")
}

// ── Who sees which cameras ───────────────────────────────────────────

// accountCameraFilter resolves "the cameras of this account that the caller
// may see" into query filters, or an error to return (404 when the account is
// not theirs, so its existence is not revealed).
func accountCameraFilter(ctx context.Context, store Store, accountID int32) (db.ListCamerasV1Params, error) {
	arg := db.ListCamerasV1Params{AccountID: &accountID}
	picked, ok, err := viewOf(ctx, store, &accountID)
	if err != nil {
		return arg, fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
	}
	if !ok {
		return arg, fail(ctx, http.StatusNotFound, "account not found")
	}
	arg.PickedFor = picked
	return arg, nil
}

// oneCamera loads a camera the caller may see. Anything else is 404: a camera
// in someone else's account is not shown to exist.
func oneCamera(ctx context.Context, store Store, cameraID int32) (db.ListCamerasV1Row, error) {
	p := caller(ctx)
	notFound := func() (db.ListCamerasV1Row, error) {
		return db.ListCamerasV1Row{}, fail(ctx, http.StatusNotFound, "camera not found")
	}
	failed := func(err error) (db.ListCamerasV1Row, error) {
		return db.ListCamerasV1Row{}, fail(ctx, http.StatusInternalServerError, "camera lookup failed", err)
	}

	arg := db.ListCamerasV1Params{CameraID: &cameraID, RowLimit: 1}
	if p.Kind == "token" {
		arg.AccountID = &p.AccountID
	}
	rows, err := store.ListCamerasV1(ctx, arg)
	if err != nil {
		return failed(err)
	}
	if len(rows) == 0 {
		return notFound()
	}
	row := rows[0]
	if p.Kind == "token" || p.Admin {
		return row, nil
	}

	if row.AccountID == nil {
		return notFound()
	}
	m, err := store.GetAccountMember(ctx, db.GetAccountMemberParams{AccountID: *row.AccountID, UserID: p.UserID})
	if isNotFound(err) {
		return notFound()
	}
	if err != nil {
		return failed(err)
	}
	if m.Role == "admin" || m.AllCameras {
		return row, nil
	}
	arg.PickedFor = p.UserID
	if rows, err = store.ListCamerasV1(ctx, arg); err != nil {
		return failed(err)
	}
	if len(rows) == 0 {
		return notFound()
	}
	return row, nil
}

// cameraPage reads one page of an account's cameras and the cursor for the
// next one ("" on the last page).
func cameraPage(ctx context.Context, store Store, accountID int32, limit int, cursor string) ([]db.ListCamerasV1Row, string, error) {
	arg, err := accountCameraFilter(ctx, store, accountID)
	if err != nil {
		return nil, "", err
	}
	if arg.AfterID, err = decodeCursor(ctx, cursor); err != nil {
		return nil, "", err
	}
	if limit == 0 {
		limit = defaultPageSize
	}
	arg.RowLimit = int32(limit) + 1 // one extra row says whether there is a next page
	rows, err := store.ListCamerasV1(ctx, arg)
	if err != nil {
		return nil, "", fail(ctx, http.StatusInternalServerError, "camera list failed", err)
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = encodeCursor(rows[limit-1].VideoID)
	}
	return rows, next, nil
}

// ── Operations ───────────────────────────────────────────────────────

// The paging parameters are repeated on each list input instead of embedded:
// Huma does not read parameters from an embedded struct.
type listCamerasInput struct {
	AccountID int32  `path:"account_id" minimum:"1" doc:"The account"`
	Limit     int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"How many to return"`
	Cursor    string `query:"cursor" doc:"The next_cursor of the previous page; leave out for the first page"`
}

type listCamerasOutput struct {
	Body struct {
		Data       []Camera `json:"data"`
		NextCursor string   `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

type listCameraStatusOutput struct {
	Body struct {
		Data       []CameraStatus `json:"data"`
		NextCursor string         `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

type cameraPath struct {
	CameraID int32 `path:"camera_id" minimum:"1" doc:"The camera"`
}

type cameraOutput struct{ Body Camera }

type cameraStatusOutput struct{ Body CameraStatus }

func registerCameras(api huma.API, d Deps) {
	store := d.Store
	tags := []string{"Cameras"}

	huma.Register(api, huma.Operation{
		OperationID: "list-account-cameras",
		Method:      http.MethodGet,
		Path:        "/accounts/{account_id}/cameras",
		Summary:     "List an account's cameras",
		Description: "The account's cameras in every status, private ones included, oldest first. " +
			"A token sees all of them. A signed-in member sees what their membership allows: " +
			"an account admin and a viewer of all cameras see every one, a restricted viewer only those picked for them.",
		Tags:     tags,
		Security: requires(scopeReadCameras),
	}, func(ctx context.Context, in *listCamerasInput) (*listCamerasOutput, error) {
		rows, next, err := cameraPage(ctx, store, in.AccountID, in.Limit, in.Cursor)
		if err != nil {
			return nil, err
		}
		out := &listCamerasOutput{}
		out.Body.Data = make([]Camera, len(rows))
		for i, r := range rows {
			out.Body.Data[i] = d.camera(r)
		}
		out.Body.NextCursor = next
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-account-camera-status",
		Method:      http.MethodGet,
		Path:        "/accounts/{account_id}/cameras/status",
		Summary:     "List whether an account's cameras are live",
		Description: "One entry per camera, in the same order and pages as the camera list. " +
			"Answers are reused for about 15 seconds, so polling faster than that learns nothing new. " +
			"If the streaming server cannot be asked about a camera, that camera is `unknown`; the request still succeeds.",
		Tags:     tags,
		Security: requires(scopeReadCameras),
	}, func(ctx context.Context, in *listCamerasInput) (*listCameraStatusOutput, error) {
		rows, next, err := cameraPage(ctx, store, in.AccountID, in.Limit, in.Cursor)
		if err != nil {
			return nil, err
		}
		out := &listCameraStatusOutput{}
		out.Body.Data = d.states(ctx, rows)
		out.Body.NextCursor = next
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-camera",
		Method:      http.MethodGet,
		Path:        "/cameras/{camera_id}",
		Summary:     "Get a camera",
		Description: "One camera the caller may see. A camera in another account answers 404, the same as one that does not exist.",
		Tags:        tags,
		Security:    requires(scopeReadCameras),
	}, func(ctx context.Context, in *cameraPath) (*cameraOutput, error) {
		row, err := oneCamera(ctx, store, in.CameraID)
		if err != nil {
			return nil, err
		}
		return &cameraOutput{Body: d.camera(row)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-camera-status",
		Method:      http.MethodGet,
		Path:        "/cameras/{camera_id}/status",
		Summary:     "Get whether a camera is live",
		Description: "The same answer the account-wide status list gives for this camera.",
		Tags:        tags,
		Security:    requires(scopeReadCameras),
	}, func(ctx context.Context, in *cameraPath) (*cameraStatusOutput, error) {
		row, err := oneCamera(ctx, store, in.CameraID)
		if err != nil {
			return nil, err
		}
		return &cameraStatusOutput{Body: d.states(ctx, []db.ListCamerasV1Row{row})[0]}, nil
	})
}
