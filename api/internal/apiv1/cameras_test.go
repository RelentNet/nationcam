package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// ListCamerasV1 applies the same filters, order and limit as the SQL.
func (f *fakeStore) ListCamerasV1(_ context.Context, arg db.ListCamerasV1Params) ([]db.ListCamerasV1Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []db.ListCamerasV1Row{}
	for _, c := range f.cameras {
		switch {
		case arg.AccountID != nil && (c.AccountID == nil || *c.AccountID != *arg.AccountID):
		case arg.CameraID != nil && c.VideoID != *arg.CameraID:
		case arg.Status.Valid && c.Status != arg.Status.String:
		case arg.Unreviewed && !c.AutoApproved:
		case c.VideoID <= arg.AfterID:
		case arg.PickedFor != "" && !slices.Contains(f.picks[arg.PickedFor], c.VideoID):
		default:
			// The query joins the camera's account for its plan.
			if c.AccountID != nil {
				c.AccountPlan = f.plans[*c.AccountID].Plan
				b := f.billingLocked(*c.AccountID)
				c.BillingStatus, c.GraceEndsAt = b.BillingStatus, b.GraceEndsAt
				c.ServiceOverride, c.ServiceOverrideUntil = b.ServiceOverride, b.ServiceOverrideUntil
			}
			rows = append(rows, c)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].VideoID < rows[j].VideoID })
	if len(rows) > int(arg.RowLimit) {
		rows = rows[:arg.RowLimit]
	}
	return rows, nil
}

func (f *fakeStore) streamState(_ context.Context, streamID string, _ int32) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probes++
	if s, ok := f.streams[streamID]; ok {
		return s
	}
	return stateUnknown
}

// testPlaybackURL stands in for the server's rule: a camera on the streaming
// server is played through the site's own proxy.
func testPlaybackURL(id int32, src string) string {
	if strings.Contains(src, "restreamer.internal") {
		return fmt.Sprintf("/api/hls/%d/index.m3u8", id)
	}
	return src
}

const internalSrc = "https://restreamer.internal/memfs/abc.m3u8"

func cam(id int32, account int32, status string, mut ...func(*db.ListCamerasV1Row)) db.ListCamerasV1Row {
	r := db.ListCamerasV1Row{
		VideoID: id, Title: fmt.Sprintf("Camera %d", id), Slug: fmt.Sprintf("camera-%d", id),
		Src: internalSrc, Type: "application/x-mpegURL", Status: status,
		StreamID:   pgtype.Text{String: fmt.Sprintf("stream-%d", id), Valid: true},
		Visibility: "public", StateID: 5, StateName: "Louisiana", StateSlug: "louisiana",
		CreatedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.FixedZone("CST", -6*3600)),
		UpdatedAt: time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC),
	}
	if account != 0 {
		r.AccountID = &account
	}
	for _, m := range mut {
		m(&r)
	}
	return r
}

// seedCameras: account 1 has cameras 10-13, account 2 has 20, and 30 belongs
// to no account. victor (a viewer of account 1) sees everything unless a test
// restricts him.
func seedCameras(f *fakeStore) {
	loc := int32(7)
	f.cameras = []db.ListCamerasV1Row{
		cam(10, 1, "active"),
		cam(11, 1, "active", func(r *db.ListCamerasV1Row) {
			r.SublocationID, r.SublocationName, r.SublocationSlug = &loc, "Pier", "pier"
			r.SublocationVisibility = "private"
			r.ReviewNote = "ok"
		}),
		cam(12, 1, "paused"),
		cam(13, 1, "pending", func(r *db.ListCamerasV1Row) { r.StreamID = pgtype.Text{} }),
		cam(20, 2, "active"),
		cam(30, 0, "inactive"),
	}
	f.streams = map[string]string{"stream-10": stateLive, "stream-11": stateOffline, "stream-20": stateLive}
	f.picks = map[string][]int32{}
}

type cameraList struct {
	Data       []Camera `json:"data"`
	NextCursor string   `json:"next_cursor"`
}

type statusList struct {
	Data       []CameraStatus `json:"data"`
	NextCursor string         `json:"next_cursor"`
}

func decode[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	return v
}

func ids(cs []Camera) []int32 {
	out := make([]int32, len(cs))
	for i, c := range cs {
		out[i] = c.ID
	}
	return out
}

func TestListAccountCameras(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)

	rec := call(t, h, http.MethodGet, "/v1/accounts/1/cameras", as("alice"), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	list := decode[cameraList](t, rec.Body.Bytes())
	if got := ids(list.Data); !slices.Equal(got, []int32{10, 11, 12, 13}) {
		t.Fatalf("ids = %v", got)
	}
	if list.NextCursor != "" {
		t.Errorf("next_cursor on a last page: %q", list.NextCursor)
	}

	// The shape: no streaming-server address or process id, times in UTC.
	raw := rec.Body.String()
	for _, leak := range []string{"restreamer.internal", "stream-10", "stream_id", "src", "owner_id", "video_id"} {
		if strings.Contains(raw, leak) {
			t.Errorf("response contains %q: %s", leak, raw)
		}
	}
	c := list.Data[1]
	if c.Name != "Camera 11" || c.Visibility != "private" || c.Location == nil || c.Location.Slug != "pier" ||
		c.State.Slug != "louisiana" || c.Playback.URL != "/api/hls/11/index.m3u8" || c.ReviewNote != "ok" ||
		c.AccountID == nil || *c.AccountID != 1 {
		t.Errorf("camera 11 = %+v", c)
	}
	if list.Data[0].Visibility != "public" || list.Data[0].Location != nil {
		t.Errorf("camera 10 = %+v", list.Data[0])
	}
	if !strings.Contains(raw, `"created_at":"2026-12-01T15:00:00Z"`) {
		t.Errorf("created_at is not UTC: %s", raw)
	}
}

func TestCameraPaging(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)

	var seen []int32
	cursor, pages := "", 0
	for {
		path := "/v1/accounts/1/cameras?limit=3"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		rec := call(t, h, http.MethodGet, path, as("alice"), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		list := decode[cameraList](t, rec.Body.Bytes())
		seen = append(seen, ids(list.Data)...)
		pages++
		if list.NextCursor == "" {
			break
		}
		cursor = list.NextCursor
		if pages > 5 {
			t.Fatal("paging does not end")
		}
	}
	if !slices.Equal(seen, []int32{10, 11, 12, 13}) || pages != 2 {
		t.Fatalf("seen = %v over %d pages", seen, pages)
	}

	// A page that ends exactly on the last camera has no next_cursor.
	rec := call(t, h, http.MethodGet, "/v1/accounts/1/cameras?limit=4", as("alice"), nil)
	if list := decode[cameraList](t, rec.Body.Bytes()); len(list.Data) != 4 || list.NextCursor != "" {
		t.Errorf("exact page: %d rows, next %q", len(list.Data), list.NextCursor)
	}

	for path, want := range map[string]int{
		"/v1/accounts/1/cameras?cursor=nonsense!": http.StatusBadRequest,
		"/v1/accounts/1/cameras?cursor=LTU":       http.StatusBadRequest, // "-5"
		"/v1/accounts/1/cameras?limit=0":          http.StatusUnprocessableEntity,
		"/v1/accounts/1/cameras?limit=201":        http.StatusUnprocessableEntity,
		"/v1/accounts/0/cameras":                  http.StatusUnprocessableEntity,
	} {
		rec := call(t, h, http.MethodGet, path, as("alice"), nil)
		if rec.Code != want {
			t.Errorf("%s: status = %d, want %d (%s)", path, rec.Code, want, rec.Body.String())
			continue
		}
		decodeError(t, rec)
	}
}

func TestWhoSeesWhichCameras(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	tok := mustCreate(t, h, "read:cameras").Token // account 1
	noScope := mustCreate(t, h, "read:tokens").Token

	list := func(headers map[string]string, account int) (int, []int32) {
		rec := call(t, h, http.MethodGet, fmt.Sprintf("/v1/accounts/%d/cameras", account), headers, nil)
		if rec.Code != http.StatusOK {
			decodeError(t, rec)
			return rec.Code, nil
		}
		return rec.Code, ids(decode[cameraList](t, rec.Body.Bytes()).Data)
	}
	get := func(headers map[string]string, id int) int {
		rec := call(t, h, http.MethodGet, fmt.Sprintf("/v1/cameras/%d", id), headers, nil)
		if rec.Code == http.StatusOK {
			if c := decode[Camera](t, rec.Body.Bytes()); int(c.ID) != id {
				t.Errorf("asked for %d, got %d", id, c.ID)
			}
		}
		return rec.Code
	}
	all := []int32{10, 11, 12, 13}

	// Lists.
	for name, tc := range map[string]struct {
		headers map[string]string
		account int
		status  int
		ids     []int32
	}{
		"account admin":             {as("alice"), 1, 200, all},
		"viewer of all cameras":     {as("victor"), 1, 200, all},
		"token of the account":      {bearer(tok), 1, 200, all},
		"staff, any account":        {staff(), 2, 200, []int32{20}},
		"member of another account": {as("bob"), 1, 404, nil},
		"token of another account":  {bearer(tok), 2, 404, nil},
		"token without the scope":   {bearer(noScope), 1, 403, nil},
		"nobody":                    {nil, 1, 401, nil},
	} {
		status, got := list(tc.headers, tc.account)
		if status != tc.status || !slices.Equal(got, tc.ids) {
			t.Errorf("list, %s: %d %v, want %d %v", name, status, got, tc.status, tc.ids)
		}
	}

	// One camera.
	for name, tc := range map[string]struct {
		headers map[string]string
		id      int
		status  int
	}{
		"account admin":                  {as("alice"), 11, 200},
		"viewer of all cameras":          {as("victor"), 11, 200},
		"token of the account":           {bearer(tok), 11, 200},
		"staff, any account":             {staff(), 20, 200},
		"staff, a camera with no owner":  {staff(), 30, 200},
		"another account's camera":       {as("alice"), 20, 404},
		"token, another account":         {bearer(tok), 20, 404},
		"token, a camera with no owner":  {bearer(tok), 30, 404},
		"member, a camera with no owner": {as("alice"), 30, 404},
		"no such camera":                 {as("alice"), 999, 404},
		"token without the scope":        {bearer(noScope), 11, 403},
		"nobody":                         {nil, 11, 401},
	} {
		if status := get(tc.headers, tc.id); status != tc.status {
			t.Errorf("get, %s: %d, want %d", name, status, tc.status)
		}
	}

	// A restricted viewer sees only what was picked for them, everywhere.
	store.mu.Lock()
	store.picks["victor"] = []int32{11, 13}
	store.mu.Unlock()
	if status, got := list(as("victor"), 1); status != 200 || !slices.Equal(got, []int32{11, 13}) {
		t.Errorf("restricted list: %d %v", status, got)
	}
	if s := get(as("victor"), 11); s != 200 {
		t.Errorf("restricted get of a picked camera: %d", s)
	}
	if s := get(as("victor"), 10); s != 404 {
		t.Errorf("restricted get of an unpicked camera: %d", s)
	}
	rec := call(t, h, http.MethodGet, "/v1/cameras/10/status", as("victor"), nil)
	if rec.Code != 404 {
		t.Errorf("restricted status of an unpicked camera: %d", rec.Code)
	}
	rec = call(t, h, http.MethodGet, "/v1/accounts/1/cameras/status", as("victor"), nil)
	if st := decode[statusList](t, rec.Body.Bytes()); len(st.Data) != 2 || st.Data[0].CameraID != 11 || st.Data[1].CameraID != 13 {
		t.Errorf("restricted status list: %+v", st.Data)
	}
}

func TestCameraStatus(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	// An active camera with no stream id cannot be asked about.
	store.cameras = append(store.cameras, cam(14, 1, "active", func(r *db.ListCamerasV1Row) { r.StreamID = pgtype.Text{} }),
		cam(15, 1, "rejected"), cam(16, 1, "active")) // 16: the streaming server does not know it

	rec := call(t, h, http.MethodGet, "/v1/accounts/1/cameras/status", as("alice"), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := map[int32]string{}
	for _, s := range decode[statusList](t, rec.Body.Bytes()).Data {
		got[s.CameraID] = s.State
	}
	want := map[int32]string{
		10: stateLive, 11: stateOffline, 12: statePaused, 13: statePending,
		14: stateUnknown, 15: stateOffline, 16: stateUnknown,
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("camera %d: %q, want %q", id, got[id], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d entries, want %d", len(got), len(want))
	}
	// Only cameras that should be running, and have a stream, are asked about.
	if store.probes != 3 {
		t.Errorf("probes = %d, want 3", store.probes)
	}

	rec = call(t, h, http.MethodGet, "/v1/cameras/10/status", as("alice"), nil)
	if s := decode[CameraStatus](t, rec.Body.Bytes()); rec.Code != 200 || s.CameraID != 10 || s.State != stateLive {
		t.Errorf("one camera: %d %+v", rec.Code, s)
	}

	// Paged like the camera list.
	rec = call(t, h, http.MethodGet, "/v1/accounts/1/cameras/status?limit=2", as("alice"), nil)
	if st := decode[statusList](t, rec.Body.Bytes()); len(st.Data) != 2 || st.NextCursor == "" {
		t.Errorf("paged status: %+v", st)
	}
}

func TestCameraStatusWithoutAStreamingServer(t *testing.T) {
	store := newFakeStore()
	seedCameras(store)
	h := routerFor(t, Deps{Store: store})
	rec := call(t, h, http.MethodGet, "/v1/accounts/1/cameras/status", as("alice"), nil)
	got := map[int32]string{}
	for _, s := range decode[statusList](t, rec.Body.Bytes()).Data {
		got[s.CameraID] = s.State
	}
	if got[10] != stateUnknown || got[12] != statePaused {
		t.Errorf("states = %v", got)
	}
	// With no playback rule the stored source is passed through.
	rec = call(t, h, http.MethodGet, "/v1/cameras/10", as("alice"), nil)
	if c := decode[Camera](t, rec.Body.Bytes()); c.Playback.URL != internalSrc {
		t.Errorf("playback = %q", c.Playback.URL)
	}
}

func TestCursorRoundTrip(t *testing.T) {
	for _, id := range []int32{1, 42, 1<<31 - 1} {
		got, err := decodeCursor(context.Background(), encodeCursor(id))
		if err != nil || got != id {
			t.Errorf("%d -> %d, %v", id, got, err)
		}
	}
}
