package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
)

// publicSiteFake answers as GetSublocationBySlug does for the golden
// locations (publicSiteDB): the private one, the pending one and the one
// with no coordinates are not there.
func publicSiteFake(_ context.Context, slug string) (sitePoint, bool) {
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	switch slug {
	case goldenVenice:
		return sitePoint{Key: slug, Lat: testLat, Lng: testLon}, true
	case goldenNewOrleans:
		return sitePoint{Key: slug, Lat: 29.9511, Lng: -90.0715}, true
	case goldenPinned:
		return sitePoint{Key: slug, Lat: testLat, Lng: testLon, NoaaStationID: text("8761724"), UsgsSiteID: text("none")}, true
	}
	return sitePoint{}, false
}

// The same golden files as the database tests, with the lookup stood in for,
// so the public weather and conditions bodies are pinned on every run.
func TestPublicWeatherGolden(t *testing.T) {
	up := useGoldenUpstream(t)
	c, fr := newReadableCache(t)
	r := chi.NewRouter()
	r.Get("/sublocations/{slug}/weather", getWeather(publicSiteFake, c))
	checkGolden(t, "public_weather.golden", publicWeatherExchanges(r, up, fr))
}

func TestPublicConditionsGolden(t *testing.T) {
	up := useGoldenUpstream(t)
	c, fr := newReadableCache(t)
	r := chi.NewRouter()
	r.Get("/sublocations/{slug}/conditions", getConditions(publicSiteFake, c))
	checkGolden(t, "public_conditions.golden", publicConditionsExchanges(r, up, fr))
}

var slugless = regexp.MustCompile(`^((stale:)?weather:v2:-?\d+\.\d\d:-?\d+\.\d\d|(conditions|alerts|conditions:tide-station|conditions:river-site):loc:\d+)$`)

// A member's read of a private location by id: every reading is worked out,
// nothing it keeps in Redis is named by a slug, and nothing it kept can be
// read back through a public route.
func TestMemberSiteFeedKeepsNoSlug(t *testing.T) {
	up := useGoldenUpstream(t)
	c, fr := newReadableCache(t)
	now := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	store := lightning.NewStore()
	store.SetSites([]lightning.Site{{Slug: "x", Lat: 29.9511, Lon: -90.0715}})
	store.Add([]lightning.Flash{{Lat: 29.9511 + 0.05, Lon: -90.0715, Time: now.Add(-4 * time.Minute)}}, now)
	store.MarkFetched(now.Add(-20 * time.Second))
	fixture := fixtureAlerts(t)
	feed := siteFeed(c, store, func(context.Context, float64, float64) ([]nwsAlert, error) {
		return append([]nwsAlert(nil), fixture...), nil
	}, func() time.Time { return now })

	// Location 7 is private; it sits where the New Orleans golden location
	// is, so there is a river gauge to remember.
	site := apiv1.Site{LocationID: 7, Lat: 29.9511, Lng: -90.0715}
	bodies := map[string]string{}
	for _, f := range []string{apiv1.FeedWeather, apiv1.FeedConditions, apiv1.FeedAlerts, apiv1.FeedLightning, apiv1.FeedStrikes} {
		status, body := feed(context.Background(), f, site)
		if status != http.StatusOK {
			t.Fatalf("%s: %d %s", f, status, body)
		}
		bodies[f] = string(body)
	}
	if !strings.Contains(bodies[apiv1.FeedWeather], `"temp_f":68.4`) || !strings.Contains(bodies[apiv1.FeedConditions], `"river":{"site_name":"Mississippi River at New Orleans, LA"`) {
		t.Errorf("weather %s\nconditions %s", bodies[apiv1.FeedWeather], bodies[apiv1.FeedConditions])
	}
	if !strings.Contains(bodies[apiv1.FeedAlerts], `"alerts":[{`) || !strings.Contains(bodies[apiv1.FeedLightning], `"status":"alert"`) {
		t.Errorf("alerts %s\nlightning %s", bodies[apiv1.FeedAlerts], bodies[apiv1.FeedLightning])
	}

	keys := fr.keys()
	if len(keys) != 6 {
		t.Errorf("keys = %v", keys)
	}
	for _, k := range keys {
		if !slugless.MatchString(k) {
			t.Errorf("cache key %q is not one of the slug-free forms", k)
		}
	}

	// The second read is served from what was kept.
	before := up.callCount()
	if status, body := feed(context.Background(), apiv1.FeedWeather, site); status != 200 || goldenFetchedAt.ReplaceAllString(string(body), "") != goldenFetchedAt.ReplaceAllString(bodies[apiv1.FeedWeather], "") {
		t.Errorf("second weather read: %d %s", status, body)
	}
	if up.callCount() != before {
		t.Errorf("the second weather read went upstream")
	}

	// No public route answers for the private location, by its slug or by
	// the name its entries are kept under.
	r := chi.NewRouter()
	r.Get("/sublocations/{slug}/weather", getWeather(publicSiteFake, c))
	r.Get("/sublocations/{slug}/conditions", getConditions(publicSiteFake, c))
	r.Get("/sublocations/{slug}/alerts", getAlerts(func(ctx context.Context, slug string) (float64, float64, bool, error) {
		p, ok := publicSiteFake(ctx, slug)
		return p.Lat, p.Lng, ok, nil
	}, c, func(context.Context, float64, float64) ([]nwsAlert, error) { return nil, nil }))
	r.Get("/sublocations/{slug}/lightning", getLightning(func(ctx context.Context, slug string) (float64, float64, bool, error) {
		p, ok := publicSiteFake(ctx, slug)
		return p.Lat, p.Lng, ok, nil
	}, store, func() time.Time { return now }))
	for _, slug := range []string{goldenPrivate, "loc:7", "loc%3A7"} {
		for _, f := range []string{"weather", "conditions", "alerts", "lightning"} {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sublocations/"+slug+"/"+f, nil))
			if rec.Code != http.StatusNotFound || rec.Body.String() != "{\"error\":\"no coordinates for this sublocation\"}\n" {
				t.Errorf("GET /sublocations/%s/%s = %d %s, want the public 404", slug, f, rec.Code, rec.Body.String())
			}
		}
	}
}

// A member's reading and the public one are the same bytes for the same
// place: one core.
func TestMemberSiteFeedMatchesThePublicBody(t *testing.T) {
	useGoldenUpstream(t)
	c, _ := newReadableCache(t)
	feed := siteFeed(c, nil, nil, time.Now)
	r := chi.NewRouter()
	r.Get("/sublocations/{slug}/conditions", getConditions(publicSiteFake, c))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sublocations/"+goldenPinned+"/conditions", nil))
	_, body := feed(context.Background(), apiv1.FeedConditions, apiv1.Site{LocationID: 9, Lat: testLat, Lng: testLon, NoaaStationID: "8761724", UsgsSiteID: "none"})
	if rec.Code != 200 || rec.Body.String() != string(body) {
		t.Errorf("public %s\nmember %s", rec.Body.String(), body)
	}
}

func TestMemberLightningAndStrikes(t *testing.T) {
	now := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	site := apiv1.Site{LocationID: 7, Lat: testLat, Lng: testLon}
	clock := func() time.Time { return now }

	// Switched off, or out of date: 503 for both, never an empty "clear".
	stale := lightning.NewStore()
	stale.MarkFetched(now.Add(-6 * time.Minute))
	for name, store := range map[string]*lightning.Store{"off": nil, "stale": stale} {
		for _, f := range []string{apiv1.FeedLightning, apiv1.FeedStrikes} {
			if status, body := siteFeed(nil, store, nil, clock)(context.Background(), f, site); status != http.StatusServiceUnavailable {
				t.Errorf("%s %s: %d %s, want 503", name, f, status, body)
			}
		}
	}

	store := lightning.NewStore()
	store.SetSites([]lightning.Site{{Slug: "x", Lat: testLat, Lon: testLon}})
	store.Add([]lightning.Flash{
		{Lat: testLat + 0.1, Lon: testLon, Time: now.Add(-50 * time.Minute)}, // due north, about 7 mi, old but kept
		{Lat: testLat, Lon: testLon + 0.2, Time: now.Add(-3 * time.Minute)},  // due east, about 12 mi
		{Lat: testLat - 0.6, Lon: testLon, Time: now.Add(-2 * time.Minute)},  // about 41 mi: outside
		{Lat: testLat, Lon: testLon - 0.1, Time: now.Add(time.Minute)},       // after "now": not yet
	}, now)
	store.MarkFetched(now.Add(-10 * time.Second))
	status, body := siteFeed(nil, store, nil, clock)(context.Background(), apiv1.FeedStrikes, site)
	if status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	var got lightningStrikesResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Strikes) != 2 || got.Source != lightning.Source || got.UpdatedAt != "2026-12-10T19:59:50Z" {
		t.Fatalf("%s", body)
	}
	east, north := got.Strikes[0], got.Strikes[1]
	if east.At != "2026-12-10T19:57:00Z" || east.BearingDeg != 90 || east.DistanceMi < 11.5 || east.DistanceMi > 12.5 {
		t.Errorf("newest strike = %+v", east)
	}
	if north.At != "2026-12-10T19:10:00Z" || north.BearingDeg != 0 || north.DistanceMi < 6.5 || north.DistanceMi > 7.5 {
		t.Errorf("older strike = %+v", north)
	}

	// None near is a list with nothing in it, not null.
	if _, body := siteFeed(nil, store, nil, clock)(context.Background(), apiv1.FeedStrikes, apiv1.Site{LocationID: 8, Lat: 45, Lng: -100}); !strings.Contains(string(body), `"strikes":[]`) {
		t.Errorf("%s", body)
	}
}

func TestBearingDeg(t *testing.T) {
	for _, c := range []struct {
		lat, lon float64
		want     float64
	}{{1, 0, 0}, {0, 1, 90}, {-1, 0, 180}, {0, -1, 270}, {1, 1, 45}} {
		if got := bearingDeg(0, 0, c.lat, c.lon); got != c.want {
			t.Errorf("to (%v, %v) = %v, want %v", c.lat, c.lon, got, c.want)
		}
	}
}

// The weather cache key carries a version: an answer cached by a build that
// read visibility in the wrong unit is never served, fresh or stale, on the
// public route or to a member, and what is cached now is under the new key.
func TestWeatherCacheIgnoresEntriesUnderTheOldKey(t *testing.T) {
	up := useGoldenUpstream(t)
	c, fr := newReadableCache(t)
	old := fmt.Sprintf("weather:%.2f:%.2f", testLat, testLon)
	wrong := `{"temp_f":1,"visibility_mi":9.99997514515231}`
	fr.plant(old, wrong)
	fr.plant("stale:"+old, wrong)

	r := chi.NewRouter()
	r.Get("/sublocations/{slug}/weather", getWeather(publicSiteFake, c))
	public := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sublocations/"+goldenVenice+"/weather", nil))
		return rec
	}
	member := siteFeed(c, lightning.NewStore(), nil, time.Now)
	site := apiv1.Site{LocationID: 7, Lat: testLat, Lng: testLon}

	// The service is down and only old entries exist: nothing to serve.
	up.setDown(hostForecast)
	if rec := public(); rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "9.9999") {
		t.Errorf("public, service down: %d %s (X-Cache %q)", rec.Code, rec.Body.String(), rec.Header().Get("X-Cache"))
	}
	if status, body := member(context.Background(), apiv1.FeedWeather, site); status != http.StatusBadGateway {
		t.Errorf("member, service down: %d %s", status, body)
	}

	// The service is up: a fresh reading, not the old entry, kept under the
	// versioned keys; the member's read of the same point is that entry.
	up.setDown()
	rec := public()
	if rec.Code != http.StatusOK || rec.Header().Get("X-Cache") != "" || !strings.Contains(rec.Body.String(), `"visibility_mi":3.047992424242424`) {
		t.Errorf("public, service up: %d X-Cache %q %s", rec.Code, rec.Header().Get("X-Cache"), rec.Body.String())
	}
	key := fmt.Sprintf("weather:v2:%.2f:%.2f", testLat, testLon)
	if got, want := strings.Join(fr.keys(), " "), strings.Join([]string{"stale:" + old, "stale:" + key, old, key}, " "); got != want {
		t.Errorf("cache keys = %q, want %q", got, want)
	}
	calls := up.callCount()
	if status, body := member(context.Background(), apiv1.FeedWeather, site); status != http.StatusOK || !strings.Contains(string(body), `"visibility_mi":3.047992424242424`) || up.callCount() != calls {
		t.Errorf("member, cached: %d %s (%d upstream calls)", status, body, up.callCount()-calls)
	}
	// Anything that empties "weather:*" still takes the new entries with it.
	if !strings.HasPrefix(weatherKeyPrefix, "weather:") {
		t.Errorf("weatherKeyPrefix = %q: a weather:* flush would miss it", weatherKeyPrefix)
	}
}
