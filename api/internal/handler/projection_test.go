package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/dewarp"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/go-chi/chi/v5"
)

// Camera projection (DAN-567): the admin switch, the field in responses, and
// the dewarp of every still.

const testProjection = `{"profile":"axis-p3807-pve","tilt":-45}`

// ── PUT /videos/{id}/projection ───────────────────────────────────

type fakeProjectionStore struct {
	videos map[int32]json.RawMessage // present = the camera exists; nil = NULL
	writes *int
}

func (f fakeProjectionStore) SetVideoProjection(_ context.Context, arg db.SetVideoProjectionParams) (int64, error) {
	if _, ok := f.videos[arg.VideoID]; !ok {
		return 0, nil
	}
	*f.writes++
	f.videos[arg.VideoID] = arg.Projection
	return 1, nil
}

func TestSetVideoProjection(t *testing.T) {
	writes := 0
	store := fakeProjectionStore{videos: map[int32]json.RawMessage{1: nil}, writes: &writes}
	r := chi.NewRouter()
	// Mounted as in router.go.
	r.With(mw.RequireAdmin).Put("/videos/{id}/projection", SetVideoProjection(store, newTestCache(t)))
	put := func(ctx context.Context, target, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, target, strings.NewReader(body)).WithContext(ctx))
		return rec
	}
	admin := as("staff", "admin")

	// Set: validated, stored canonically (key order, no unset overrides).
	rec := put(admin, "/videos/1/projection", `{"projection": {"tilt": -45, "profile": "axis-p3807-pve", "roll": null}}`)
	wantStatus(t, rec, http.StatusOK)
	if got := string(store.videos[1]); got != testProjection {
		t.Errorf("stored %s, want %s", got, testProjection)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"projection":`+testProjection+`,"video_id":1}` {
		t.Errorf("set response = %s", got)
	}

	// Clear: explicit null stores SQL NULL (a nil RawMessage) and says so.
	rec = put(admin, "/videos/1/projection", `{"projection":null}`)
	wantStatus(t, rec, http.StatusOK)
	if store.videos[1] != nil {
		t.Errorf("clear stored %q, want NULL", store.videos[1])
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"projection":null,"video_id":1}` {
		t.Errorf("clear response = %s", got)
	}

	// Bad input: 400 with the reason, nothing written.
	before := writes
	for body, want := range map[string]string{
		`{"projection":{"profile":"axis-q9999"}}`:               "unknown projection profile",
		`{"projection":{"profile":"axis-p3807-pve","tlit":3}}`:  "unknown field",
		`{"projection":{"profile":"axis-p3807-pve","tilt":95}}`: "tilt must be between -80 and 80",
		`{"projection":{}}`:                             "unknown projection profile",
		`{"projection":"axis-p3807-pve"}`:               "projection:",
		`{"projection":[{"profile":"axis-p3807-pve"}]}`: "projection:",
		`{}`:                           "projection is required",
		`{"profile":"axis-p3807-pve"}`: "projection is required",
		`nope`:                         "invalid JSON",
		``:                             "invalid JSON",
		`{"projection":{"profile":"axis-p3807-pve","tilt":"steep"}}`:     "projection:",
		`{"projection":{"profile":"axis-p3807-pve","sensor_pitch":-90}}`: "sensor_pitch must be between -60 and 60",
	} {
		rec := put(admin, "/videos/1/projection", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body %s: status = %d, want 400", body, rec.Code)
			continue
		}
		if msg := decode[map[string]string](t, rec)["error"]; !strings.Contains(msg, want) {
			t.Errorf("body %s: error %q does not mention %q", body, msg, want)
		}
	}

	// Unknown camera: 404, for a set and for a clear.
	for _, target := range []string{"/videos/9/projection", "/videos/x/projection", "/videos/0/projection"} {
		for _, body := range []string{`{"projection":` + testProjection + `}`, `{"projection":null}`} {
			if rec := put(admin, target, body); rec.Code != http.StatusNotFound {
				t.Errorf("%s %s: status = %d, want 404", target, body, rec.Code)
			}
		}
	}

	// Not an admin: 403 (signed in or not), and the handler never runs.
	for _, ctx := range []context.Context{context.Background(), as("customer", ""), as("customer", "read:things")} {
		if rec := put(ctx, "/videos/1/projection", `{"projection":`+testProjection+`}`); rec.Code != http.StatusForbidden {
			t.Errorf("non-admin: status = %d, want 403", rec.Code)
		}
	}
	if writes != before {
		t.Errorf("%d writes from rejected requests", writes-before)
	}
}

// ── projection in responses ───────────────────────────────────────

// Every row type a player or a stills fetch reads carries the column, as JSON
// null when unset and as the stored object (not a base64 string) when set.
func TestProjectionInRowJSON(t *testing.T) {
	set := json.RawMessage(testProjection)
	for name, rows := range map[string][2]any{
		"ListVideos":              {db.ListVideosRow{}, db.ListVideosRow{Projection: set}},
		"ListVideosByState":       {db.ListVideosByStateRow{}, db.ListVideosByStateRow{Projection: set}},
		"ListVideosBySublocation": {db.ListVideosBySublocationRow{}, db.ListVideosBySublocationRow{Projection: set}},
		"ListVideosByViews":       {db.ListVideosByViewsRow{}, db.ListVideosByViewsRow{Projection: set}},
		"ListVideosByCreated":     {db.ListVideosByCreatedRow{}, db.ListVideosByCreatedRow{Projection: set}},
		"ListVideosPaginated":     {db.ListVideosPaginatedRow{}, db.ListVideosPaginatedRow{Projection: set}},
		"GetVideoByID":            {db.GetVideoByIDRow{}, db.GetVideoByIDRow{Projection: set}},
		"GetVideoBySlug":          {db.GetVideoBySlugRow{}, db.GetVideoBySlugRow{Projection: set}},
		"ListOwnerVideos":         {db.ListOwnerVideosRow{}, db.ListOwnerVideosRow{Projection: set}},
		"GetVideoForOwner":        {db.GetVideoForOwnerRow{}, db.GetVideoForOwnerRow{Projection: set}},
		"ListPendingVideos":       {db.ListPendingVideosRow{}, db.ListPendingVideosRow{Projection: set}},
		"camera page":             {cameraPage{}, cameraPage{Camera: db.GetVideoBySlugRow{Projection: set}}},
		"paginated":               {paginatedResponse{Data: []db.ListVideosPaginatedRow{{}}}, paginatedResponse{Data: []db.ListVideosPaginatedRow{{Projection: set}}}},
	} {
		for i, want := range []string{`"projection":null`, `"projection":` + testProjection} {
			rec := httptest.NewRecorder()
			writeJSON(rec, http.StatusOK, rows[i])
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s: %s missing from %s", name, want, rec.Body.String())
			}
		}
	}
}

// The public lists and the camera page are served from Redis after the first
// request; the projection comes back out of the cache unchanged.
func TestProjectionSurvivesResponseCache(t *testing.T) {
	c := newTestCache(t)
	calls := 0
	h := cachedHandler(c, "videos:camera:la:sub:cam", func(w http.ResponseWriter, r *http.Request) {
		calls++
		writeJSON(w, http.StatusOK, cameraPage{
			Camera: db.GetVideoBySlugRow{VideoID: 7, Title: "Quad", Projection: json.RawMessage(testProjection)},
			Related: []db.ListRelatedVideosRow{
				{VideoID: 8},
			},
		})
	})
	list := cachedHandler(c, "videos:all", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []db.ListVideosRow{{VideoID: 7, Projection: json.RawMessage(testProjection)}, {VideoID: 8}})
	})

	var bodies [2]string
	for i := range bodies {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, "/videos/la/sub/cam", nil))
		wantStatus(t, rec, http.StatusOK)
		bodies[i] = rec.Body.String()
		if hit := rec.Header().Get("X-Cache") == "HIT"; hit != (i == 1) {
			t.Errorf("request %d: cache hit = %v", i, hit)
		}
		page := decode[cameraPage](t, rec)
		if string(page.Camera.Projection) != testProjection {
			t.Errorf("request %d: camera projection = %s", i, page.Camera.Projection)
		}
		// The browser needs the profile and tuning as an object.
		var shape struct {
			Camera struct {
				Projection struct {
					Profile string
					Tilt    float64
				}
			}
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &shape); err != nil || shape.Camera.Projection.Profile != dewarp.ProfileAxisP3807 || shape.Camera.Projection.Tilt != -45 {
			t.Errorf("request %d: projection is not the stored object: %v %s", i, err, rec.Body.String())
		}
	}
	if calls != 1 || bodies[0] != bodies[1] {
		t.Errorf("handler ran %d times; cached body equal = %v", calls, bodies[0] == bodies[1])
	}

	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		list(rec, httptest.NewRequest(http.MethodGet, "/videos", nil))
		rows := decode[[]db.ListVideosRow](t, rec)
		// (A JSON null decodes into a non-pointer RawMessage as "null".)
		if len(rows) != 2 || string(rows[0].Projection) != testProjection || string(rows[1].Projection) != "null" {
			t.Errorf("list request %d: %s", i, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"projection":null`) {
			t.Errorf("list request %d: unset projection is not null: %s", i, rec.Body.String())
		}
	}
}

// The owner dashboard and the review queue carry it too, and redacting a
// private camera's src leaves it alone.
func TestProjectionInOwnerAndReviewResponses(t *testing.T) {
	h := newOwnerHarness(t, false)
	sub := h.store.addSub(userA, statusApproved, 1)
	quad := h.store.addVid(userA, statusActive, sub, "quad")
	plain := h.store.addVid(userA, statusActive, sub, "plain")
	pending := h.store.addVid(userA, statusPending, sub, "new")
	setProjection := func(id int32, private bool) {
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		v := h.store.vids[id]
		v.Projection = json.RawMessage(testProjection)
		if private {
			v.Visibility = visibilityPrivate
		}
		h.store.vids[id] = v
	}
	setProjection(quad, true)
	setProjection(pending, false)

	rec := h.do(as(userA, ""), http.MethodGet, "/me/videos", "")
	wantStatus(t, rec, http.StatusOK)
	got := map[int32]string{}
	for _, v := range decode[[]db.ListOwnerVideosRow](t, rec) {
		got[v.VideoID] = string(v.Projection)
		if v.VideoID == quad && v.Src != hlsPublicSrc(quad, v.Src) {
			t.Errorf("private camera src was not redacted: %s", v.Src)
		}
	}
	if got[quad] != testProjection || got[pending] != testProjection {
		t.Errorf("/me/videos projections = %v", got)
	}
	if !strings.Contains(rec.Body.String(), fmt.Sprintf(`"video_id":%d,"title":"Cam %d"`, plain, plain)) || strings.Count(rec.Body.String(), `"projection":null`) != 1 {
		t.Errorf("/me/videos: the plain camera should be the one null projection: %s", rec.Body.String())
	}

	rec = h.do(as("staff", "admin"), http.MethodGet, "/review", "")
	wantStatus(t, rec, http.StatusOK)
	queue := decode[reviewQueue](t, rec)
	if len(queue.Videos) != 1 || string(queue.Videos[0].Projection) != testProjection {
		t.Errorf("/review videos = %s", rec.Body.String())
	}

	if v := redactOwnerVideo(h.store.video(quad)); string(v.Projection) != testProjection {
		t.Errorf("redaction dropped the projection: %q", v.Projection)
	}
}

// ── stills ────────────────────────────────────────────────────────

// quadFrame is a 1008x448 stand-in for the P3807's frame: four portrait
// panels side by side, each a flat colour.
func quadFrame(t testing.TB) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1008, 448))
	for i, c := range []color.RGBA{{200, 60, 50, 255}, {60, 170, 70, 255}, {50, 90, 210, 255}, {220, 190, 60, 255}} {
		draw.Draw(img, image.Rect(i*252, 0, (i+1)*252, 448), image.NewUniform(c), image.Point{}, draw.Src)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// legacyBrandedSnapshot is brandedSnapshot exactly as it was before DAN-567
// (fetch, decode, stamp), kept here so the tests can assert that a camera
// without a projection still gets byte-identical stills.
func legacyBrandedSnapshot(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream returned %d", resp.StatusCode)
	}
	src, err := jpeg.Decode(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, err
	}
	return stampWatermark(src)
}

// projectionFixture is one fake Restreamer serving the same quad frame for
// every camera, and four cameras: 1 public plain, 2 public with a projection,
// 5 private plain, 6 private with a projection ("member" can view 5 and 6).
type projectionFixture struct {
	r        *chi.Mux
	upstream *httptest.Server
	store    fakeHLSStore
	raw      []byte // the JPEG the camera sends
	legacy   []byte // the pre-DAN-567 still for it
	params   dewarp.Params
}

func newProjectionFixture(t *testing.T) *projectionFixture {
	t.Helper()
	raw := quadFrame(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/memfs/") && strings.HasSuffix(r.URL.Path, ".jpg") {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(raw)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(up.Close)

	store := fakeHLSStore{
		srcs:    map[int32]string{1: up.URL + "/memfs/plain.m3u8", 2: up.URL + "/memfs/quad.m3u8"},
		private: map[int32]string{5: up.URL + "/memfs/priv.m3u8", 6: up.URL + "/memfs/privquad.m3u8"},
		members: map[int32][]string{5: {"member"}, 6: {"member"}},
		projections: map[int32]json.RawMessage{
			2: json.RawMessage(testProjection),
			6: json.RawMessage(testProjection),
		},
	}
	_, _, poster := newHLSHandlers(store, nil, up.Client())
	r := chi.NewRouter()
	r.Get("/hls/{video_id}/poster.jpg", poster)
	mountPrivateRoutes(r, store, newTestCache(t), nil, up.Client())

	legacy, err := legacyBrandedSnapshot(context.Background(), up.Client(), up.URL+"/memfs/plain.jpg")
	if err != nil {
		t.Fatal(err)
	}
	p, err := dewarp.Parse([]byte(testProjection))
	if err != nil {
		t.Fatal(err)
	}
	params, _ := p.Params()
	return &projectionFixture{r: r, upstream: up, store: store, raw: raw, legacy: legacy, params: params}
}

func (f *projectionFixture) get(t *testing.T, ctx context.Context, target string) []byte {
	t.Helper()
	rec := httptest.NewRecorder()
	f.r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("%s: status = %d, type %q, body %.80s", target, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	return rec.Body.Bytes()
}

func jpegSize(t *testing.T, b []byte) image.Point {
	t.Helper()
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return image.Pt(cfg.Width, cfg.Height)
}

// dewarped is what a projection camera's still must be: the frame remapped,
// THEN watermarked (so the watermark is never warped), at the same quality.
func (f *projectionFixture) dewarped(t *testing.T) []byte {
	t.Helper()
	src, err := jpeg.Decode(bytes.NewReader(f.raw))
	if err != nil {
		t.Fatal(err)
	}
	b, err := stampWatermark(dewarp.Remap(src, f.params))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSnapshotForSourceProjection(t *testing.T) {
	f := newProjectionFixture(t)
	ctx := context.Background()
	client := f.upstream.Client()
	src := f.upstream.URL + "/memfs/quad.m3u8"
	upstreamSize := jpegSize(t, f.raw)
	w, h := f.params.OutputSize(upstreamSize.X)
	want := image.Pt(w, h)
	if want == upstreamSize {
		t.Fatalf("test needs a projection that changes the size, got %v both ways", want)
	}

	// No projection — nil, empty, JSON null — is the old pipeline, byte for byte.
	for name, projection := range map[string][]byte{"nil": nil, "empty": {}, "null": []byte("null"), "spaced null": []byte(" null ")} {
		got, err := SnapshotForSource(ctx, client, src, projection)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, f.legacy) {
			t.Errorf("%s projection: still differs from the pre-DAN-567 output (%d vs %d bytes)", name, len(got), len(f.legacy))
		}
		if jpegSize(t, got) != upstreamSize {
			t.Errorf("%s projection: size %v, want the upstream's %v", name, jpegSize(t, got), upstreamSize)
		}
	}

	// A projection: dewarped to OutputSize, then stamped.
	got, err := SnapshotForSource(ctx, client, src, []byte(testProjection))
	if err != nil {
		t.Fatal(err)
	}
	if size := jpegSize(t, got); size != want {
		t.Errorf("dewarped still is %v, want OutputSize %v (upstream %v)", size, want, upstreamSize)
	}
	if !bytes.Equal(got, f.dewarped(t)) {
		t.Error("dewarped still is not stampWatermark(Remap(frame)): the watermark must go on after the dewarp")
	}
	// A stored projection this build cannot use is served un-dewarped, not failed.
	for _, stale := range []string{`{"profile":"axis-retired-model"}`, `{"profile":"axis-p3807-pve","tilt":500}`, `{"profile":"axis-p3807-pve","gone":1}`, `not json`} {
		got, err := SnapshotForSource(ctx, client, src, []byte(stale))
		if err != nil {
			t.Errorf("projection %s: err = %v, want the plain still", stale, err)
			continue
		}
		if !bytes.Equal(got, f.legacy) {
			t.Errorf("projection %s: still is not the un-dewarped one", stale)
		}
	}

	// Upstream errors and non-Restreamer sources behave as before.
	if _, err := SnapshotForSource(ctx, client, "https://example.com/live/x.m3u8", []byte(testProjection)); err != archive.ErrSkip {
		t.Errorf("non-memfs source err = %v, want ErrSkip", err)
	}
	if _, err := SnapshotForSource(ctx, client, f.upstream.URL+"/other/quad.m3u8", []byte(testProjection)); err != archive.ErrSkip {
		t.Errorf("non-memfs path err = %v, want ErrSkip", err)
	}
}

func TestPosterAndPrivateStillProjection(t *testing.T) {
	f := newProjectionFixture(t)
	anon, member := context.Background(), as("member", "")
	upstreamSize := jpegSize(t, f.raw)
	w, h := f.params.OutputSize(upstreamSize.X)
	want := image.Pt(w, h)
	dewarped := f.dewarped(t)

	// Public poster.
	if got := f.get(t, anon, "/hls/1/poster.jpg"); !bytes.Equal(got, f.legacy) {
		t.Errorf("poster of a camera without a projection changed (size %v)", jpegSize(t, got))
	}
	got := f.get(t, anon, "/hls/2/poster.jpg")
	if size := jpegSize(t, got); size != want || size == upstreamSize {
		t.Errorf("poster of the projection camera is %v, want %v (upstream %v)", size, want, upstreamSize)
	}
	if !bytes.Equal(got, dewarped) {
		t.Error("poster of the projection camera is not the dewarped, then watermarked frame")
	}

	// Private still, full size and resized (the resize runs on the dewarped
	// picture, so the thumbnail has its aspect, not the raw frame's).
	if got := f.get(t, member, "/private/videos/5/snapshot.jpg"); !bytes.Equal(got, f.legacy) {
		t.Errorf("private still of a camera without a projection changed (size %v)", jpegSize(t, got))
	}
	got = f.get(t, member, "/private/videos/6/snapshot.jpg")
	if !bytes.Equal(got, dewarped) {
		t.Errorf("private still of the projection camera is %v, want the dewarped %v", jpegSize(t, got), want)
	}
	thumb := jpegSize(t, f.get(t, member, "/private/videos/6/snapshot.jpg?w=320"))
	if wantH := 320 * h / w; thumb.X != 320 || thumb.Y < wantH-1 || thumb.Y > wantH+1 {
		t.Errorf("resized private still is %v, want 320x%d", thumb, wantH)
	}
	plainThumb := jpegSize(t, f.get(t, member, "/private/videos/5/snapshot.jpg?w=320"))
	if wantH := 320 * upstreamSize.Y / upstreamSize.X; plainThumb.X != 320 || plainThumb.Y < wantH-1 || plainThumb.Y > wantH+1 {
		t.Errorf("resized plain still is %v, want 320x%d", plainThumb, wantH)
	}
	// Served again from Redis: the same bytes.
	if again := f.get(t, member, "/private/videos/6/snapshot.jpg"); !bytes.Equal(again, dewarped) {
		t.Error("cached private still differs")
	}
}

// The archive job hands each camera's projection to the capture pipeline, so
// archived frames of a projection camera are dewarped and everyone else's are
// what they always were.
func TestArchiveCaptureProjection(t *testing.T) {
	f := newProjectionFixture(t)
	store := &archive.Store{Dir: t.TempDir()}
	client := f.upstream.Client()
	job := &archive.Job{
		Store: store,
		ListSources: func(context.Context) ([]archive.Source, error) {
			// What main.go builds from ListArchiveSources rows.
			rows := []db.ListArchiveSourcesRow{
				{VideoID: 1, Src: f.store.srcs[1]},
				{VideoID: 2, Src: f.store.srcs[2], Projection: f.store.projections[2]},
			}
			sources := make([]archive.Source, 0, len(rows))
			for _, v := range rows {
				sources = append(sources, archive.Source{VideoID: v.VideoID, Src: v.Src, Projection: v.Projection, IntervalMinutes: 15})
			}
			return sources, nil
		},
		Capture: func(ctx context.Context, s archive.Source) ([]byte, error) {
			return SnapshotForSource(ctx, client, s.Src, s.Projection)
		},
	}
	job.CaptureAll(context.Background(), time.Date(2026, 9, 25, 17, 0, 0, 0, time.UTC))

	read := func(id int) []byte {
		rec := httptest.NewRecorder()
		ServeSnapshots(store, noPrivateCameras).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/snapshots/%d/2026-09-25/1200.jpg", id), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("camera %d frame: status = %d", id, rec.Code)
		}
		return rec.Body.Bytes()
	}
	if !bytes.Equal(read(1), f.legacy) {
		t.Error("archived frame of a camera without a projection changed")
	}
	if !bytes.Equal(read(2), f.dewarped(t)) {
		t.Errorf("archived frame of the projection camera is %v, want the dewarped frame", jpegSize(t, read(2)))
	}
}
