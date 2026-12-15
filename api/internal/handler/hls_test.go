package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

type fakeHLSStore struct {
	srcs    map[int32]string   // only publicly visible cameras are present
	private map[int32]string   // live private cameras (DAN-205)
	members map[int32][]string // camera -> users who can view it (account admins)
	hosts   []string
	// projections is videos.projection per camera (DAN-567); absent = NULL.
	projections map[int32]json.RawMessage
	// accounts is videos.account_id per camera (DAN-585); absent = NULL.
	accounts map[int32]int32
	// billing is the billing columns per account (DAN-627); absent = exempt.
	// Pointers, so a test can freeze and reactivate an account in place.
	billing map[int32]*billing.Columns
	// stillSrcs is videos.still_src per camera; absent = ''.
	stillSrcs map[int32]string
}

// bill fills a row's billing columns from its camera's account.
func (f fakeHLSStore) bill(id int32) (account *int32, c billing.Columns) {
	c.Status = "exempt"
	a, ok := f.accounts[id]
	if !ok {
		return nil, c
	}
	if b := f.billing[a]; b != nil {
		c = *b
	}
	return &a, c
}

func (f fakeHLSStore) ArchiveOwner(_ context.Context, id int32) (db.GetVideoArchiveOwnerRow, error) {
	_, public := f.srcs[id]
	_, private := f.private[id]
	if !public && !private {
		return db.GetVideoArchiveOwnerRow{}, pgx.ErrNoRows
	}
	row := db.GetVideoArchiveOwnerRow{Private: private}
	var c billing.Columns
	row.AccountID, c = f.bill(id)
	row.BillingStatus, row.GraceEndsAt, row.ServiceOverride, row.ServiceOverrideUntil = c.Status, c.GraceEndsAt, c.Override, c.OverrideUntil
	return row, nil
}

func (f fakeHLSStore) PublicVideoSource(_ context.Context, id int32) (db.GetPublicVideoSourceRow, error) {
	if s, ok := f.srcs[id]; ok {
		return db.GetPublicVideoSourceRow{Src: s, Projection: f.projections[id], StillSrc: f.stillSrcs[id]}, nil
	}
	return db.GetPublicVideoSourceRow{}, pgx.ErrNoRows
}

func (f fakeHLSStore) PlayableVideoSource(_ context.Context, id int32) (db.GetPlayableVideoSourceRow, error) {
	row := db.GetPlayableVideoSourceRow{Projection: f.projections[id], StillSrc: f.stillSrcs[id]}
	var c billing.Columns
	row.AccountID, c = f.bill(id)
	row.BillingStatus, row.GraceEndsAt, row.ServiceOverride, row.ServiceOverrideUntil = c.Status, c.GraceEndsAt, c.Override, c.OverrideUntil
	if s, ok := f.srcs[id]; ok {
		row.Src = s
		return row, nil
	}
	if s, ok := f.private[id]; ok {
		row.Src, row.Private = s, true
		return row, nil
	}
	return db.GetPlayableVideoSourceRow{}, pgx.ErrNoRows
}

func (f fakeHLSStore) GetMemberVideoAccess(_ context.Context, arg db.GetMemberVideoAccessParams) (db.GetMemberVideoAccessRow, error) {
	for _, u := range f.members[arg.VideoID] {
		if u == arg.UserID {
			return db.GetMemberVideoAccessRow{Role: roleAdmin, AllCameras: true}, nil
		}
	}
	return db.GetMemberVideoAccessRow{}, pgx.ErrNoRows
}

func (f fakeHLSStore) LicensedHostURLs(context.Context) ([]string, error) { return f.hosts, nil }

const testMaster = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000\ncam_0.m3u8\n"
const testVariant = "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:4.0,\nseg1.ts\n#EXTINF:4.0,\n/other/seg2.ts\n#EXTINF:4.0,\nhttps://elsewhere.example/seg3.ts\n"

func hlsTestServer(t *testing.T) (*chi.Mux, *httptest.Server) {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/memfs/cam.m3u8":
			w.Header().Set("Content-Type", "application/x-mpegURL")
			_, _ = w.Write([]byte(testMaster))
		case "/memfs/cam_0.m3u8":
			_, _ = w.Write([]byte(testVariant))
		case "/memfs/seg1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write([]byte("TSDATA"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(up.Close)

	store := fakeHLSStore{
		srcs: map[int32]string{
			1: up.URL + "/memfs/cam.m3u8",
			2: "https://example.com/live/external.m3u8", // not Restreamer
		},
		hosts: []string{"https://www.licensed-host.com/rodeo", "ranch.example"},
	}
	manifest, segment, poster := newHLSHandlers(store, nil, up.Client())
	r := chi.NewRouter()
	r.Get("/hls/{video_id}/index.m3u8", manifest)
	r.Get("/hls/{video_id}/poster.jpg", poster)
	r.Get("/hls/{video_id}/{segment}", segment)
	return r, up
}

// hlsGet requests target. Unless hdr names X-HLS-Token itself (an empty value
// sends none), a valid player token for the camera in the path is attached,
// as StreamPlayer does (DAN-242), so these DAN-241 tests keep exercising the
// Referer gate and the rewriting behind the signature check.
func hlsGet(r http.Handler, target string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if _, ok := hdr[hlsTokenHeader]; !ok {
		if parts := strings.Split(target, "/"); len(parts) > 2 {
			if id, err := strconv.ParseInt(parts[2], 10, 32); err == nil {
				req.Header.Set(hlsTokenHeader, currentHLSSigner().playerToken(int32(id), hlsNow().Add(hlsTokenTTL).Unix()))
			}
		}
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestHLSRefererGate(t *testing.T) {
	r, _ := hlsTestServer(t)
	const path = "/hls/1/index.m3u8"

	for name, hdr := range map[string]map[string]string{
		"no headers":      nil,
		"foreign referer": {"Referer": "https://evil.example/page"},
		"foreign origin":  {"Origin": "https://evil.example"},
		"lookalike":       {"Referer": "https://nationcam.com.evil.example/"},
		"overwatch lookalike": {
			"Referer": "https://overwatch.nationcam.com.evil.example/",
		},
		"other subdomain": {"Referer": "https://other.nationcam.com/"},
		"origin null":     {"Origin": "null"},
		"ok referer, bad origin": {
			"Referer": "https://nationcam.com/x", "Origin": "https://evil.example",
		},
	} {
		if rec := hlsGet(r, path, hdr); rec.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", name, rec.Code)
		}
	}

	for name, hdr := range map[string]map[string]string{
		"nationcam referer": {"Referer": "https://nationcam.com/locations/x"},
		"www nationcam":     {"Referer": "https://www.nationcam.com/"},
		"origin only":       {"Origin": "https://nationcam.com"},
		"localhost dev":     {"Referer": "http://localhost:3131/embed/x"},
		"overwatch referer": {"Referer": "https://overwatch.nationcam.com/dashboard/overwatch"},
		"overwatch origin":  {"Origin": "https://overwatch.nationcam.com"},
		"licensed host":     {"Referer": "https://licensed-host.com/rodeo/page"},
		"licensed www":      {"Referer": "https://www.licensed-host.com/"},
		"licensed (no www)": {"Origin": "https://ranch.example"},
	} {
		if rec := hlsGet(r, path, hdr); rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", name, rec.Code)
		}
	}

	// Segments are gated the same way.
	if rec := hlsGet(r, "/hls/1/seg1.ts", nil); rec.Code != http.StatusForbidden {
		t.Errorf("segment without referer = %d, want 403", rec.Code)
	}
	rec := hlsGet(r, "/hls/1/seg1.ts", map[string]string{"Referer": "https://nationcam.com/"})
	if rec.Code != http.StatusOK || rec.Body.String() != "TSDATA" {
		t.Errorf("segment = %d %q, want 200 TSDATA", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "video/mp2t" {
		t.Errorf("segment content-type = %q", ct)
	}
}

func TestHLSManifestRewriting(t *testing.T) {
	r, _ := hlsTestServer(t)
	hdr := map[string]string{"Referer": "https://nationcam.com/"}

	rec := hlsGet(r, "/hls/1/index.m3u8", hdr)
	if got := rec.Body.String(); !strings.Contains(got, "\n/api/hls/1/cam_0.m3u8\n") {
		t.Errorf("master not rewritten:\n%s", got)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/vnd.apple.mpegurl" {
		t.Errorf("manifest content-type = %q", ct)
	}

	rec = hlsGet(r, "/hls/1/cam_0.m3u8", hdr)
	got := rec.Body.String()
	for _, want := range []string{
		`URI="/api/hls/1/init.mp4"`,
		"\n/api/hls/1/seg1.ts\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("variant missing %q:\n%s", want, got)
		}
	}
	// Absolute-path URI in another directory and a foreign host are not
	// fetchable around the proxy.
	for _, bad := range []string{"seg2.ts", "elsewhere.example", "http://"} {
		if strings.Contains(got, bad) {
			t.Errorf("variant still references %q:\n%s", bad, got)
		}
	}
}

func TestHLSInvisibleOrUnsupportedVideo(t *testing.T) {
	r, _ := hlsTestServer(t)
	hdr := map[string]string{"Referer": "https://nationcam.com/"}
	for _, target := range []string{
		"/hls/99/index.m3u8",    // not publicly visible (pending/rejected/missing)
		"/hls/99/seg1.ts",       // same, segment route
		"/hls/2/index.m3u8",     // visible but not Restreamer-backed
		"/hls/abc/index.m3u8",   // bad id
		"/hls/1/..%2Fsecret.ts", // traversal
		"/hls/1/seg1.exe",       // extension not allowed
		"/hls/1/missing.ts",     // upstream 404
	} {
		if rec := hlsGet(r, target, hdr); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", target, rec.Code)
		}
	}
}

func TestHLSPosterCache(t *testing.T) {
	const (
		path    = "/hls/19/poster.jpg"
		fresh   = "videos:snapshot:id:19"
		private = "videos:private-snapshot:19"
	)
	now := time.Now()
	oldClock := hlsSrcClock
	hlsSrcClock = func() time.Time { return now }
	t.Cleanup(func() { hlsSrcClock = oldClock })
	c, redis := newReadableCache(t)
	redis.plant(private, "private frame")
	store := fakeHLSStore{
		srcs:        map[int32]string{19: "https://dot.example/live.m3u8"},
		stillSrcs:   map[int32]string{19: "https://dot.example/camera"},
		projections: make(map[int32]json.RawMessage),
	}
	src, _ := store.PublicVideoSource(t.Context(), 19)
	scope := posterScope(19, src)
	stale := "videos:poster:stale:id:" + scope
	retry := "videos:poster:retry:id:" + scope
	frame := gradientJPEG(t, 320, 180)
	calls := 0
	old := externalStillClient
	t.Cleanup(func() { externalStillClient = old })
	externalStillClient = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		rec := httptest.NewRecorder()
		if frame == nil {
			rec.WriteHeader(http.StatusForbidden)
		} else {
			_, _ = rec.Write(frame)
		}
		return rec.Result(), nil
	})}
	_, _, poster := newHLSHandlers(store, c, NewSnapshotClient())
	r := chi.NewRouter()
	r.Get("/hls/{video_id}/poster.jpg", poster)
	get := func(status, wantCalls int, staleHeader, cacheControl string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != status || calls != wantCalls {
			t.Fatalf("status %d, upstream calls %d; want %d, %d", rec.Code, calls, status, wantCalls)
		}
		if rec.Header().Get("X-Poster-Stale") != staleHeader || rec.Header().Get("Cache-Control") != cacheControl {
			t.Fatalf("unexpected poster headers: %v", rec.Header())
		}
		if status == http.StatusOK {
			if rec.Header().Get("Content-Type") != "image/jpeg" {
				t.Fatalf("unexpected content type: %v", rec.Header())
			}
			decodeSize(t, rec.Body.Bytes())
		}
		return rec.Body.String()
	}

	const normal, fallback = "public, max-age=60", "public, max-age=30"
	first := get(200, 1, "", normal)
	if first == string(frame) || cacheGet(t.Context(), c, fresh) != first || cacheGet(t.Context(), c, stale) != first {
		t.Fatal("both keys must hold the processed JPEG")
	}
	frame = nil
	if get(200, 1, "", normal) != first {
		t.Fatal("fresh hit changed the image")
	}
	redis.forget(fresh)
	// The failed still and the failed HLS playlist cost one call each.
	// Backoff must suppress both on the next request.
	for range 2 {
		if get(200, 3, "1", fallback) != first {
			t.Fatal("fetch failure and backoff must return the last good frame")
		}
	}
	if cacheGet(t.Context(), c, fresh) != "" {
		t.Fatal("stale frame promoted to fresh")
	}

	// Hits reuse the public lookup, but revocation must take effect at
	// hlsSrcTTL even when the retry marker and last good frame remain.
	delete(store.srcs, 19)
	now = now.Add(hlsSrcTTL - time.Nanosecond)
	get(200, 3, "1", fallback)
	now = now.Add(time.Nanosecond)
	get(404, 3, "", "")
	store.srcs[19] = src.Src
	redis.forget(retry)
	frame = gradientJPEG(t, 640, 360)
	next := get(200, 4, "", normal)
	if next == first || cacheGet(t.Context(), c, stale) != next || cacheGet(t.Context(), c, fresh) != next {
		t.Fatal("recovery must replace both frames")
	}
	delete(store.srcs, 19)
	get(200, 4, "", normal)
	now = now.Add(hlsSrcTTL)
	get(404, 4, "", "")

	// A private still is never a fallback for a public poster.
	store.srcs[19] = src.Src
	frame = nil
	redis.forget(fresh)
	redis.forget(stale)
	for range 2 {
		if body := get(502, 6, "", ""); strings.TrimSpace(body) != `{"error":"snapshot unavailable"}` {
			t.Fatalf("cold failure: %q", body)
		}
	}
	if cacheGet(t.Context(), c, private) != "private frame" {
		t.Fatal("public poster overwrote the private snapshot")
	}

	// Leave both the old backoff and its frame in Redis. Each edit must
	// try the publisher again and must not serve the previous image.
	redis.plant(stale, next)
	for i, edited := range []db.GetPublicVideoSourceRow{
		{Src: src.Src, StillSrc: src.StillSrc + "/other"},
		{Src: src.Src + "?other", StillSrc: src.StillSrc},
		{Src: src.Src, StillSrc: src.StillSrc, Projection: json.RawMessage("null")},
	} {
		store.srcs[19], store.stillSrcs[19] = edited.Src, edited.StillSrc
		store.projections[19] = edited.Projection
		now = now.Add(hlsSrcTTL)
		get(502, 8+2*i, "", "")
	}
}

func TestHLSPosterConcurrentMiss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		release := make(chan struct{})
		jpg := gradientJPEG(t, 320, 180)
		client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			calls.Add(1)
			<-release
			rec := httptest.NewRecorder()
			_, _ = rec.Write(jpg)
			return rec.Result(), nil
		})}
		const source = "https://stream.example/memfs/cam.m3u8"
		store := fakeHLSStore{srcs: map[int32]string{1: source, 2: source}}
		_, _, poster := newHLSHandlers(store, nil, client)
		r := chi.NewRouter()
		r.Get("/hls/{video_id}/poster.jpg", poster)
		for _, id := range []string{"1", "1", "2"} {
			go func() {
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/hls/"+id+"/poster.jpg", nil))
				if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
					t.Errorf("poster %s: status %d, size %d", id, rec.Code, rec.Body.Len())
				}
			}()
		}
		synctest.Wait()
		pending := calls.Load()
		close(release)
		synctest.Wait()
		if pending != 2 || calls.Load() != 2 {
			t.Fatalf("got %d pending, %d total requests, want one per camera", pending, calls.Load())
		}
	})
}

func TestHLSPublicSrc(t *testing.T) {
	if got := hlsPublicSrc(7, "https://streamer.nationcam.com/memfs/abc.m3u8"); got != "/api/hls/7/index.m3u8" {
		t.Errorf("restreamer src = %q", got)
	}
	ext := "https://example.com/live/stream.m3u8"
	if got := hlsPublicSrc(7, ext); got != ext {
		t.Errorf("external src = %q, want unchanged", got)
	}
	if !hlsProxySrc.MatchString("/api/hls/7/index.m3u8") || hlsProxySrc.MatchString(ext) {
		t.Error("hlsProxySrc mismatch")
	}
}

func TestHostFromURLish(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.Example.com/a?b=1": "example.com",
		"example.com/path":              "example.com",
		"":                              "",
		"http://host.example:8080":      "host.example",
	} {
		if got := hostFromURLish(in); got != want {
			t.Errorf("hostFromURLish(%q) = %q, want %q", in, got, want)
		}
	}
	_ = url.URL{}
}

// Restreamer answers a media playlist requested without ?session= with a stub
// that points back at the same playlist plus a session, and puts the session
// on every segment URI. The proxy has to carry it both ways; dropping it sent
// the player round the stub forever (every Restreamer camera, first deploy of
// the proxy).
func TestHLSRestreamerSessionIsCarried(t *testing.T) {
	const sess = "mhf2bS9qYK3n752Vtv7Mxq"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.URL.Query().Get("session")
		switch r.URL.Path {
		case "/memfs/cam.m3u8":
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000\ncam_output_0.m3u8?session=" + sess + "\n"))
		case "/memfs/cam_output_0.m3u8":
			if got != sess {
				_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1024\ncam_output_0.m3u8?session=" + sess + "\n"))
				return
			}
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-TARGETDURATION:3\n#EXTINF:3.3,\ncam_output_0_0001.ts?session=" + sess + "\n"))
		case "/memfs/cam_output_0_0001.ts":
			_, _ = w.Write([]byte("TS:" + got))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(up.Close)

	store := fakeHLSStore{srcs: map[int32]string{1: up.URL + "/memfs/cam.m3u8"}}
	manifest, segment, _ := newHLSHandlers(store, nil, up.Client())
	r := chi.NewRouter()
	r.Get("/hls/{video_id}/index.m3u8", manifest)
	r.Get("/hls/{video_id}/{segment}", segment)
	hdr := map[string]string{"Referer": "https://nationcam.com/"}

	// uri returns the first URI line of a playlist, as a path under the test
	// router (which mounts the handlers without the /api prefix).
	uri := func(body string) string {
		for _, l := range strings.Split(body, "\n") {
			if l != "" && !strings.HasPrefix(l, "#") {
				return strings.TrimPrefix(l, "/api")
			}
		}
		t.Fatalf("no URI in playlist:\n%s", body)
		return ""
	}

	master := hlsGet(r, "/hls/1/index.m3u8", hdr).Body.String()
	variantURL := uri(master)
	if want := "/hls/1/cam_output_0.m3u8?session=" + sess; variantURL != want {
		t.Fatalf("variant URI = %q, want %q", variantURL, want)
	}

	variant := hlsGet(r, variantURL, hdr).Body.String()
	if strings.Contains(variant, "EXT-X-STREAM-INF") {
		t.Fatalf("variant request got the session stub again:\n%s", variant)
	}
	segURL := uri(variant)
	if want := "/hls/1/cam_output_0_0001.ts?session=" + sess; segURL != want {
		t.Fatalf("segment URI = %q, want %q", segURL, want)
	}
	if got := hlsGet(r, segURL, hdr).Body.String(); got != "TS:"+sess {
		t.Errorf("segment body = %q, want the session passed upstream", got)
	}

	// A session that is not a plain token is not passed on.
	if got := hlsGet(r, "/hls/1/cam_output_0_0001.ts?session=a%26b%3Dc", hdr).Body.String(); got != "TS:" {
		t.Errorf("bad session reached upstream: %q", got)
	}

	// Signed URLs (native players) keep the session next to the signature.
	exp := hlsNow().Add(time.Hour).Unix()
	out := string(rewriteHLSManifest(
		[]byte("#EXTM3U\ncam_output_0.m3u8?session="+sess+"\n"), 1,
		mustParseURL(t, up.URL+"/memfs/cam.m3u8"), hlsURISigner(1, exp)))
	if !strings.Contains(out, "sig=") || !strings.Contains(out, "&session="+sess) {
		t.Errorf("signed URI lost the session:\n%s", out)
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
