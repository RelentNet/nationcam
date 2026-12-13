package apiv1

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
)

// The customer storage area (DAN-585): frame operations answer the same
// whichever area a camera's frames are in, staff moves take the frames
// along, and staff can see how much disk an account's photos take.

func frameAt(day string, hh, mm int) time.Time {
	d, _ := time.ParseInLocation("2006-01-02", day, archive.Location)
	return d.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
}

// files lists every file under the archive root, sorted, with "/" separators.
func files(t *testing.T, s *archive.Store) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(s.Dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			rel, _ := filepath.Rel(s.Dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// The three frame operations answer byte for byte the same for a camera in
// the public area (no account; staff reach it) and the same camera in an
// account's area.
func TestFrameOperationsAnswerTheSameInEitherArea(t *testing.T) {
	targets := []string{
		"/v1/cameras/30/frames/days",
		"/v1/cameras/30/frames?day=2026-07-01",
		"/v1/cameras/30/frames?day=2026-06-29",
		"/v1/cameras/30/frames/2026-07-01/1430.jpg",
		"/v1/cameras/30/frames/2026-07-01/1430.jpg?w=320",
		"/v1/cameras/30/frames/2026-07-01/0000.jpg",
		"/v1/cameras/30/frames/2026-07-01/..%2F..%2F..%2F10%2F2026-07-01%2F1430.jpg",
	}
	type reply struct {
		Status int
		Body   string
		Cache  string
	}
	replies := func(account int32) (map[string]reply, *archive.Store) {
		h, store, snaps := archiveRouter(t)
		if account != 0 {
			store.camera(30).AccountID = &account
		}
		for _, at := range []time.Time{frameAt("2026-07-01", 14, 30), frameAt("2026-07-01", 9, 0), frameAt("2026-06-30", 12, 0)} {
			if _, err := snaps.Write(archive.KeyOf(30, store.camera(30).AccountID), at, []byte("jpeg-"+at.Format("1504"))); err != nil {
				t.Fatal(err)
			}
		}
		out := map[string]reply{}
		for _, target := range targets {
			rec := call(t, h, http.MethodGet, target, staff(), nil)
			body := rec.Body.String()
			if rec.Code >= 400 { // the request id differs from call to call
				body = decodeError(t, rec).Code
			}
			out[target] = reply{rec.Code, body, rec.Header().Get("Cache-Control")}
		}
		return out, snaps
	}
	public, publicStore := replies(0)
	owned, ownedStore := replies(2)

	if got := files(t, publicStore); got[0] != "30/2026-06-30/1200.jpg" {
		t.Fatalf("public-area fixture = %v", got)
	}
	if got := files(t, ownedStore); got[0] != "accounts/2/30/2026-06-30/1200.jpg" || len(got) != 4 { // 3 frames and the thumbnail
		t.Fatalf("account-area fixture = %v", got)
	}
	for _, target := range targets {
		if !reflect.DeepEqual(public[target], owned[target]) {
			t.Errorf("%s differs:\n public area: %+v\naccount area: %+v", target, public[target], owned[target])
		}
	}
	for target, want := range map[string]int{targets[0]: 200, targets[1]: 200, targets[2]: 200, targets[3]: 200, targets[4]: 200, targets[5]: 404, targets[6]: 404} {
		if owned[target].Status != want {
			t.Errorf("%s: %d, want %d", target, owned[target].Status, want)
		}
	}
	if got := owned[targets[1]].Body; !strings.Contains(got, `"url":"/api/v1/cameras/30/frames/2026-07-01/1430.jpg"`) || strings.Contains(got, "accounts") {
		t.Errorf("frame list = %s", got)
	}
	if got := owned[targets[3]].Body; got != "jpeg-1430" {
		t.Errorf("frame = %q", got)
	}
	if got := owned[targets[0]].Body; !strings.Contains(got, `"data":["2026-07-01","2026-06-30"]`) {
		t.Errorf("days = %s", got)
	}
}

// The catalogue's frame lists: the same body for a public camera whose
// frames are in the public area and one whose account's area holds them.
func TestCatalogueFramesInEitherArea(t *testing.T) {
	lists := func(account int32) (string, string, *archive.Store) {
		snaps := &archive.Store{Dir: t.TempDir()}
		rig := catalogueRouter(t, func(d *Deps) { d.Snapshots = snaps })
		for i := range rig.store.cat.cams {
			if rig.store.cat.cams[i].row.VideoID == 1 {
				rig.store.cat.cams[i].account = account
			}
		}
		for _, at := range []time.Time{frameAt("2026-07-01", 14, 30), frameAt("2026-07-01", 9, 0), frameAt("2026-06-30", 12, 0)} {
			if _, err := snaps.Write(archive.Key{VideoID: 1, AccountID: account}, at, []byte("jpeg")); err != nil {
				t.Fatal(err)
			}
		}
		// A frame in the area the camera is not in must not be listed.
		other := archive.Key{VideoID: 1, AccountID: 77}
		if account != 0 {
			other.AccountID = 0
		}
		if _, err := snaps.Write(other, frameAt("2026-07-01", 23, 0), []byte("elsewhere")); err != nil {
			t.Fatal(err)
		}
		return string(rig.get(t, "/cameras/louisiana/pier/beach-cam/frames?day=2026-07-01", 200)),
			string(rig.get(t, "/cameras/louisiana/pier/beach-cam/frames/days", 200)), snaps
	}
	publicFrames, publicDays, _ := lists(0)
	ownedFrames, ownedDays, snaps := lists(9)
	if publicFrames != ownedFrames || publicDays != ownedDays {
		t.Errorf("the lists differ between the areas:\n%s\n%s\n%s\n%s", publicFrames, ownedFrames, publicDays, ownedDays)
	}
	if !strings.Contains(ownedFrames, `"url":"/api/snapshots/1/2026-07-01/0900.jpg"`) || !strings.Contains(ownedFrames, "1430.jpg") ||
		strings.Contains(ownedFrames, "2300.jpg") || strings.Contains(ownedFrames, "accounts") {
		t.Errorf("frames = %s", ownedFrames)
	}
	if !strings.Contains(ownedDays, `"data":["2026-07-01","2026-06-30"]`) {
		t.Errorf("days = %s", ownedDays)
	}
	if got := files(t, snaps); got[0] != "1/2026-07-01/2300.jpg" || got[1] != "accounts/9/1/2026-06-30/1200.jpg" {
		t.Fatalf("fixture = %v", got)
	}
}

// A staff move takes the camera's archived frames to the new account's area,
// from the old account's area or from the public area, and the frame
// operations answer the same before and after.
func TestMovesRelocateFrames(t *testing.T) {
	store := newFakeStore()
	snaps := &archive.Store{Dir: t.TempDir()}
	store.fs = &fakeStreams{}
	h := routerFor(t, Deps{Store: store, Snapshots: snaps, CatalogChanged: func(context.Context) { store.changes++ }})
	seedStaff(store)

	// Camera 10 (account 1), camera 11 (account 1, in location 7) and camera
	// 30 (no account) each have frames; 10 has a thumbnail too.
	for _, id := range []int32{10, 11, 30} {
		for _, at := range []time.Time{frameAt("2026-07-01", 9, 0), frameAt("2026-06-30", 12, 0)} {
			if _, err := snaps.Write(archive.KeyOf(id, store.camera(id).AccountID), at, []byte("jpeg")); err != nil {
				t.Fatal(err)
			}
		}
	}
	listing := func(id string) string {
		out := ""
		for _, p := range []string{"/frames/days", "/frames?day=2026-07-01", "/frames/2026-07-01/0900.jpg", "/frames/2026-07-01/0900.jpg?w=320"} {
			rec := call(t, h, http.MethodGet, "/v1/cameras/"+id+p, staff(), nil)
			want(t, rec, 200, "camera "+id+p)
			out += rec.Body.String() + "\n"
		}
		return out
	}
	h = routerFor(t, Deps{Store: store, Snapshots: snaps, CatalogChanged: func(context.Context) { store.changes++ },
		Resize: func(b []byte, w int) ([]byte, error) { return []byte("small"), nil }})
	before := map[string]string{"10": listing("10"), "11": listing("11"), "30": listing("30")}
	if got := files(t, snaps); !reflect.DeepEqual(got, []string{
		"30/2026-06-30/1200.jpg", "30/2026-07-01/0900.jpg", "30/2026-07-01/thumbs/0900.w320.jpg",
		"accounts/1/10/2026-06-30/1200.jpg", "accounts/1/10/2026-07-01/0900.jpg", "accounts/1/10/2026-07-01/thumbs/0900.w320.jpg",
		"accounts/1/11/2026-06-30/1200.jpg", "accounts/1/11/2026-07-01/0900.jpg", "accounts/1/11/2026-07-01/thumbs/0900.w320.jpg",
	}) {
		t.Fatalf("before the moves: %v", got)
	}

	// A camera to another account; a camera with no account to its first;
	// a location with its camera.
	want(t, call(t, h, http.MethodPut, "/v1/cameras/10/account", staff(), map[string]any{"account_id": 2}), 200, "move camera 10")
	want(t, call(t, h, http.MethodPut, "/v1/cameras/30/account", staff(), map[string]any{"account_id": 2}), 200, "move camera 30")
	want(t, call(t, h, http.MethodPut, "/v1/locations/7/account", staff(), map[string]any{"account_id": 2}), 200, "move location 7")

	if got := files(t, snaps); !reflect.DeepEqual(got, []string{
		"accounts/2/10/2026-06-30/1200.jpg", "accounts/2/10/2026-07-01/0900.jpg", "accounts/2/10/2026-07-01/thumbs/0900.w320.jpg",
		"accounts/2/11/2026-06-30/1200.jpg", "accounts/2/11/2026-07-01/0900.jpg", "accounts/2/11/2026-07-01/thumbs/0900.w320.jpg",
		"accounts/2/30/2026-06-30/1200.jpg", "accounts/2/30/2026-07-01/0900.jpg", "accounts/2/30/2026-07-01/thumbs/0900.w320.jpg",
	}) {
		t.Fatalf("after the moves: %v", got)
	}
	for id, was := range before {
		if got := listing(id); got != was {
			t.Errorf("camera %s answers differently after its move:\n%s\nwas\n%s", id, got, was)
		}
	}

	// Moving to the account it is already in changes nothing on disk.
	after := files(t, snaps)
	want(t, call(t, h, http.MethodPut, "/v1/cameras/10/account", staff(), map[string]any{"account_id": 2}), 200, "move camera 10 again")
	if got := files(t, snaps); !reflect.DeepEqual(got, after) {
		t.Errorf("a move to the same account changed the archive: %v", got)
	}

	// A frame the new area already has: the move still answers 200, the new
	// area's frame is kept and the old one is left where it was.
	if _, err := snaps.Write(archive.Key{VideoID: 20, AccountID: 2}, frameAt("2026-07-01", 9, 0), []byte("old area")); err != nil {
		t.Fatal(err)
	}
	if _, err := snaps.Write(archive.Key{VideoID: 20, AccountID: 1}, frameAt("2026-07-01", 9, 0), []byte("new area")); err != nil {
		t.Fatal(err)
	}
	want(t, call(t, h, http.MethodPut, "/v1/cameras/20/account", staff(), map[string]any{"account_id": 1}), 200, "move camera 20")
	for path, content := range map[string]string{"accounts/2/20/2026-07-01/0900.jpg": "old area", "accounts/1/20/2026-07-01/0900.jpg": "new area"} {
		if b, err := os.ReadFile(filepath.Join(snaps.Dir, filepath.FromSlash(path))); err != nil || string(b) != content {
			t.Errorf("%s = %q, %v; want %q", path, b, err, content)
		}
	}

	// With no archive on the server the moves work as before.
	bare, bareStore := staffRouter(t)
	want(t, call(t, bare, http.MethodPut, "/v1/cameras/10/account", staff(), map[string]any{"account_id": 2}), 200, "move with no archive")
	if *bareStore.camera(10).AccountID != 2 {
		t.Error("the camera did not move")
	}
}

func testUsage() archive.Usage {
	return archive.Usage{
		MeasuredAt: time.Date(2026, 12, 13, 9, 0, 0, 0, time.FixedZone("CST", -6*3600)),
		Accounts: map[int32]archive.AccountUsage{
			1: {AccountID: 1, AreaUsage: archive.AreaUsage{Bytes: 900, Frames: 3, ThumbBytes: 40}, Cameras: []archive.CameraUsage{
				{CameraID: 10, AreaUsage: archive.AreaUsage{Bytes: 600, Frames: 2, ThumbBytes: 40}, OldestDay: "2026-06-30", NewestDay: "2026-07-01"},
				{CameraID: 11, AreaUsage: archive.AreaUsage{Bytes: 300, Frames: 1}, OldestDay: "2026-07-01", NewestDay: "2026-07-01"},
			}},
			99: {AccountID: 99, AreaUsage: archive.AreaUsage{Bytes: 5000, Frames: 9}},
		},
		Public: archive.AreaUsage{Bytes: 12345, Frames: 67, ThumbBytes: 89},
		Orphans: []archive.Orphan{
			{Path: "accounts/1/15", AccountID: 1, CameraID: 15, Reason: archive.OrphanCameraGone, AreaUsage: archive.AreaUsage{Bytes: 10, Frames: 1}},
			{Path: "accounts/99", AccountID: 99, Reason: archive.OrphanAccountGone, AreaUsage: archive.AreaUsage{Bytes: 5000, Frames: 9, ThumbBytes: 7}},
		},
		OrphansKnown: true,
	}
}

func TestAccountStorage(t *testing.T) {
	measured := false
	store := newFakeStore()
	seedStaff(store)
	var api huma.API
	h := routerFor(t, Deps{Store: store, ArchiveUsage: func() (archive.Usage, bool) { return testUsage(), measured }}, &api)

	// Before the first measurement: 503, for an account that exists; an
	// unknown account is 404 even then.
	rec := call(t, h, http.MethodGet, "/v1/staff/accounts/1/storage", staff(), nil)
	if e := decodeError(t, rec); rec.Code != 503 || e.Code != "unavailable" || !strings.Contains(e.Message, "not been measured yet") {
		t.Fatalf("before the first measurement: %d %+v", rec.Code, e)
	}
	if rec := call(t, h, http.MethodGet, "/v1/staff/accounts/999/storage", staff(), nil); rec.Code != 404 {
		t.Errorf("unknown account before the first measurement: %d", rec.Code)
	}

	measured = true
	rec = call(t, h, http.MethodGet, "/v1/staff/accounts/1/storage", staff(), nil)
	want(t, rec, 200, "storage")
	got := decode[AccountStorage](t, rec.Body.Bytes())
	wantBody := AccountStorage{
		MeasuredAt: time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC), Bytes: 900, Frames: 3, ThumbBytes: 40,
		Cameras: []CameraStorage{
			{CameraID: 10, Bytes: 600, Frames: 2, OldestDay: "2026-06-30", NewestDay: "2026-07-01"},
			{CameraID: 11, Bytes: 300, Frames: 1, OldestDay: "2026-07-01", NewestDay: "2026-07-01"},
		},
	}
	if !reflect.DeepEqual(got, wantBody) {
		t.Errorf("storage = %+v\nwant %+v", got, wantBody)
	}
	if !strings.Contains(rec.Body.String(), `"measured_at":"2026-12-13T15:00:00Z"`) {
		t.Errorf("measured_at is not UTC: %s", rec.Body.String())
	}

	// An account with no photos: zeros and an empty list, not null.
	rec = call(t, h, http.MethodGet, "/v1/staff/accounts/2/storage", staff(), nil)
	want(t, rec, 200, "empty account")
	if empty := decode[AccountStorage](t, rec.Body.Bytes()); empty.Bytes != 0 || empty.Frames != 0 || !strings.Contains(rec.Body.String(), `"cameras":[]`) {
		t.Errorf("an account with no photos = %s", rec.Body.String())
	}

	// A deleted account's directory is still measured, but the account is 404.
	if rec := call(t, h, http.MethodGet, "/v1/staff/accounts/99/storage", staff(), nil); rec.Code != 404 || decodeError(t, rec).Code != "not_found" {
		t.Errorf("deleted account: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodGet, "/v1/staff/accounts/0/storage", staff(), nil); rec.Code != 422 {
		t.Errorf("account 0: %d", rec.Code)
	}

	// Staff only: not the account's own admin, not a token, not nobody.
	if rec := call(t, h, http.MethodGet, "/v1/staff/accounts/1/storage", as("alice"), nil); rec.Code != 403 {
		t.Errorf("as the account's admin: %d", rec.Code)
	}
	tok := mustCreate(t, h, "read:archive", "read:cameras").Token
	if rec := call(t, h, http.MethodGet, "/v1/staff/accounts/1/storage", bearer(tok), nil); rec.Code != 403 {
		t.Errorf("with a token: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodGet, "/v1/staff/accounts/1/storage", nil, nil); rec.Code != 401 {
		t.Errorf("as nobody: %d", rec.Code)
	}
	op := api.OpenAPI().Paths["/staff/accounts/{account_id}/storage"].Get
	if op == nil || op.OperationID != "get-account-storage" || op.Extensions["x-session-only"] != true || !reflect.DeepEqual(op.Tags, []string{"Staff"}) {
		t.Fatalf("get-account-storage in the spec = %+v", op)
	}

	// No job on this server at all.
	bare, _ := staffRouter(t)
	rec = call(t, bare, http.MethodGet, "/v1/staff/accounts/1/storage", staff(), nil)
	if rec.Code != 503 || decodeError(t, rec).Code != "unavailable" {
		t.Errorf("no job: %d", rec.Code)
	}
}

func TestArchiveStatsPublicAreaAndOrphans(t *testing.T) {
	type body struct {
		UsageMeasuredAt *time.Time      `json:"usage_measured_at"`
		PublicArea      *StorageSize    `json:"public_area"`
		Orphans         []StorageOrphan `json:"orphans"`
	}
	measured := false
	h := routerFor(t, Deps{Store: newFakeStore(),
		ArchiveStats: (*archive.Stats)(nil).Snapshot,
		ArchiveUsage: func() (archive.Usage, bool) { return testUsage(), measured },
	})
	rec := call(t, h, http.MethodGet, "/v1/staff/archive/stats", staff(), nil)
	want(t, rec, 200, "stats before the first measurement")
	if got := decode[body](t, rec.Body.Bytes()); got.PublicArea != nil || got.UsageMeasuredAt != nil || !strings.Contains(rec.Body.String(), `"orphans":[]`) {
		t.Errorf("before the first measurement = %s", rec.Body.String())
	}

	measured = true
	rec = call(t, h, http.MethodGet, "/v1/staff/archive/stats", staff(), nil)
	want(t, rec, 200, "stats")
	got := decode[body](t, rec.Body.Bytes())
	if got.PublicArea == nil || *got.PublicArea != (StorageSize{Bytes: 12345, Frames: 67, ThumbBytes: 89}) ||
		got.UsageMeasuredAt == nil || !got.UsageMeasuredAt.Equal(testUsage().MeasuredAt) {
		t.Errorf("public area = %+v at %v", got.PublicArea, got.UsageMeasuredAt)
	}
	cam := int32(15)
	wantOrphans := []StorageOrphan{
		{Path: "accounts/1/15", AccountID: 1, CameraID: &cam, Reason: "camera_not_in_account", StorageSize: StorageSize{Bytes: 10, Frames: 1}},
		{Path: "accounts/99", AccountID: 99, Reason: "account_deleted", StorageSize: StorageSize{Bytes: 5000, Frames: 9, ThumbBytes: 7}},
	}
	if !reflect.DeepEqual(got.Orphans, wantOrphans) {
		t.Errorf("orphans = %+v\nwant %+v", got.Orphans, wantOrphans)
	}

	// A server with the capture job's counters but no usage measurement.
	h = routerFor(t, Deps{Store: newFakeStore(), ArchiveStats: (*archive.Stats)(nil).Snapshot})
	rec = call(t, h, http.MethodGet, "/v1/staff/archive/stats", staff(), nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"orphans":[]`) || strings.Contains(rec.Body.String(), "public_area") {
		t.Errorf("no usage: %d %s", rec.Code, rec.Body.String())
	}
}
