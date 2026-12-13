package apiv1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
)

// memCounter is the Redis counter in memory: one count per key per window.
type memCounter struct {
	mu   sync.Mutex
	n    map[string]int64
	fail bool
}

func (m *memCounter) hit(_ context.Context, key string, window time.Duration, now time.Time) (int64, error) {
	if m.fail {
		return 0, errors.New("redis is down")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	k := key + ":" + strconv.FormatInt(now.UnixNano()/int64(window), 10)
	m.n[k]++
	return m.n[k], nil
}

func TestRateLimits(t *testing.T) {
	store := newFakeStore()
	seedCameras(store)
	counter := &memCounter{n: map[string]int64{}}
	now := time.Date(2026, 12, 4, 12, 0, 20, 0, time.UTC)
	h := routerFor(t, Deps{Store: store, RateLimits: RateLimits{
		TokenPerMinute: 3, SessionPerMinute: 5, Hit: counter.hit, Now: func() time.Time { return now },
	}})
	tok := mustCreate(t, h, "read:cameras").Token   // one session request by alice
	other := mustCreate(t, h, "read:cameras").Token // two

	get := func(headers map[string]string) (int, http.Header) {
		rec := call(t, h, http.MethodGet, "/v1/credential", headers, nil)
		if rec.Code == http.StatusTooManyRequests {
			if e := decodeError(t, rec); e.Code != "rate_limited" {
				t.Errorf("code = %q", e.Code)
			}
		}
		return rec.Code, rec.Header()
	}

	for i := 1; i <= 3; i++ {
		s, hd := get(bearer(tok))
		if s != 200 || hd.Get("RateLimit-Limit") != "3" || hd.Get("RateLimit-Remaining") != strconv.Itoa(3-i) || hd.Get("RateLimit-Reset") != "40" {
			t.Errorf("request %d: %d limit=%s remaining=%s reset=%s", i, s, hd.Get("RateLimit-Limit"), hd.Get("RateLimit-Remaining"), hd.Get("RateLimit-Reset"))
		}
	}
	s, hd := get(bearer(tok))
	if s != 429 || hd.Get("Retry-After") != "40" || hd.Get("RateLimit-Remaining") != "0" {
		t.Errorf("fourth: %d retry-after=%q remaining=%q", s, hd.Get("Retry-After"), hd.Get("RateLimit-Remaining"))
	}
	// Another token and a signed-in person are counted on their own.
	if s, _ := get(bearer(other)); s != 200 {
		t.Errorf("another token: %d", s)
	}
	if s, hd := get(as("alice")); s != 200 || hd.Get("RateLimit-Limit") != "5" || hd.Get("RateLimit-Remaining") != "2" {
		t.Errorf("alice: %d %s/%s", s, hd.Get("RateLimit-Remaining"), hd.Get("RateLimit-Limit"))
	}
	if s, _ := get(as("victor")); s != 200 {
		t.Errorf("victor: %d", s)
	}
	// The next minute starts fresh.
	now = now.Add(time.Minute)
	if s, hd := get(bearer(tok)); s != 200 || hd.Get("RateLimit-Remaining") != "2" {
		t.Errorf("next window: %d remaining=%s", s, hd.Get("RateLimit-Remaining"))
	}
	// The spec and a request with no credential are not counted.
	before := len(counter.n)
	do(t, h, http.MethodGet, "/v1/openapi.json", nil)
	get(nil)
	if len(counter.n) != before {
		t.Error("an uncredentialed request was counted")
	}
	// The counter is down: requests go through.
	counter.fail = true
	for i := 0; i < 10; i++ {
		if s, _ := get(bearer(tok)); s != 200 {
			t.Fatalf("counter down, request %d: %d", i, s)
		}
	}
}

// The website's allowance per visitor: roomy by default (a crawler reading
// 30 server-rendered pages a minute makes several hundred catalogue calls),
// and SITE_RATE_LIMIT overrides it.
func TestSiteRateDefaultAndOverride(t *testing.T) {
	site := &Principal{Kind: kindSite, Visitor: "203.0.113.7"}
	if _, limit := (RateLimits{}).limitFor(site); limit != 1800 {
		t.Errorf("default site limit = %d, want 1800", limit)
	}
	if DefaultSiteRate < 30*15 {
		t.Errorf("DefaultSiteRate %d does not cover 30 pages of 15 calls a minute", DefaultSiteRate)
	}
	if _, limit := (RateLimits{SitePerMinute: 4000}).limitFor(site); limit != 4000 {
		t.Errorf("configured site limit = %d, want 4000", limit)
	}
}

// Website requests that name no visitor are every such render at once, so
// their one bucket gets ten visitors' worth: a proxy that passes no address
// header must not throttle the whole site at one visitor's number.
func TestSiteSharedBucketGetsTenTimesTheVisitorAllowance(t *testing.T) {
	shared := &Principal{Kind: kindSite, Visitor: siteVisitor("  ")}
	named := &Principal{Kind: kindSite, Visitor: siteVisitor("203.0.113.7")}

	key, limit := (RateLimits{}).limitFor(shared)
	if key != "v1:rate:s:"+sharedVisitor || limit != 10*DefaultSiteRate {
		t.Errorf("shared bucket = %q limit %d, want the shared key and %d", key, limit, 10*DefaultSiteRate)
	}
	if _, limit := (RateLimits{}).limitFor(named); limit != DefaultSiteRate {
		t.Errorf("a named visitor's limit = %d, want %d", limit, DefaultSiteRate)
	}
	if _, limit := (RateLimits{SitePerMinute: 50}).limitFor(shared); limit != 500 {
		t.Errorf("configured shared limit = %d, want 500", limit)
	}
}

// The two image operations are fetched once per thumbnail by the web app, so
// a sign-in session's calls to them are not counted. A token's are.
func TestImageOperationsAreNotCountedForSessions(t *testing.T) {
	store := newFakeStore()
	seedCameras(store)
	snaps := &archive.Store{Dir: t.TempDir()}
	day, _ := time.ParseInLocation("2006-01-02", "2026-07-01", archive.Location)
	if _, err := snaps.Write(archive.KeyOf(10, store.camera(10).AccountID), day.Add(14*time.Hour+30*time.Minute), []byte("jpeg")); err != nil {
		t.Fatal(err)
	}
	counter := &memCounter{n: map[string]int64{}}
	now := time.Date(2026, 12, 4, 12, 0, 20, 0, time.UTC)
	h := routerFor(t, Deps{
		Store: store, Snapshots: snaps,
		Still: func(context.Context, int32, int) ([]byte, error) { return []byte("still"), nil },
		RateLimits: RateLimits{
			TokenPerMinute: 3, SessionPerMinute: 3, Hit: counter.hit, Now: func() time.Time { return now },
		},
	})
	tok := mustCreate(t, h, "read:archive").Token // alice's first counted request
	images := []string{"/v1/cameras/10/still.jpg", "/v1/cameras/10/frames/2026-07-01/1430.jpg"}

	// A session: far more images than its allowance, none counted.
	for i := 0; i < 10; i++ {
		for _, path := range images {
			rec := call(t, h, http.MethodGet, path, as("alice"), nil)
			if rec.Code != 200 || rec.Header().Get("RateLimit-Limit") != "" {
				t.Fatalf("session image %s #%d: %d RateLimit-Limit=%q", path, i, rec.Code, rec.Header().Get("RateLimit-Limit"))
			}
		}
	}
	// Its other calls still are, and the images took nothing from them.
	rec := call(t, h, http.MethodGet, "/v1/credential", as("alice"), nil)
	if rec.Code != 200 || rec.Header().Get("RateLimit-Remaining") != "1" {
		t.Errorf("session JSON call after the images: %d remaining=%s, want 200 and 1", rec.Code, rec.Header().Get("RateLimit-Remaining"))
	}
	// The frame list is JSON, not an image: counted.
	rec = call(t, h, http.MethodGet, "/v1/cameras/10/frames?day=2026-07-01", as("alice"), nil)
	if rec.Code != 200 || rec.Header().Get("RateLimit-Remaining") != "0" {
		t.Errorf("session frame list: %d remaining=%s, want 200 and 0", rec.Code, rec.Header().Get("RateLimit-Remaining"))
	}
	if rec := call(t, h, http.MethodGet, "/v1/credential", as("alice"), nil); rec.Code != 429 {
		t.Errorf("session over its limit: %d, want 429", rec.Code)
	}
	// Uncounted is not unchecked: the credential and the camera check hold,
	// over the limit or not.
	if rec := call(t, h, http.MethodGet, images[0], as("alice"), nil); rec.Code != 200 {
		t.Errorf("session image while over the limit: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodGet, "/v1/cameras/20/still.jpg", as("alice"), nil); rec.Code != 404 {
		t.Errorf("another account's camera: %d, want 404", rec.Code)
	}
	if rec := call(t, h, http.MethodGet, images[0], nil, nil); rec.Code != 401 {
		t.Errorf("no credential: %d, want 401", rec.Code)
	}

	// A token: every image counts.
	for i, path := range []string{images[0], images[1], images[0]} {
		rec := call(t, h, http.MethodGet, path, bearer(tok), nil)
		if rec.Code != 200 || rec.Header().Get("RateLimit-Remaining") != strconv.Itoa(2-i) {
			t.Errorf("token image %d: %d remaining=%s", i, rec.Code, rec.Header().Get("RateLimit-Remaining"))
		}
	}
	if rec := call(t, h, http.MethodGet, images[1], bearer(tok), nil); rec.Code != 429 {
		t.Errorf("token's fourth image: %d, want 429", rec.Code)
	}

	// The marking is on exactly these two operations.
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Uncounted   bool   `json:"x-session-uncounted"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(do(t, h, http.MethodGet, "/v1/openapi.json", nil).Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	var marked []string
	for _, item := range spec.Paths {
		for _, op := range item {
			if op.Uncounted {
				marked = append(marked, op.OperationID)
			}
		}
	}
	slices.Sort(marked)
	if !slices.Equal(marked, []string{"get-camera-frame", "get-camera-still"}) {
		t.Errorf("operations a session is not counted for = %v", marked)
	}
}
