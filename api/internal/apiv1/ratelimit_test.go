package apiv1

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"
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
