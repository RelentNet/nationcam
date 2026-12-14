package handler

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
	dbschema "github.com/brandon-relentnet/nationcam/api/sql"
)

// The public weather, conditions, alerts and lightning routes, byte for byte
// (DAN-588). The files under testdata/golden were written from the handlers
// as they stood before they were split into a public half and a core that
// takes coordinates; the split, and anything later, must leave every status,
// header and body here exactly as it was.
//
// UPDATE_GOLDEN=1 rewrites the files. Only do that for a change to a public
// response that is meant.
//
// One such change so far: visibility_mi in public_weather.golden went from
// 9.99997514515231 to 3.047992424242424. Open-Meteo answers visibility in
// feet when precipitation_unit=inch is asked for (current_units says "ft",
// which upstream_forecast_weather.json now carries, as the real answer
// does); the handler had read the 16093.4 as metres, 3.28 times too far.
// No other byte of the goldens changed with it.
//
// The review fixes after that only added exchanges at the end of each file
// (more cache hits, more upstream failures, the lightning 503 with strikes
// in the buffer, weather entries under the old cache key); no exchange that
// was there changed.

// ── Upstream stand-in ────────────────────────────────────────────────

// goldenUpstream answers the weather services' requests from files, so the
// public handlers run whole (their own URLs, their own parsing) with no
// network. down lists hosts that answer 503.
type goldenUpstream struct {
	mu    sync.Mutex
	down  map[string]bool
	calls []string // host + path of each request, in order
}

func (u *goldenUpstream) RoundTrip(req *http.Request) (*http.Response, error) {
	u.mu.Lock()
	u.calls = append(u.calls, req.URL.Host+req.URL.Path)
	down := u.down[req.URL.Host]
	u.mu.Unlock()

	answer := func(status int, body string) (*http.Response, error) {
		rec := httptest.NewRecorder()
		rec.WriteHeader(status)
		_, _ = rec.WriteString(body)
		res := rec.Result()
		res.Request = req
		return res, nil
	}
	if down {
		return answer(http.StatusServiceUnavailable, "down")
	}
	file := ""
	switch req.URL.Host + req.URL.Path {
	case "api.open-meteo.com/v1/forecast":
		// The weather panel asks for two days, the conditions page for three.
		file = "golden/upstream_forecast_weather.json"
		if req.URL.Query().Get("forecast_days") == "3" {
			file = "golden/upstream_forecast_conditions.json"
		}
	case "marine-api.open-meteo.com/v1/marine":
		file = "golden/upstream_marine.json"
	case "air-quality-api.open-meteo.com/v1/air-quality":
		file = "golden/upstream_air.json"
	case "api.tidesandcurrents.noaa.gov/mdapi/prod/webapi/stations.json":
		file = "noaa_stations.json"
	case "api.tidesandcurrents.noaa.gov/api/prod/datagetter":
		file = "golden/upstream_tide_predictions.json"
	case "waterservices.usgs.gov/nwis/iv/":
		file = "usgs_sites.json"
	default:
		return answer(http.StatusNotFound, "no fixture for "+req.URL.String())
	}
	body, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		return nil, err
	}
	return answer(http.StatusOK, string(body))
}

func (u *goldenUpstream) setDown(hosts ...string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.down = map[string]bool{}
	for _, h := range hosts {
		u.down[h] = true
	}
}

func (u *goldenUpstream) callCount() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.calls)
}

// useGoldenUpstream points the weather handlers' HTTP client at the stand-in
// for one test.
func useGoldenUpstream(t *testing.T) *goldenUpstream {
	t.Helper()
	u := &goldenUpstream{}
	old := weatherClient.Transport
	weatherClient.Transport = u
	t.Cleanup(func() { weatherClient.Transport = old })
	return u
}

// ── A cache whose keys a test can read ───────────────────────────────

func newReadableCache(t *testing.T) (*cache.Cache, *fakeRedisServer) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	fr := &fakeRedisServer{data: map[string]string{}, ln: ln}
	go fr.serve()
	t.Cleanup(func() { _ = ln.Close() })
	c, err := cache.New(context.Background(), "redis://"+ln.Addr().String()+"/0")
	if err != nil {
		t.Fatalf("cache.New: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, fr
}

func (fr *fakeRedisServer) keys() []string {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	out := make([]string, 0, len(fr.data))
	for k, v := range fr.data {
		if v != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// plant stores a value as if a handler had cached it.
func (fr *fakeRedisServer) plant(key, value string) {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.data[key] = value
}

// forget empties the keys with this prefix: a handler reads an empty value
// as a miss, which is how a test lets a cached answer "expire".
func (fr *fakeRedisServer) forget(prefix string) {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	for k := range fr.data {
		if strings.HasPrefix(k, prefix) {
			fr.data[k] = ""
		}
	}
}

// ── Recording and comparing ──────────────────────────────────────────

var goldenFetchedAt = regexp.MustCompile(`"fetched_at":"[^"]*"`)

// goldenExchange is one request and everything the handler answered: status,
// every header, and the body exactly as written (only fetched_at, which is
// the wall clock, is replaced).
func goldenExchange(h http.Handler, name, path string) string {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var b strings.Builder
	fmt.Fprintf(&b, "== %s\nGET %s\n%d\n", name, path, rec.Code)
	keys := make([]string, 0, len(rec.Header()))
	for k := range rec.Header() {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "%s: %s\n", k, strings.Join(rec.Header()[k], ", "))
	}
	body := goldenFetchedAt.ReplaceAllString(rec.Body.String(), `"fetched_at":"<now>"`)
	fmt.Fprintf(&b, "\n%s\n", strings.ReplaceAll(body, "\n", "\\n\n"))
	return b.String()
}

func checkGolden(t *testing.T, file, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", file)
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (UPDATE_GOLDEN=1 writes it)", err)
	}
	if string(want) != got {
		t.Errorf("%s: the public response changed.\n--- was\n%s\n--- now\n%s", file, want, got)
	}
}

// ── The cases ────────────────────────────────────────────────────────

// The locations the weather and conditions cases use. With a database they
// are rows (publicSiteDB); without one they are a lookup that answers as the
// public query does (publicSiteFake, after the split).
const (
	goldenVenice     = "venice-marina" // tide station in range, no river gauge
	goldenNewOrleans = "new-orleans"   // river gauge in range, no tide station
	goldenPinned     = "pinned-pier"   // tide station pinned, river switched off
	goldenNoCoords   = "no-coordinates"
	goldenPrivate    = "secret-yard" // private: must stay a 404 on every public route
	goldenPending    = "pending-pier"
)

const (
	hostForecast = "api.open-meteo.com"
	hostMarine   = "marine-api.open-meteo.com"
	hostAir      = "air-quality-api.open-meteo.com"
	hostTides    = "api.tidesandcurrents.noaa.gov"
	hostUSGS     = "waterservices.usgs.gov"
)

// publicWeatherExchanges runs the weather route through every answer it has.
func publicWeatherExchanges(h http.Handler, up *goldenUpstream, fr *fakeRedisServer) string {
	path := func(slug string) string { return "/sublocations/" + slug + "/weather" }
	var b strings.Builder
	up.setDown()
	b.WriteString(goldenExchange(h, "first read", path(goldenVenice)))
	b.WriteString(goldenExchange(h, "second read is the cached one", path(goldenVenice)))
	fr.forget(weatherKeyPrefix)
	up.setDown(hostForecast)
	b.WriteString(goldenExchange(h, "weather service down, an earlier reading is kept", path(goldenVenice)))
	fr.forget("stale:" + weatherKeyPrefix)
	b.WriteString(goldenExchange(h, "weather service down, nothing kept", path(goldenVenice)))
	up.setDown(hostMarine, hostAir)
	b.WriteString(goldenExchange(h, "marine and air quality down", path(goldenNewOrleans)))
	up.setDown()
	for _, slug := range []string{goldenNoCoords, goldenPrivate, goldenPending, "no-such-place"} {
		b.WriteString(goldenExchange(h, "not found", path(slug)))
	}
	// Added with the review fixes; everything above is as it was.
	b.WriteString(goldenExchange(h, "weather service back: read again", path(goldenVenice)))
	b.WriteString(goldenExchange(h, "and that read is the cached one", path(goldenVenice)))
	up.setDown(hostForecast)
	b.WriteString(goldenExchange(h, "weather service down again: still the cached one", path(goldenVenice)))
	// Entries written before the key was versioned (they hold the visibility
	// that was read in the wrong unit) are never served, fresh or stale.
	fr.forget(weatherKeyPrefix)
	fr.forget("stale:" + weatherKeyPrefix)
	old := fmt.Sprintf("weather:%.2f:%.2f", testLat, testLon)
	fr.plant(old, `{"temp_f":1,"visibility_mi":9.99997514515231}`)
	fr.plant("stale:"+old, `{"temp_f":1,"visibility_mi":9.99997514515231}`)
	b.WriteString(goldenExchange(h, "weather service down, only entries under the old key: not served", path(goldenVenice)))
	up.setDown()
	return b.String()
}

// publicConditionsExchanges does the same for the conditions route.
func publicConditionsExchanges(h http.Handler, up *goldenUpstream, fr *fakeRedisServer) string {
	path := func(slug string) string { return "/sublocations/" + slug + "/conditions" }
	var b strings.Builder
	up.setDown()
	b.WriteString(goldenExchange(h, "tides from the nearest station", path(goldenVenice)))
	b.WriteString(goldenExchange(h, "second read is the cached one", path(goldenVenice)))
	b.WriteString(goldenExchange(h, "river from the nearest gauge", path(goldenNewOrleans)))
	fr.forget("conditions:" + goldenNewOrleans)
	b.WriteString(goldenExchange(h, "the gauge is remembered and re-read", path(goldenNewOrleans)))
	b.WriteString(goldenExchange(h, "pinned tide station, river off", path(goldenPinned)))
	fr.forget("conditions:" + goldenVenice)
	up.setDown(hostForecast)
	b.WriteString(goldenExchange(h, "forecast down", path(goldenVenice)))
	up.setDown()
	for _, slug := range []string{goldenNoCoords, goldenPrivate, goldenPending, "no-such-place"} {
		b.WriteString(goldenExchange(h, "not found", path(slug)))
	}
	// Added with the review fixes; everything above is as it was.
	b.WriteString(goldenExchange(h, "forecast down: that answer is the cached one", path(goldenVenice)))
	fr.forget("conditions:" + goldenVenice)
	up.setDown(hostTides)
	b.WriteString(goldenExchange(h, "tide service down", path(goldenVenice)))
	fr.forget("conditions:" + goldenNewOrleans)
	up.setDown(hostUSGS)
	b.WriteString(goldenExchange(h, "river gauge service down", path(goldenNewOrleans)))
	fr.forget("conditions:" + goldenPinned)
	up.setDown(hostForecast, hostTides, hostUSGS)
	b.WriteString(goldenExchange(h, "every source down", path(goldenPinned)))
	up.setDown()
	b.WriteString(goldenExchange(h, "every source back: the empty answer is still the cached one", path(goldenPinned)))
	return b.String()
}

// publicSiteDB is a scratch database holding the golden locations, in a
// schema of its own that is dropped afterwards. Skips without
// TEST_DATABASE_URL.
func publicSiteDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("golden_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close(ctx)
	})
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, dbschema.Schema); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	var state int32
	if err := pool.QueryRow(ctx, `INSERT INTO states (name) VALUES ('Golden State') RETURNING state_id`).Scan(&state); err != nil {
		t.Fatalf("state: %v", err)
	}
	add := func(want, name string, lat, lng *float64, status, visibility string, noaa, usgs *string) {
		t.Helper()
		var slug string
		err := pool.QueryRow(ctx, `INSERT INTO sublocations (name, state_id, lat, lng, status, visibility, noaa_station_id, usgs_site_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING slug`, name, state, lat, lng, status, visibility, noaa, usgs).Scan(&slug)
		if err != nil {
			t.Fatalf("location %s: %v", name, err)
		}
		if slug != want {
			t.Fatalf("location %q got slug %q, want %q", name, slug, want)
		}
	}
	p := func(v float64) *float64 { return &v }
	s := func(v string) *string { return &v }
	add(goldenVenice, "Venice Marina", p(testLat), p(testLon), "approved", "public", nil, nil)
	add(goldenNewOrleans, "New Orleans", p(29.9511), p(-90.0715), "approved", "public", nil, nil)
	add(goldenPinned, "Pinned Pier", p(testLat), p(testLon), "approved", "public", s("8761724"), s("none"))
	add(goldenNoCoords, "No Coordinates", nil, nil, "approved", "public", nil, nil)
	add(goldenPrivate, "Secret Yard", p(testLat), p(testLon), "approved", "private", nil, nil)
	add(goldenPending, "Pending Pier", p(testLat), p(testLon), "pending", "public", nil, nil)
	return pool
}

// The two routes that read the database themselves, against a real one.
func TestPublicWeatherGoldenDB(t *testing.T) {
	pool := publicSiteDB(t)
	up := useGoldenUpstream(t)
	c, fr := newReadableCache(t)
	r := chi.NewRouter()
	r.Get("/sublocations/{slug}/weather", GetWeather(pool, c))
	checkGolden(t, "public_weather.golden", publicWeatherExchanges(r, up, fr))
}

func TestPublicConditionsGoldenDB(t *testing.T) {
	pool := publicSiteDB(t)
	up := useGoldenUpstream(t)
	c, fr := newReadableCache(t)
	r := chi.NewRouter()
	r.Get("/sublocations/{slug}/conditions", GetConditions(pool, c))
	checkGolden(t, "public_conditions.golden", publicConditionsExchanges(r, up, fr))
}

// Alerts and lightning already take their lookup as a function, so these
// need no database.
func TestPublicAlertsGolden(t *testing.T) {
	site := func(_ context.Context, slug string) (float64, float64, bool, error) {
		switch slug {
		case goldenVenice, "quiet-cove", "unreachable":
			return testLat, testLon, true, nil
		case "broken":
			return 0, 0, false, errors.New("db down")
		}
		return 0, 0, false, nil
	}
	c, fr := newReadableCache(t)
	fixture := fixtureAlerts(t)
	down := false
	fetch := func(_ context.Context, lat, _ float64) ([]nwsAlert, error) {
		if down {
			return nil, errors.New("nws down")
		}
		if lat == 0 {
			return nil, nil
		}
		return append([]nwsAlert(nil), fixture...), nil
	}
	r := chi.NewRouter()
	r.Get("/sublocations/{slug}/alerts", getAlerts(site, c, fetch))
	path := func(slug string) string { return "/sublocations/" + slug + "/alerts" }

	var b strings.Builder
	b.WriteString(goldenExchange(r, "first read", path(goldenVenice)))
	b.WriteString(goldenExchange(r, "second read is the cached one", path(goldenVenice)))
	down = true
	b.WriteString(goldenExchange(r, "service down: an empty list", path("unreachable")))
	down = false
	b.WriteString(goldenExchange(r, "not found", path(goldenPrivate)))
	b.WriteString(goldenExchange(r, "lookup failed", path("broken")))
	// Added with the review fixes; everything above is as it was.
	b.WriteString(goldenExchange(r, "service back: the empty list is still the cached one", path("unreachable")))
	down = true
	b.WriteString(goldenExchange(r, "service down: the cached alerts are still served", path(goldenVenice)))
	fr.forget("alerts:" + goldenVenice)
	b.WriteString(goldenExchange(r, "service down, nothing cached: an empty list", path(goldenVenice)))
	down = false
	checkGolden(t, "public_alerts.golden", b.String())

	if got, want := strings.Join(fr.keys(), " "), "alerts:unreachable alerts:"+goldenVenice; got != want {
		t.Errorf("cache keys = %q, want %q", got, want)
	}
}

func TestPublicLightningGolden(t *testing.T) {
	now := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	path := func(slug string) string { return "/sublocations/" + slug + "/lightning" }
	var b strings.Builder

	b.WriteString(goldenExchange(lightningRouter(nil, now), "lightning switched off", path("venice-marina")))

	stale := lightning.NewStore()
	b.WriteString(goldenExchange(lightningRouter(stale, now), "never read", path("venice-marina")))
	stale.MarkFetched(now.Add(-6 * time.Minute))
	b.WriteString(goldenExchange(lightningRouter(stale, now), "feed out of date", path("venice-marina")))

	clear := lightning.NewStore()
	clear.MarkFetched(now.Add(-30 * time.Second))
	b.WriteString(goldenExchange(lightningRouter(clear, now), "clear", path("venice-marina")))

	near := lightning.NewStore()
	near.SetSites([]lightning.Site{{Slug: "venice-marina", Lat: testLat, Lon: testLon}})
	near.Add([]lightning.Flash{
		{Lat: testLat + 0.05, Lon: testLon, Time: now.Add(-4 * time.Minute)},
		{Lat: testLat + 0.3, Lon: testLon, Time: now.Add(-9 * time.Minute)},
		{Lat: testLat + 0.3, Lon: testLon, Time: now.Add(-50 * time.Minute)},
	}, now)
	near.MarkFetched(now.Add(-20 * time.Second))
	b.WriteString(goldenExchange(lightningRouter(near, now), "alert", path("venice-marina")))

	far := lightning.NewStore()
	far.SetSites([]lightning.Site{{Slug: "venice-marina", Lat: testLat, Lon: testLon}})
	far.Add([]lightning.Flash{{Lat: testLat + 0.3, Lon: testLon, Time: now.Add(-9 * time.Minute)}}, now)
	far.MarkFetched(now.Add(-20 * time.Second))
	b.WriteString(goldenExchange(lightningRouter(far, now), "caution", path("venice-marina")))

	b.WriteString(goldenExchange(lightningRouter(clear, now), "not found", path(goldenPrivate)))
	b.WriteString(goldenExchange(lightningRouter(clear, now), "lookup failed", path("broken")))
	// Added with the review fixes; everything above is as it was. A feed that
	// went quiet answers 503 whatever is in the buffer: never the strikes it
	// last knew of, and never "clear".
	quiet := lightning.NewStore()
	quiet.SetSites([]lightning.Site{{Slug: "venice-marina", Lat: testLat, Lon: testLon}})
	quiet.Add([]lightning.Flash{{Lat: testLat + 0.05, Lon: testLon, Time: now.Add(-8 * time.Minute)}}, now)
	quiet.MarkFetched(now.Add(-5*time.Minute - time.Second))
	b.WriteString(goldenExchange(lightningRouter(quiet, now), "feed just out of date, a strike in the buffer", path("venice-marina")))
	quiet.MarkFetched(now.Add(-5 * time.Minute))
	b.WriteString(goldenExchange(lightningRouter(quiet, now), "feed five minutes old: still served", path("venice-marina")))
	b.WriteString(goldenExchange(lightningRouter(stale, now), "feed out of date, not found", path(goldenPrivate)))
	b.WriteString(goldenExchange(lightningRouter(stale, now), "feed out of date, lookup failed", path("broken")))
	checkGolden(t, "public_lightning.golden", b.String())
}

// A private location's slug (and a pending one's) is a 404 on every public
// route, against the real query: the four unversioned routes and the feed
// behind /v1/catalogue/locations/{slug}/…, which the website's /_site proxy
// also goes through. A member reading it by id does not change that.
func TestPrivateSlugIs404OnEveryPublicRouteDB(t *testing.T) {
	pool := publicSiteDB(t)
	useGoldenUpstream(t)
	c, _ := newReadableCache(t)
	now := time.Now()
	store := lightning.NewStore()
	store.MarkFetched(now)

	var privateID int32
	if err := pool.QueryRow(context.Background(), `SELECT sublocation_id FROM sublocations WHERE slug = $1`, goldenPrivate).Scan(&privateID); err != nil {
		t.Fatal(err)
	}
	// The member's read works and fills the cache first.
	member := v1SiteFeed(c, store)
	for _, f := range []string{apiv1.FeedWeather, apiv1.FeedConditions, apiv1.FeedLightning, apiv1.FeedStrikes} {
		if status, body := member(context.Background(), f, apiv1.Site{LocationID: privateID, Lat: testLat, Lng: testLon}); status != http.StatusOK {
			t.Fatalf("member %s: %d %s", f, status, body)
		}
	}

	r := chi.NewRouter()
	r.Get("/sublocations/{slug}/weather", GetWeather(pool, c))
	r.Get("/sublocations/{slug}/conditions", GetConditions(pool, c))
	r.Get("/sublocations/{slug}/lightning", GetLightning(LightningSiteFromDB(pool), store))
	r.Get("/sublocations/{slug}/alerts", GetAlerts(AlertsSiteFromDB(pool), c))
	catalogue := v1LocationFeed(GetWeather(pool, c), GetConditions(pool, c),
		GetLightning(LightningSiteFromDB(pool), store), GetAlerts(AlertsSiteFromDB(pool), c))

	feeds := []string{apiv1.FeedWeather, apiv1.FeedConditions, apiv1.FeedLightning, apiv1.FeedAlerts}
	for _, slug := range []string{goldenPrivate, goldenPending, fmt.Sprintf("loc:%d", privateID)} {
		for _, f := range feeds {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sublocations/"+slug+"/"+f, nil))
			if rec.Code != http.StatusNotFound || rec.Body.String() != "{\"error\":\"no coordinates for this sublocation\"}\n" {
				t.Errorf("GET /sublocations/%s/%s = %d %s", slug, f, rec.Code, rec.Body.String())
			}
			if status, _ := catalogue(context.Background(), f, slug); status != http.StatusNotFound {
				t.Errorf("catalogue %s of %s = %d", f, slug, status)
			}
		}
	}
	// The public one beside it still answers.
	for _, f := range []string{apiv1.FeedWeather, apiv1.FeedConditions, apiv1.FeedLightning} {
		if status, _ := catalogue(context.Background(), f, goldenVenice); status != http.StatusOK {
			t.Errorf("catalogue %s of the public location = %d", f, status)
		}
	}
}
