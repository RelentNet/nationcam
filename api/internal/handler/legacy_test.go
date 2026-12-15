package handler

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
	"github.com/go-chi/chi/v5"
)

// legacyRouter is a root router shaped like NewRouter's: the same global
// middleware order, a /v1 group, and a sample of real unversioned patterns,
// each answering 200 with its own name.
func legacyRouter(enabled bool) http.Handler {
	r := chi.NewRouter()
	r.Use(mw.RequestID)
	r.Use(deprecatedRoutes(enabled))
	ok := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(name)) }
	}
	r.Route("/v1", func(r chi.Router) {
		r.Get("/catalogue/states", ok("v1"))
		r.Get("/openapi.json", ok("spec"))
	})
	// Deprecated JSON.
	r.Get("/states", ok("states"))
	r.Post("/videos/{id}/approve", ok("approve"))
	r.Route("/me", func(r chi.Router) {
		r.Get("/", ok("me"))
		r.Get("/videos", ok("my videos"))
	})
	r.Route("/streams", func(r chi.Router) {
		r.Get("/{id}", ok("stream"))
	})
	r.Route("/private/videos/{id}", func(r chi.Router) {
		r.Get("/snapshot.jpg", ok("private still"))
		r.Get("/frames", ok("private frames"))
		r.Get("/frames/days", ok("private days"))
		r.Get("/frames/{day}/{file}", ok("private frame"))
	})
	r.Get("/videos/{stateSlug}/{sublocationSlug}/{slug}", ok("camera"))
	r.Get("/videos/{stateSlug}/{sublocationSlug}/{slug}/frames", ok("frames"))
	r.Post("/ads/{id}/impression", ok("impression"))
	// Media.
	r.Get("/health", ok("health"))
	r.Get("/stream-proxy", ok("proxy"))
	r.Get("/hls/{video_id}/index.m3u8", ok("manifest"))
	r.Get("/hls/{video_id}/poster.jpg", ok("poster"))
	r.Get("/hls/{video_id}/{segment}", ok("segment"))
	r.Get("/videos/{id}/stream-token", ok("token"))
	r.Get("/videos/{stateSlug}/{sublocationSlug}/{slug}/snapshot.jpg", ok("still"))
	r.Get("/videos/{stateSlug}/{sublocationSlug}/{slug}/stream.m3u8", ok("stream.m3u8"))
	r.Get("/snapshots/*", ok("archive"))
	r.Get("/uploads/*", ok("upload file"))
	r.Post("/uploads", ok("upload"))
	r.Get("/ads/{id}/click", ok("click"))
	return r
}

// captureLog swaps the default logger for one writing JSON lines to a buffer.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func deprecationLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		if m["msg"] == "deprecated route called" {
			out = append(out, m)
		}
	}
	return out
}

var legacyMediaRequests = []struct{ method, path, body string }{
	{"GET", "/health", "health"},
	{"GET", "/stream-proxy?url=x", "proxy"},
	{"GET", "/hls/7/index.m3u8", "manifest"},
	{"GET", "/hls/7/poster.jpg", "poster"},
	{"GET", "/hls/7/seg_001.ts", "segment"},
	{"GET", "/videos/7/stream-token", "token"},
	{"GET", "/videos/la/beach/pier/snapshot.jpg", "still"},
	{"GET", "/videos/la/beach/pier/stream.m3u8", "stream.m3u8"},
	{"GET", "/snapshots/7/2026-12-01/1200.jpg", "archive"},
	{"GET", "/private/videos/7/snapshot.jpg", "private still"},
	{"GET", "/private/videos/7/frames/2026-12-01/1200.jpg", "private frame"},
	{"GET", "/uploads/logo.png", "upload file"},
	{"POST", "/uploads", "upload"},
	{"GET", "/ads/3/click", "click"},
}

var legacyJSONRequests = []struct{ method, path, body, route string }{
	{"GET", "/states", "states", "/states"},
	{"POST", "/videos/42/approve", "approve", "/videos/{id}/approve"},
	{"GET", "/me", "me", "/me"},
	{"GET", "/me/", "me", "/me"},
	{"GET", "/me/videos", "my videos", "/me/videos"},
	{"GET", "/streams/abc-123", "stream", "/streams/{id}"},
	{"GET", "/private/videos/7/frames", "private frames", "/private/videos/{id}/frames"},
	{"GET", "/private/videos/7/frames/days", "private days", "/private/videos/{id}/frames/days"},
	{"GET", "/videos/la/beach/pier", "camera", "/videos/{stateSlug}/{sublocationSlug}/{slug}"},
	{"GET", "/videos/la/beach/pier/frames", "frames", "/videos/{stateSlug}/{sublocationSlug}/{slug}/frames"},
	{"POST", "/ads/3/impression", "impression", "/ads/{id}/impression"},
}

func TestDeprecatedRouteCarriesHeadersAndLogs(t *testing.T) {
	buf := captureLog(t)
	h := legacyRouter(true)

	for _, c := range legacyJSONRequests {
		buf.Reset()
		req := httptest.NewRequest(c.method, c.path, nil)
		req.Header.Set("User-Agent", "provisioner/1.2")
		req.Header.Set("X-API-Key", "super-secret-key")
		req.Header.Set("X-Request-Id", "req_test_123")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != 200 || rec.Body.String() != c.body {
			t.Errorf("%s %s: %d %q, want the route's own answer %q", c.method, c.path, rec.Code, rec.Body.String(), c.body)
		}
		if got := rec.Header().Get("Deprecation"); got != "true" {
			t.Errorf("%s %s: Deprecation = %q", c.method, c.path, got)
		}
		if got := rec.Header().Get("Link"); got != `</api/v1/openapi.json>; rel="successor-version"` {
			t.Errorf("%s %s: Link = %q", c.method, c.path, got)
		}
		lines := deprecationLines(t, buf)
		if len(lines) != 1 {
			t.Fatalf("%s %s: %d log lines, want 1", c.method, c.path, len(lines))
		}
		l := lines[0]
		if l["level"] != "INFO" || l["method"] != c.method || l["route"] != c.route ||
			l["request_id"] != "req_test_123" || l["user_agent"] != "provisioner/1.2" ||
			l["api_key"] != true || l["bearer"] != false || l["served"] != true {
			t.Errorf("%s %s: log line %v", c.method, c.path, l)
		}
		if strings.Contains(buf.String(), "super-secret-key") {
			t.Errorf("%s %s: the API key value is in the log", c.method, c.path)
		}
	}

	// A bearer is reported as present, never by value; an id never reaches
	// the route field.
	buf.Reset()
	req := httptest.NewRequest("POST", "/videos/42/approve", nil)
	req.Header.Set("Authorization", "Bearer eyJ.secret.token")
	h.ServeHTTP(httptest.NewRecorder(), req)
	lines := deprecationLines(t, buf)
	if len(lines) != 1 || lines[0]["bearer"] != true || lines[0]["api_key"] != false {
		t.Fatalf("bearer call: %v", lines)
	}
	if strings.Contains(buf.String(), "eyJ.secret.token") || strings.Contains(buf.String(), "/videos/42/") {
		t.Errorf("the log carries a token or a raw path: %s", buf.String())
	}
	// The key in the query string counts as presented too.
	buf.Reset()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/streams/abc?apikey=k", nil))
	if lines := deprecationLines(t, buf); len(lines) != 1 || lines[0]["api_key"] != true {
		t.Errorf("apikey in the query: %v", lines)
	}
}

func TestMediaAndV1AreNotDeprecated(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		buf := captureLog(t)
		h := legacyRouter(enabled)
		requests := append([]struct{ method, path, body string }{
			{"GET", "/v1/catalogue/states", "v1"},
			{"GET", "/v1/openapi.json", "spec"},
		}, legacyMediaRequests...)
		for _, c := range requests {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
			if rec.Code != 200 || rec.Body.String() != c.body {
				t.Errorf("legacy=%v %s %s: %d %q, want %q", enabled, c.method, c.path, rec.Code, rec.Body.String(), c.body)
			}
			if rec.Header().Get("Deprecation") != "" || rec.Header().Get("Link") != "" {
				t.Errorf("legacy=%v %s %s: marked deprecated", enabled, c.method, c.path)
			}
		}
		// No route, or a /v1 path with no operation: the router's own 404,
		// unmarked.
		for _, path := range []string{"/nope", "/v1/nope", "/v1"} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
			if rec.Code != 404 || rec.Header().Get("Deprecation") != "" {
				t.Errorf("legacy=%v GET %s: %d deprecation=%q", enabled, path, rec.Code, rec.Header().Get("Deprecation"))
			}
		}
		if lines := deprecationLines(t, buf); len(lines) != 0 {
			t.Errorf("legacy=%v: media or /v1 logged as deprecated: %v", enabled, lines)
		}
	}
}

func TestLegacyRoutesOffAnswers410(t *testing.T) {
	buf := captureLog(t)
	h := legacyRouter(false)
	for _, c := range legacyJSONRequests {
		buf.Reset()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != http.StatusGone {
			t.Errorf("%s %s: %d, want 410", c.method, c.path, rec.Code)
			continue
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("%s %s: Content-Type %q", c.method, c.path, ct)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s %s: body %q", c.method, c.path, rec.Body.String())
		}
		if body["error"] != "gone" || !strings.Contains(body["detail"], "/api/v1") || body["successor"] != "/api/v1/openapi.json" {
			t.Errorf("%s %s: body %v", c.method, c.path, body)
		}
		if rec.Header().Get("Deprecation") != "true" || rec.Header().Get("Link") == "" || rec.Header().Get("X-Request-Id") == "" {
			t.Errorf("%s %s: headers %v", c.method, c.path, rec.Header())
		}
		// Still logged, so a caller that was missed shows up after the switch.
		if lines := deprecationLines(t, buf); len(lines) != 1 || lines[0]["served"] != false || lines[0]["route"] != c.route {
			t.Errorf("%s %s: log %v", c.method, c.path, lines)
		}
	}
}

// Every route NewRouter mounts outside /v1 is in exactly one class, and the
// media class is the agreed list and nothing else. A new unversioned route
// is deprecated from the start (and none should be added: new work goes in
// apiv1); a renamed media route fails here until mediaRoutes follows.
func TestLegacyRouteClasses(t *testing.T) {
	// Nothing is called, so the router can be built on no database. A
	// Restreamer client and key so /streams is mounted too.
	r := NewRouter(nil, nil, &mw.Auth{}, nil, &restreamer.Client{}, "key", nil, "", t.TempDir(), nil, nil, "", nil, "", 0, true, nil, nil, nil, "", nil, nil, nil)
	media := map[string]bool{}
	deprecated := map[string]bool{}
	err := chi.Walk(r, func(_ string, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if len(route) > 1 {
			route = strings.TrimSuffix(route, "/")
		}
		switch {
		case route == "/v1" || strings.HasPrefix(route, "/v1/"):
		case isMediaRoute(route):
			media[route] = true
		default:
			deprecated[route] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for route := range mediaRoutes {
		if !media[route] {
			t.Errorf("media route %s is not mounted: mediaRoutes is out of step with the router", route)
		}
	}
	for _, route := range []string{
		"/states", "/states/{slug}", "/sublocations/{slug}/weather", "/videos", "/videos/paginated",
		"/videos/{stateSlug}/{sublocationSlug}/{slug}", "/videos/{stateSlug}/{sublocationSlug}/{slug}/frames",
		"/videos/{id}/approve", "/videos/{id}/visibility", "/me", "/me/videos", "/me/accounts", "/review",
		"/accounts", "/accounts/{id}/members", "/invites/accept", "/streams", "/streams/{id}", "/streams/{id}/restart",
		"/ads", "/ads/next", "/ads/{id}/impression", "/submissions", "/posts", "/events", "/audio/stations",
		"/private/videos/{id}/frames", "/private/videos/{id}/frames/days",
	} {
		if !deprecated[route] {
			t.Errorf("%s should be a mounted, deprecated route (media=%v)", route, media[route])
		}
	}
	if len(deprecated) < 60 {
		t.Errorf("only %d deprecated routes seen; the walk is missing some", len(deprecated))
	}
}

// The real router with the switch off: the versioned API and a media route
// answer as themselves, an unversioned JSON route is gone.
func TestLegacyRoutesOffOnTheRealRouter(t *testing.T) {
	r := NewRouter(nil, nil, &mw.Auth{}, nil, nil, "", nil, "", t.TempDir(), nil, nil, "", nil, "", 0, false, nil, nil, nil, "", nil, nil, nil)
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec
	}
	if rec := get("/v1/openapi.json"); rec.Code != 200 || rec.Header().Get("Deprecation") != "" {
		t.Errorf("spec: %d deprecation=%q", rec.Code, rec.Header().Get("Deprecation"))
	}
	if rec := get("/v1/credential"); rec.Code != 401 || rec.Header().Get("Deprecation") != "" {
		t.Errorf("/v1/credential with no credential: %d, want v1's own 401", rec.Code)
	}
	// Media: the file server's own 404 for a file that is not there.
	if rec := get("/uploads/missing.png"); rec.Code != 404 || rec.Header().Get("Deprecation") != "" {
		t.Errorf("upload: %d deprecation=%q", rec.Code, rec.Header().Get("Deprecation"))
	}
	for _, path := range []string{"/states", "/me", "/videos/paginated", "/review"} {
		if rec := get(path); rec.Code != http.StatusGone || rec.Header().Get("Deprecation") != "true" {
			t.Errorf("%s: %d, want 410", path, rec.Code)
		}
	}
}

// The server as it ships: no payment provider. The real router is built and
// serves, the webhook is mounted and answers 503 to anything (signed or not)
// without reading a database, and the spec carries the operation.
func TestRouterBootsWithCardPaymentNotSetUp(t *testing.T) {
	r := NewRouter(nil, nil, &mw.Auth{}, nil, nil, "", nil, "", t.TempDir(), nil, nil, "", nil, "", 0, false, nil, nil, nil, "", nil, nil, nil)
	if rec := httptest.NewRecorder(); true {
		r.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/openapi.json", nil))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "receive-stripe-webhook") || !strings.Contains(rec.Body.String(), "get-billing-config") {
			t.Fatalf("spec: %d", rec.Code)
		}
	}
	for _, sig := range []string{"", "t=1,v1=00"} {
		req := httptest.NewRequest("POST", "/v1/billing/stripe/webhook", strings.NewReader(`{"id":"evt_test_1","type":"invoice.paid"}`))
		req.Header.Set("Content-Type", "application/json")
		if sig != "" {
			req.Header.Set("Stripe-Signature", sig)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req) // a nil store: any database read would panic
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "card payment is not set up; contact NationCam") {
			t.Errorf("webhook with signature %q: %d %s", sig, rec.Code, rec.Body.String())
		}
	}
}
