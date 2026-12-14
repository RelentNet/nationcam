package apiv1

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// fakeStreams is the streaming server: it records what it was asked and can
// be told to fail.
type fakeStreams struct {
	mu    sync.Mutex // cameras are added in parallel by the race tests
	calls []string
	fail  error
	n     int
}

func (s *fakeStreams) Create(_ context.Context, name, rtsp string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return "", "", s.fail
	}
	s.n++
	id := fmt.Sprintf("new-%d", s.n)
	s.calls = append(s.calls, "create "+id)
	return id, "https://restreamer.internal/memfs/" + id + ".m3u8", nil
}

func (s *fakeStreams) Command(_ context.Context, id, cmd string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	s.calls = append(s.calls, cmd+" "+id)
	return nil
}

func (s *fakeStreams) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	s.calls = append(s.calls, "delete "+id)
	return nil
}

func (f *fakeStore) GetSublocationForOwner(_ context.Context, id int32) (db.GetSublocationForOwnerRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.locations[id]
	if !ok {
		return l, pgx.ErrNoRows
	}
	return l, nil
}

func (f *fakeStore) CountAccountVideos(_ context.Context, account *int32) (int32, error) {
	f.mu.Lock()
	var n int32
	for _, c := range f.cameras {
		if c.AccountID != nil && *c.AccountID == *account {
			n++
		}
	}
	f.mu.Unlock()
	// Between the count and whatever the caller does with it.
	if f.onCount != nil {
		f.onCount()
	}
	return n, nil
}

func (f *fakeStore) CountAccountVideosSince(_ context.Context, arg db.CountAccountVideosSinceParams) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int32
	for _, c := range f.cameras {
		if c.AccountID != nil && *c.AccountID == *arg.AccountID && c.CreatedAt.After(arg.CreatedAt) {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) CreateOwnerVideo(_ context.Context, arg db.CreateOwnerVideoParams) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failNext; err != nil {
		f.failNext = nil
		return 0, err
	}
	id := int32(100 + len(f.cameras))
	for f.camera(id) != nil { // one was deleted: never hand out an id twice
		id++
	}
	loc := f.locations[*arg.SublocationID]
	f.cameras = append(f.cameras, db.ListCamerasV1Row{
		VideoID: id, Title: arg.Title, Slug: strings.ToLower(strings.ReplaceAll(arg.Title, " ", "-")),
		Src: arg.Src, Type: arg.Type, Status: arg.Status, AccountID: arg.AccountID, StreamID: arg.StreamID,
		About: arg.About, CreatedAt: time.Now(), UpdatedAt: time.Now(), Visibility: arg.Visibility,
		AutoApproved: arg.AutoApproved, SourceKey: arg.SourceKey, ReviewReason: arg.ReviewReason,
		StateID: arg.StateID, StateName: "Louisiana", StateSlug: "louisiana",
		SublocationID: arg.SublocationID, SublocationName: loc.Name, SublocationSlug: loc.Slug,
		SublocationVisibility: loc.Visibility, SublocationStatus: loc.Status,
	})
	f.createdBy = append(f.createdBy, arg.OwnerID+"|"+arg.CreatedBy)
	return id, nil
}

func (f *fakeStore) camera(id int32) *db.ListCamerasV1Row {
	for i := range f.cameras {
		if f.cameras[i].VideoID == id {
			return &f.cameras[i]
		}
	}
	return nil
}

func (f *fakeStore) UpdateOwnerVideo(_ context.Context, arg db.UpdateOwnerVideoParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.camera(arg.VideoID)
	c.Title, c.About = arg.Title, arg.About
	return nil
}

func (f *fakeStore) SetVideoStatus(_ context.Context, arg db.SetVideoStatusParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.camera(arg.VideoID)
	c.Status, c.ReviewNote = arg.Status, arg.ReviewNote
	return nil
}

func (f *fakeStore) DeleteVideo(_ context.Context, id int32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cameras = slices.DeleteFunc(f.cameras, func(c db.ListCamerasV1Row) bool { return c.VideoID == id })
	return nil
}

// seedLocations: 7 and 8 belong to account 1 (8 was rejected), 9 to account 2.
func seedLocations(f *fakeStore) {
	one, two := int32(1), int32(2)
	f.locations = map[int32]db.GetSublocationForOwnerRow{
		7: {SublocationID: 7, Name: "Pier", Slug: "pier", StateID: 5, Status: "approved", AccountID: &one},
		8: {SublocationID: 8, Name: "Closed", Slug: "closed", StateID: 5, Status: "rejected", AccountID: &one},
		9: {SublocationID: 9, Name: "Elsewhere", Slug: "elsewhere", StateID: 6, Status: "approved", AccountID: &two},
	}
}

func newCamera(name string) map[string]any {
	return map[string]any{"name": name, "rtsp_url": "rtsp://user:secret@cam.example.com:554/s1", "location_id": 7}
}

func TestCreateCamera(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedLocations(store)
	tok := mustCreate(t, h, "read:cameras", "write:cameras")

	rec := call(t, h, http.MethodPost, "/v1/accounts/1/cameras", as("alice"),
		map[string]any{"name": "  Front Gate ", "rtsp_url": "rtsp://user:secret@cam.example.com:554/s1", "location_id": 7, "about": " Faces north. "})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	c := decode[Camera](t, rec.Body.Bytes())
	if c.Name != "Front Gate" || c.About != "Faces north." || c.Status != "pending" || c.Location == nil || c.Location.ID != 7 ||
		c.State.ID != 5 || c.AccountID == nil || *c.AccountID != 1 || c.Playback.URL != fmt.Sprintf("/api/hls/%d/index.m3u8", c.ID) {
		t.Errorf("camera = %+v", c)
	}
	if got := rec.Header().Get("Location"); got != fmt.Sprintf("/api/v1/cameras/%d", c.ID) {
		t.Errorf("Location = %q", got)
	}
	if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "restreamer.internal") {
		t.Errorf("response leaks the source: %s", rec.Body.String())
	}
	if !slices.Equal(store.fs.calls, []string{"create new-1"}) || store.changes != 1 {
		t.Errorf("stream calls = %v, catalog changes = %d", store.fs.calls, store.changes)
	}
	if store.createdBy[0] != "alice|alice" {
		t.Errorf("recorded against %q", store.createdBy[0])
	}
	// It can be read back.
	if rec := call(t, h, http.MethodGet, fmt.Sprintf("/v1/cameras/%d", c.ID), as("alice"), nil); rec.Code != 200 {
		t.Errorf("read back: %d", rec.Code)
	}

	// A token creates too, and the camera is recorded against the token.
	rec = call(t, h, http.MethodPost, "/v1/accounts/1/cameras", bearer(tok.Token), newCamera("By Token"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("token create: %d %s", rec.Code, rec.Body.String())
	}
	if want := fmt.Sprintf("api-token:%d|api-token:%d", tok.ID, tok.ID); store.createdBy[1] != want {
		t.Errorf("recorded against %q, want %q", store.createdBy[1], want)
	}

	// Two were added in the last 24 hours: the daily limit (2 in tests).
	rec = call(t, h, http.MethodPost, "/v1/accounts/1/cameras", as("alice"), newCamera("Third"))
	if e := decodeError(t, rec); rec.Code != http.StatusTooManyRequests || !strings.Contains(e.Message, "daily limit") {
		t.Errorf("daily limit: %d %+v", rec.Code, e)
	}
	if len(store.fs.calls) != 2 {
		t.Errorf("a refused create reached the streaming server: %v", store.fs.calls)
	}
}

func TestCreateCameraRefusals(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedLocations(store)
	seedCameras(store) // account 1 holds four
	readOnly := mustCreate(t, h, "read:cameras").Token
	writer := mustCreate(t, h, "write:cameras").Token

	with := func(k string, v any) map[string]any { b := newCamera("X"); b[k] = v; return b }
	for name, tc := range map[string]struct {
		headers map[string]string
		account int
		body    map[string]any
		status  int
		field   string
	}{
		"viewer":                     {as("victor"), 1, newCamera("X"), 403, ""},
		"member of another account":  {as("bob"), 1, newCamera("X"), 404, ""},
		"token without write":        {bearer(readOnly), 1, newCamera("X"), 403, ""},
		"token of another account":   {bearer(writer), 2, newCamera("X"), 404, ""},
		"nobody":                     {nil, 1, newCamera("X"), 401, ""},
		"blank name":                 {as("alice"), 1, with("name", "   "), 422, "body.name"},
		"missing name":               {as("alice"), 1, map[string]any{"rtsp_url": "rtsp://c.example.com/s", "location_id": 7}, 422, "body"},
		"name too long":              {as("alice"), 1, with("name", strings.Repeat("n", 121)), 422, "body.name"},
		"not rtsp":                   {as("alice"), 1, with("rtsp_url", "http://cam.example.com/s"), 422, "body.rtsp_url"},
		"shell characters":           {as("alice"), 1, with("rtsp_url", "rtsp://cam.example.com/s;rm"), 422, "body.rtsp_url"},
		"another account's location": {as("alice"), 1, with("location_id", 9), 422, "body.location_id"},
		"no such location":           {as("alice"), 1, with("location_id", 999), 422, "body.location_id"},
		"rejected location":          {as("alice"), 1, with("location_id", 8), 409, ""},
		"unknown field":              {as("alice"), 1, with("status", "active"), 422, ""},
	} {
		rec := call(t, h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/cameras", tc.account), tc.headers, tc.body)
		if rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, tc.status, rec.Body.String())
			continue
		}
		e := decodeError(t, rec)
		if tc.field != "" && (len(e.Fields) == 0 || e.Fields[0].Field != tc.field) {
			t.Errorf("%s: fields = %+v, want %s", name, e.Fields, tc.field)
		}
	}
	if len(store.fs.calls) != 0 || store.changes != 0 {
		t.Errorf("a refused create had effects: %v, %d", store.fs.calls, store.changes)
	}

	// The streaming server fails: 502, a fixed message, nothing stored.
	store.fs.fail = errors.New("dial tcp 10.0.0.5:8080: connection refused")
	rec := call(t, h, http.MethodPost, "/v1/accounts/1/cameras", as("alice"), newCamera("X"))
	if e := decodeError(t, rec); rec.Code != http.StatusBadGateway || e.Code != "upstream_failed" || strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Errorf("stream failure: %d %s", rec.Code, rec.Body.String())
	}
	if len(store.cameras) != 6 { // the seed, all accounts
		t.Errorf("cameras = %d after a failed create", len(store.cameras))
	}
	store.fs.fail = nil

	// The insert fails after the stream started: the stream is taken down.
	store.failNext = errors.New("duplicate key")
	rec = call(t, h, http.MethodPost, "/v1/accounts/1/cameras", as("alice"), newCamera("X"))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "duplicate") {
		t.Errorf("insert failure: %d %s", rec.Code, rec.Body.String())
	}
	if !slices.Equal(store.fs.calls, []string{"create new-1", "delete new-1"}) {
		t.Errorf("stream calls = %v", store.fs.calls)
	}

	// The account limit (7 in tests): fill it, then one more.
	one := int32(1)
	for i := int32(40); len(store.cameras) < 9; i++ { // 4 + 20 and 30 + three more of account 1 = 7 in account 1
		c := cam(i, 1, "active")
		c.AccountID = &one
		store.cameras = append(store.cameras, c)
	}
	rec = call(t, h, http.MethodPost, "/v1/accounts/1/cameras", as("alice"), newCamera("X"))
	if e := decodeError(t, rec); rec.Code != http.StatusTooManyRequests || !strings.Contains(e.Message, "at most 7") {
		t.Errorf("account limit: %d %+v", rec.Code, e)
	}
}

func TestCreateCameraWithoutAStreamingServer(t *testing.T) {
	store := newFakeStore()
	seedLocations(store)
	h := routerFor(t, Deps{Store: store})
	rec := call(t, h, http.MethodPost, "/v1/accounts/1/cameras", as("alice"), newCamera("X"))
	if e := decodeError(t, rec); rec.Code != http.StatusServiceUnavailable || e.Code != "unavailable" {
		t.Errorf("%d %+v", rec.Code, e)
	}
}

func TestUpdateCamera(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	tok := mustCreate(t, h, "write:cameras").Token

	patch := func(headers map[string]string, id int, body any) (int, Camera, string) {
		rec := call(t, h, http.MethodPatch, fmt.Sprintf("/v1/cameras/%d", id), headers, body)
		if rec.Code != 200 {
			decodeError(t, rec)
			return rec.Code, Camera{}, rec.Body.String()
		}
		return rec.Code, decode[Camera](t, rec.Body.Bytes()), ""
	}

	if s, c, _ := patch(as("alice"), 10, map[string]any{"name": " Gate "}); s != 200 || c.Name != "Gate" || c.About != "" {
		t.Errorf("name only: %d %+v", s, c)
	}
	if s, c, _ := patch(bearer(tok), 10, map[string]any{"about": "North side"}); s != 200 || c.Name != "Gate" || c.About != "North side" {
		t.Errorf("about only: %d %+v", s, c)
	}
	if s, c, _ := patch(as("alice"), 10, map[string]any{"about": ""}); s != 200 || c.About != "" || c.Name != "Gate" {
		t.Errorf("clear about: %d %+v", s, c)
	}
	if store.changes != 3 {
		t.Errorf("catalog changes = %d", store.changes)
	}

	for name, tc := range map[string]struct {
		headers map[string]string
		id      int
		body    any
		status  int
	}{
		"nothing to change":        {as("alice"), 10, map[string]any{}, 422},
		"blank name":               {as("alice"), 10, map[string]any{"name": "  "}, 422},
		"status is not editable":   {as("alice"), 10, map[string]any{"status": "active"}, 422},
		"viewer":                   {as("victor"), 10, map[string]any{"name": "N"}, 403},
		"another account's camera": {as("alice"), 20, map[string]any{"name": "N"}, 404},
		"token, another account":   {bearer(tok), 20, map[string]any{"name": "N"}, 404},
		"a camera with no account": {as("alice"), 30, map[string]any{"name": "N"}, 404},
		"staff, no account":        {staff(), 30, map[string]any{"name": "N"}, 200},
	} {
		if s, _, body := patch(tc.headers, tc.id, tc.body); s != tc.status {
			t.Errorf("%s: %d, want %d (%s)", name, s, tc.status, body)
		}
	}
}

func TestPauseResumeDelete(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	tok := mustCreate(t, h, "write:cameras", "read:cameras").Token
	post := func(headers map[string]string, id int, action string) (int, string) {
		rec := call(t, h, http.MethodPost, fmt.Sprintf("/v1/cameras/%d/%s", id, action), headers, nil)
		if rec.Code != 200 {
			decodeError(t, rec)
			return rec.Code, ""
		}
		return rec.Code, decode[Camera](t, rec.Body.Bytes()).Status
	}

	if s, st := post(as("alice"), 10, "pause"); s != 200 || st != "paused" {
		t.Errorf("pause: %d %q", s, st)
	}
	if s, _ := post(as("alice"), 10, "pause"); s != 409 {
		t.Errorf("pause twice: %d", s)
	}
	if s, st := post(bearer(tok), 10, "resume"); s != 200 || st != "active" {
		t.Errorf("resume: %d %q", s, st)
	}
	if s, _ := post(as("alice"), 13, "resume"); s != 409 { // pending
		t.Errorf("resume a pending camera: %d", s)
	}
	if s, _ := post(as("victor"), 10, "pause"); s != 403 {
		t.Errorf("viewer: %d", s)
	}
	if s, _ := post(as("alice"), 20, "pause"); s != 404 {
		t.Errorf("another account: %d", s)
	}
	// The review note survives a status change.
	if s, _ := post(as("alice"), 11, "pause"); s != 200 || store.camera(11).ReviewNote != "ok" {
		t.Errorf("review note: %d %q", s, store.camera(11).ReviewNote)
	}
	want := []string{"stop stream-10", "start stream-10", "stop stream-11"}
	if !slices.Equal(store.fs.calls, want) {
		t.Errorf("stream calls = %v, want %v", store.fs.calls, want)
	}

	// The streaming server fails: the camera does not change.
	store.fs.fail = errors.New("boom")
	if s, _ := post(as("alice"), 10, "pause"); s != 502 || store.camera(10).Status != "active" {
		t.Errorf("failed pause: %d, status %q", s, store.camera(10).Status)
	}
	rec := call(t, h, http.MethodDelete, "/v1/cameras/10", as("alice"), nil)
	if rec.Code != 502 || store.camera(10) == nil {
		t.Errorf("failed delete: %d", rec.Code)
	}
	store.fs.fail = nil

	// Delete.
	for name, tc := range map[string]struct {
		headers map[string]string
		id      int
		status  int
	}{
		"viewer":          {as("victor"), 10, 403},
		"another account": {as("alice"), 20, 404},
		"read-only token": {bearer(mustCreate(t, h, "read:cameras").Token), 10, 403},
	} {
		if rec := call(t, h, http.MethodDelete, fmt.Sprintf("/v1/cameras/%d", tc.id), tc.headers, nil); rec.Code != tc.status {
			t.Errorf("delete, %s: %d, want %d", name, rec.Code, tc.status)
		}
	}
	rec = call(t, h, http.MethodDelete, "/v1/cameras/10", bearer(tok), nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || store.camera(10) != nil {
		t.Errorf("delete: %d %q", rec.Code, rec.Body.String())
	}
	if last := store.fs.calls[len(store.fs.calls)-1]; last != "delete stream-10" {
		t.Errorf("last stream call = %q", last)
	}
	if rec := call(t, h, http.MethodGet, "/v1/cameras/10", bearer(tok), nil); rec.Code != 404 {
		t.Errorf("read after delete: %d", rec.Code)
	}
	// A camera with no stream is deleted without the streaming server.
	n := len(store.fs.calls)
	if rec := call(t, h, http.MethodDelete, "/v1/cameras/13", as("alice"), nil); rec.Code != 204 || len(store.fs.calls) != n {
		t.Errorf("delete without a stream: %d, calls %v", rec.Code, store.fs.calls[n:])
	}
}
