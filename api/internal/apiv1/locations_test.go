package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

var fakeStates = map[int32]db.ListStatesV1Row{
	5: {StateID: 5, Name: "Louisiana", Slug: "louisiana"},
	6: {StateID: 6, Name: "Alabama", Slug: "alabama"},
}

func (f *fakeStore) ListStatesV1(context.Context) ([]db.ListStatesV1Row, error) {
	out := []db.ListStatesV1Row{fakeStates[6], fakeStates[5]} // by name
	return out, nil
}

// ListLocationsV1 applies the same filters, order and limit as the SQL.
func (f *fakeStore) ListLocationsV1(_ context.Context, arg db.ListLocationsV1Params) ([]db.ListLocationsV1Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	holdsPick := func(l db.ListLocationsV1Row) bool {
		for _, c := range f.cameras {
			if c.SublocationID != nil && *c.SublocationID == l.SublocationID && slices.Contains(f.picks[arg.PickedFor], c.VideoID) {
				return true
			}
		}
		return false
	}
	rows := []db.ListLocationsV1Row{}
	for _, l := range f.locs {
		switch {
		case arg.AccountID != nil && (l.AccountID == nil || *l.AccountID != *arg.AccountID):
		case arg.LocationID != nil && l.SublocationID != *arg.LocationID:
		case arg.Status.Valid && l.Status != arg.Status.String:
		case l.SublocationID <= arg.AfterID:
		case arg.PickedFor != "" && !holdsPick(l):
		default:
			for _, c := range f.cameras {
				if c.SublocationID != nil && *c.SublocationID == l.SublocationID {
					l.CameraCount++
				}
			}
			rows = append(rows, l)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].SublocationID < rows[j].SublocationID })
	if len(rows) > int(arg.RowLimit) {
		rows = rows[:arg.RowLimit]
	}
	return rows, nil
}

func (f *fakeStore) CreateOwnerSublocation(_ context.Context, arg db.CreateOwnerSublocationParams) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := fakeStates[arg.StateID]
	if !ok {
		return 0, &pgconn.PgError{Code: "23503"}
	}
	id := int32(200 + len(f.locs))
	f.locs = append(f.locs, db.ListLocationsV1Row{
		SublocationID: id, Name: arg.Name, Slug: strings.ToLower(strings.ReplaceAll(arg.Name, " ", "-")),
		Description: arg.Description, Status: arg.Status, AccountID: arg.AccountID, Visibility: arg.Visibility,
		AutoApproved: arg.AutoApproved, ReviewReason: arg.ReviewReason,
		Address: arg.Address, Lat: arg.Lat, Lng: arg.Lng, HostName: arg.HostName, HostUrl: arg.HostUrl, HostSince: arg.HostSince,
		CreatedAt: time.Now(), UpdatedAt: time.Now(), StateID: st.StateID, StateName: st.Name, StateSlug: st.Slug,
	})
	// The fake keeps locations in two shapes; a camera is added to this one.
	if f.locations == nil {
		f.locations = map[int32]db.GetSublocationForOwnerRow{}
	}
	f.locations[id] = db.GetSublocationForOwnerRow{SublocationID: id, Name: arg.Name, StateID: st.StateID,
		Status: arg.Status, Visibility: arg.Visibility, AccountID: arg.AccountID}
	if f.locOwner == nil {
		f.locOwner = map[int32]string{}
	}
	f.locOwner[id] = arg.OwnerID
	return id, nil
}

func (f *fakeStore) UpdateOwnerSublocation(_ context.Context, arg db.UpdateOwnerSublocationParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := fakeStates[arg.StateID]
	if !ok {
		return &pgconn.PgError{Code: "23503"}
	}
	for i := range f.locs {
		if l := &f.locs[i]; l.SublocationID == arg.SublocationID {
			l.Name, l.Description, l.Address = arg.Name, arg.Description, arg.Address
			l.Lat, l.Lng, l.HostName, l.HostUrl, l.HostSince = arg.Lat, arg.Lng, arg.HostName, arg.HostUrl, arg.HostSince
			l.StateID, l.StateName, l.StateSlug = st.StateID, st.Name, st.Slug
		}
	}
	return nil
}

func (f *fakeStore) CountVideosInSublocation(_ context.Context, id *int32) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int32
	for _, c := range f.cameras {
		if c.SublocationID != nil && *c.SublocationID == *id {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) LockSublocation(_ context.Context, id int32) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.locs {
		if l.SublocationID == id {
			return id, nil
		}
	}
	return 0, pgx.ErrNoRows
}

func (f *fakeStore) DeleteSublocation(_ context.Context, id int32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locs = slices.DeleteFunc(f.locs, func(l db.ListLocationsV1Row) bool { return l.SublocationID == id })
	return nil
}

// seedLocs: account 1 has locations 7 (holds camera 11), 70 and 71; account 2
// has 9; 90 belongs to no account. Builds on seedCameras.
func seedLocs(f *fakeStore) {
	seedCameras(f)
	one, two := int32(1), int32(2)
	loc := func(id int32, account *int32, name string, mut ...func(*db.ListLocationsV1Row)) db.ListLocationsV1Row {
		l := db.ListLocationsV1Row{
			SublocationID: id, Name: name, Slug: strings.ToLower(name), Status: "approved", AccountID: account,
			Visibility: "public", StateID: 5, StateName: "Louisiana", StateSlug: "louisiana",
			CreatedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.FixedZone("CST", -6*3600)), UpdatedAt: time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC),
		}
		for _, m := range mut {
			m(&l)
		}
		return l
	}
	f.locs = []db.ListLocationsV1Row{
		loc(7, &one, "Pier", func(l *db.ListLocationsV1Row) {
			l.Visibility, l.ReviewNote, l.Address, l.Description = "private", "ok", "1 Pier Rd", "On the water"
			l.Lat, l.Lng = pgtype.Float8{Float64: 30.2, Valid: true}, pgtype.Float8{Float64: -90.1, Valid: true}
			l.HostName, l.HostUrl = "Pier Co", "https://pier.example.com"
			l.HostSince = pgtype.Date{Time: time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC), Valid: true}
		}),
		loc(70, &one, "Marina"),
		loc(71, &one, "Dock", func(l *db.ListLocationsV1Row) { l.Status = "pending" }),
		loc(9, &two, "Elsewhere"),
		loc(90, nil, "Staff"),
	}
}

type locationList struct {
	Data       []Location `json:"data"`
	NextCursor string     `json:"next_cursor"`
}

func locIDs(ls []Location) []int32 {
	out := make([]int32, len(ls))
	for i, l := range ls {
		out[i] = l.ID
	}
	return out
}

func TestListAndGetLocations(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedLocs(store)
	tok := mustCreate(t, h, "read:locations").Token
	camsOnly := mustCreate(t, h, "read:cameras").Token

	rec := call(t, h, http.MethodGet, "/v1/accounts/1/locations", as("alice"), nil)
	if rec.Code != 200 {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	list := decode[locationList](t, rec.Body.Bytes())
	if !slices.Equal(locIDs(list.Data), []int32{7, 70, 71}) || list.NextCursor != "" {
		t.Fatalf("list = %v, next %q", locIDs(list.Data), list.NextCursor)
	}
	pier := list.Data[0]
	if pier.Name != "Pier" || pier.Visibility != "private" || pier.ReviewNote != "ok" || pier.CameraCount != 1 ||
		pier.Coordinates == nil || pier.Coordinates.Lat != 30.2 || pier.Coordinates.Lng != -90.1 ||
		pier.Host == nil || pier.Host.Name != "Pier Co" || pier.Host.Since != "2024-05-01" ||
		pier.State.Slug != "louisiana" || pier.Address != "1 Pier Rd" || *pier.AccountID != 1 {
		t.Errorf("pier = %+v", pier)
	}
	if m := list.Data[1]; m.Coordinates != nil || m.Host != nil || m.CameraCount != 0 {
		t.Errorf("marina = %+v", m)
	}
	raw := rec.Body.String()
	if strings.Contains(raw, "sublocation") || strings.Contains(raw, "owner_id") || strings.Contains(raw, `"coordinates":null`) ||
		!strings.Contains(raw, `"created_at":"2026-12-01T15:00:00Z"`) {
		t.Errorf("shape: %s", raw)
	}

	// Paging.
	rec = call(t, h, http.MethodGet, "/v1/accounts/1/locations?limit=2", as("alice"), nil)
	page := decode[locationList](t, rec.Body.Bytes())
	if !slices.Equal(locIDs(page.Data), []int32{7, 70}) || page.NextCursor == "" {
		t.Fatalf("page 1 = %v %q", locIDs(page.Data), page.NextCursor)
	}
	rec = call(t, h, http.MethodGet, "/v1/accounts/1/locations?limit=2&cursor="+page.NextCursor, as("alice"), nil)
	if page = decode[locationList](t, rec.Body.Bytes()); !slices.Equal(locIDs(page.Data), []int32{71}) || page.NextCursor != "" {
		t.Errorf("page 2 = %v %q", locIDs(page.Data), page.NextCursor)
	}

	for name, tc := range map[string]struct {
		headers map[string]string
		path    string
		status  int
	}{
		"viewer lists":                   {as("victor"), "/v1/accounts/1/locations", 200},
		"token lists":                    {bearer(tok), "/v1/accounts/1/locations", 200},
		"staff lists any":                {staff(), "/v1/accounts/2/locations", 200},
		"other account lists":            {as("bob"), "/v1/accounts/1/locations", 404},
		"token, other account":           {bearer(tok), "/v1/accounts/2/locations", 404},
		"token without the scope":        {bearer(camsOnly), "/v1/accounts/1/locations", 403},
		"nobody":                         {nil, "/v1/accounts/1/locations", 401},
		"bad cursor":                     {as("alice"), "/v1/accounts/1/locations?cursor=!!", 400},
		"admin gets":                     {as("alice"), "/v1/locations/7", 200},
		"token gets":                     {bearer(tok), "/v1/locations/7", 200},
		"staff gets one with no account": {staff(), "/v1/locations/90", 200},
		"member, one with no account":    {as("alice"), "/v1/locations/90", 404},
		"token, one with no account":     {bearer(tok), "/v1/locations/90", 404},
		"another account's":              {as("alice"), "/v1/locations/9", 404},
		"token, another account's":       {bearer(tok), "/v1/locations/9", 404},
		"no such":                        {as("alice"), "/v1/locations/999", 404},
		"get without the scope":          {bearer(camsOnly), "/v1/locations/7", 403},
	} {
		if rec := call(t, h, http.MethodGet, tc.path, tc.headers, nil); rec.Code != tc.status {
			t.Errorf("%s: %d, want %d (%s)", name, rec.Code, tc.status, rec.Body.String())
		}
	}

	// A restricted viewer sees only locations holding a picked camera.
	store.mu.Lock()
	store.picks["victor"] = []int32{11} // camera 11 is at location 7
	store.mu.Unlock()
	rec = call(t, h, http.MethodGet, "/v1/accounts/1/locations", as("victor"), nil)
	if got := locIDs(decode[locationList](t, rec.Body.Bytes()).Data); !slices.Equal(got, []int32{7}) {
		t.Errorf("restricted list = %v", got)
	}
	if rec := call(t, h, http.MethodGet, "/v1/locations/7", as("victor"), nil); rec.Code != 200 {
		t.Errorf("restricted get of a location with a pick: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodGet, "/v1/locations/70", as("victor"), nil); rec.Code != 404 {
		t.Errorf("restricted get of a location without one: %d", rec.Code)
	}
}

func TestListStates(t *testing.T) {
	h, _, _ := testRouterWithStore(t)
	tok := mustCreate(t, h, "read:tokens").Token // any scope will do
	for _, headers := range []map[string]string{as("victor"), bearer(tok)} {
		rec := call(t, h, http.MethodGet, "/v1/states", headers, nil)
		var out struct{ Data []State }
		if out = decode[struct{ Data []State }](t, rec.Body.Bytes()); rec.Code != 200 || len(out.Data) != 2 || out.Data[0].Name != "Alabama" || out.Data[1].ID != 5 {
			t.Errorf("%d %+v", rec.Code, out)
		}
	}
	if rec := call(t, h, http.MethodGet, "/v1/states", nil, nil); rec.Code != 401 {
		t.Errorf("no credential: %d", rec.Code)
	}
}

func TestCreateLocation(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedLocs(store)
	tok := mustCreate(t, h, "write:locations", "read:locations")
	readOnly := mustCreate(t, h, "read:locations").Token

	rec := call(t, h, http.MethodPost, "/v1/accounts/1/locations", as("alice"), map[string]any{
		"name": "  North Beach ", "state_id": 6, "description": " Sandy. ", "address": " 2 Shore Dr ",
		"coordinates": map[string]any{"lat": 30.25, "lng": -87.7},
		"host":        map[string]any{"name": " Beach Club ", "url": "https://club.example.com", "since": "2025-03-09"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	l := decode[Location](t, rec.Body.Bytes())
	if l.Name != "North Beach" || l.Description != "Sandy." || l.Address != "2 Shore Dr" || l.Status != "pending" ||
		l.State.ID != 6 || l.State.Name != "Alabama" || *l.AccountID != 1 || l.Visibility != "public" ||
		l.Coordinates == nil || l.Coordinates.Lng != -87.7 || l.Host == nil || l.Host.Name != "Beach Club" || l.Host.Since != "2025-03-09" {
		t.Errorf("location = %+v", l)
	}
	if got := rec.Header().Get("Location"); got != fmt.Sprintf("/api/v1/locations/%d", l.ID) {
		t.Errorf("Location = %q", got)
	}
	if store.locOwner[l.ID] != "alice" || store.changes != 1 {
		t.Errorf("owner %q, changes %d", store.locOwner[l.ID], store.changes)
	}

	// The least a location needs; by token.
	rec = call(t, h, http.MethodPost, "/v1/accounts/1/locations", bearer(tok.Token), map[string]any{"name": "Bare", "state_id": 5})
	if rec.Code != http.StatusCreated {
		t.Fatalf("token create: %d %s", rec.Code, rec.Body.String())
	}
	bare := decode[Location](t, rec.Body.Bytes())
	if bare.Coordinates != nil || bare.Host != nil || store.locOwner[bare.ID] != fmt.Sprintf("api-token:%d", tok.ID) {
		t.Errorf("bare = %+v, owner %q", bare, store.locOwner[bare.ID])
	}

	with := func(k string, v any) map[string]any { return map[string]any{"name": "X", "state_id": 5, k: v} }
	before := len(store.locs)
	for name, tc := range map[string]struct {
		headers map[string]string
		account int
		body    map[string]any
		status  int
		field   string
	}{
		"viewer":               {as("victor"), 1, with("name", "X"), 403, ""},
		"another account":      {as("bob"), 1, with("name", "X"), 404, ""},
		"read-only token":      {bearer(readOnly), 1, with("name", "X"), 403, ""},
		"token, other account": {bearer(tok.Token), 2, with("name", "X"), 404, ""},
		"nobody":               {nil, 1, with("name", "X"), 401, ""},
		"blank name":           {as("alice"), 1, with("name", "  "), 422, "body.name"},
		"no state":             {as("alice"), 1, map[string]any{"name": "X"}, 422, "body"},
		"unknown state":        {as("alice"), 1, with("state_id", 77), 422, "body.state_id"},
		"lat without lng":      {as("alice"), 1, with("coordinates", map[string]any{"lat": 30}), 422, "body.coordinates"},
		"lat off the globe":    {as("alice"), 1, with("coordinates", map[string]any{"lat": 91, "lng": 0}), 422, "body.coordinates.lat"},
		"host url not http":    {as("alice"), 1, with("host", map[string]any{"url": "javascript:alert(1)"}), 422, "body.host.url"},
		"host since not a day": {as("alice"), 1, with("host", map[string]any{"since": "2025-13-40"}), 422, "body.host.since"},
		"description too long": {as("alice"), 1, with("description", strings.Repeat("d", 2001)), 422, "body.description"},
		"status is not yours":  {as("alice"), 1, with("status", "approved"), 422, ""},
	} {
		rec := call(t, h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/locations", tc.account), tc.headers, tc.body)
		if rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, tc.status, rec.Body.String())
			continue
		}
		e := decodeError(t, rec)
		if tc.field != "" && (len(e.Fields) == 0 || e.Fields[0].Field != tc.field) {
			t.Errorf("%s: fields = %+v, want %s", name, e.Fields, tc.field)
		}
	}
	if len(store.locs) != before || store.changes != 2 {
		t.Errorf("a refused create had effects: %d locations (was %d), %d changes", len(store.locs), before, store.changes)
	}
}

func TestUpdateLocation(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedLocs(store)
	tok := mustCreate(t, h, "write:locations").Token
	patch := func(headers map[string]string, id int, body string) (int, Location, string) {
		rec := callRaw(t, h, http.MethodPatch, fmt.Sprintf("/v1/locations/%d", id), headers, body)
		if rec.Code != 200 {
			decodeError(t, rec)
			return rec.Code, Location{}, rec.Body.String()
		}
		return rec.Code, decode[Location](t, rec.Body.Bytes()), ""
	}

	// One field: everything else stays.
	s, l, _ := patch(as("alice"), 7, `{"name":" The Pier "}`)
	if s != 200 || l.Name != "The Pier" || l.Description != "On the water" || l.Coordinates == nil || l.Host == nil || l.Host.Since != "2024-05-01" || l.State.ID != 5 {
		t.Errorf("name only: %d %+v", s, l)
	}
	// Replace coordinates, move state, clear the description.
	s, l, _ = patch(bearer(tok), 7, `{"coordinates":{"lat":31,"lng":-91},"state_id":6,"description":""}`)
	if s != 200 || l.Coordinates.Lat != 31 || l.State.Name != "Alabama" || l.Description != "" || l.Name != "The Pier" || l.Host == nil {
		t.Errorf("several: %d %+v", s, l)
	}
	// null clears coordinates; the host is untouched.
	s, l, _ = patch(as("alice"), 7, `{"coordinates":null}`)
	if s != 200 || l.Coordinates != nil || l.Host == nil {
		t.Errorf("clear coordinates: %d %+v", s, l)
	}
	// A host is replaced whole.
	s, l, _ = patch(as("alice"), 7, `{"host":{"name":"New Host"}}`)
	if s != 200 || l.Host == nil || l.Host.Name != "New Host" || l.Host.URL != "" || l.Host.Since != "" {
		t.Errorf("replace host: %d %+v", s, l.Host)
	}
	s, l, _ = patch(as("alice"), 7, `{"host":null}`)
	if s != 200 || l.Host != nil {
		t.Errorf("clear host: %d %+v", s, l.Host)
	}
	if store.changes != 5 {
		t.Errorf("catalog changes = %d", store.changes)
	}

	for name, tc := range map[string]struct {
		headers map[string]string
		id      int
		body    string
		status  int
	}{
		"nothing to change":         {as("alice"), 7, `{}`, 422},
		"blank name":                {as("alice"), 7, `{"name":" "}`, 422},
		"unknown state":             {as("alice"), 7, `{"state_id":77}`, 422},
		"half a coordinate":         {as("alice"), 7, `{"coordinates":{"lat":3}}`, 422},
		"bad host url":              {as("alice"), 7, `{"host":{"url":"ftp://x"}}`, 422},
		"status is not editable":    {as("alice"), 7, `{"status":"approved"}`, 422},
		"visibility is not here":    {as("alice"), 7, `{"visibility":"public"}`, 422},
		"viewer":                    {as("victor"), 7, `{"name":"N"}`, 403},
		"another account's":         {as("alice"), 9, `{"name":"N"}`, 404},
		"token, another account's":  {bearer(tok), 9, `{"name":"N"}`, 404},
		"member, one with no owner": {as("alice"), 90, `{"name":"N"}`, 404},
		"staff, one with no owner":  {staff(), 90, `{"name":"N"}`, 200},
	} {
		if s, _, body := patch(tc.headers, tc.id, tc.body); s != tc.status {
			t.Errorf("%s: %d, want %d (%s)", name, s, tc.status, body)
		}
	}
}

func TestDeleteLocation(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedLocs(store)
	tok := mustCreate(t, h, "write:locations", "read:locations").Token
	del := func(headers map[string]string, id int) int {
		return call(t, h, http.MethodDelete, fmt.Sprintf("/v1/locations/%d", id), headers, nil).Code
	}
	if s := del(as("victor"), 70); s != 403 {
		t.Errorf("viewer: %d", s)
	}
	if s := del(as("alice"), 9); s != 404 {
		t.Errorf("another account: %d", s)
	}
	// 7 holds camera 11.
	rec := call(t, h, http.MethodDelete, "/v1/locations/7", as("alice"), nil)
	if e := decodeError(t, rec); rec.Code != http.StatusConflict || !strings.Contains(e.Message, "1 camera") {
		t.Errorf("with cameras: %d %+v", rec.Code, e)
	}
	if store.changes != 0 {
		t.Errorf("a refused delete flushed the catalog")
	}
	rec = call(t, h, http.MethodDelete, "/v1/locations/70", bearer(tok), nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || store.changes != 1 {
		t.Errorf("delete: %d %q, changes %d", rec.Code, rec.Body.String(), store.changes)
	}
	if rec := call(t, h, http.MethodGet, "/v1/locations/70", bearer(tok), nil); rec.Code != 404 {
		t.Errorf("read after delete: %d", rec.Code)
	}
}
