package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// ── The stored conditions, in memory ─────────────────────────────────

type fakeSiteAlert struct {
	loc      int32
	lastSeen time.Time
	ends     *time.Time
}

// ListLatestSiteObservations applies the SQL's rules: the given locations,
// the window, and the newest row of each source.
func (f *fakeStore) ListLatestSiteObservations(_ context.Context, arg db.ListLatestSiteObservationsParams) ([]db.ListLatestSiteObservationsRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	latest := map[string]db.ListLatestSiteObservationsRow{}
	for _, r := range f.obs {
		if !slices.Contains(arg.LocationIds, r.SublocationID) || r.ObservedAt.Before(arg.Since) || r.ObservedAt.After(arg.Until) {
			continue
		}
		key := fmt.Sprintf("%09d|%s", r.SublocationID, r.Source)
		if was, ok := latest[key]; !ok || r.ObservedAt.After(was.ObservedAt) {
			latest[key] = r
		}
	}
	keys := make([]string, 0, len(latest))
	for k := range latest {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]db.ListLatestSiteObservationsRow, 0, len(keys))
	for _, k := range keys {
		out = append(out, latest[k])
	}
	return out, nil
}

func (f *fakeStore) CountSiteAlertsInForce(_ context.Context, arg db.CountSiteAlertsInForceParams) ([]db.CountSiteAlertsInForceRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Only a location whose alerts were fetched lately has a row, a zero included.
	n := map[int32]int32{}
	for loc, at := range f.alertsChecked {
		if slices.Contains(arg.LocationIds, loc) && !at.Before(arg.CheckedSince) && !at.After(arg.At) {
			n[loc] = 0
		}
	}
	for _, a := range f.siteAlerts {
		if _, checked := n[a.loc]; checked && !a.lastSeen.Before(arg.SeenSince) && (a.ends == nil || a.ends.After(arg.At)) {
			n[a.loc]++
		}
	}
	out := []db.CountSiteAlertsInForceRow{}
	for loc, c := range n {
		out = append(out, db.CountSiteAlertsInForceRow{SublocationID: loc, Alerts: c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SublocationID < out[j].SublocationID })
	return out, nil
}

// CanViewACameraAt applies the SQL's rule: a camera at the location, of the
// token's account or of an account the user belongs to as an admin, a viewer
// of all cameras, or a restricted viewer it was picked for.
func (f *fakeStore) CanViewACameraAt(_ context.Context, arg db.CanViewACameraAtParams) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.cameras {
		if c.SublocationID == nil || *c.SublocationID != arg.LocationID || c.AccountID == nil {
			continue
		}
		if arg.TokenAccount != nil && *arg.TokenAccount == *c.AccountID {
			return true, nil
		}
		if arg.UserID == "" {
			continue
		}
		role, member := f.members[*c.AccountID][arg.UserID]
		picks, restricted := f.picks[arg.UserID]
		if member && (role == "admin" || !restricted || slices.Contains(picks, c.VideoID)) {
			return true, nil
		}
	}
	return false, nil
}

// ViewableCameraAccountAt applies the SQL's rule: the lowest account whose
// camera at the location the signed-in caller may view; 0 for none.
func (f *fakeStore) ViewableCameraAccountAt(_ context.Context, arg db.ViewableCameraAccountAtParams) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	best := int32(0)
	for _, c := range f.cameras {
		if c.SublocationID == nil || *c.SublocationID != arg.LocationID || c.AccountID == nil {
			continue
		}
		role, member := f.members[*c.AccountID][arg.UserID]
		picks, restricted := f.picks[arg.UserID]
		if member && (role == "admin" || !restricted || slices.Contains(picks, c.VideoID)) && (best == 0 || *c.AccountID < best) {
			best = *c.AccountID
		}
	}
	return best, nil
}

// ── Harness ──────────────────────────────────────────────────────────

// siteHarness mounts v1 over the usual seed (seedLocs) with a stand-in for
// the readings: it records which location each was asked for and answers a
// fixed body, or the status a test sets.
type siteHarness struct {
	h     http.Handler
	api   huma.API
	store *fakeStore

	mu     sync.Mutex
	asked  []string       // "feed id lat lng"
	status map[string]int // feed -> status to answer instead of 200
}

var siteBodies = map[string]string{
	FeedWeather:    `{"temp_f":68.4,"feels_f":69.9,"humidity":71,"weather_code":2,"condition":"Partly cloudy","wind_mph":11.3,"wind_dir_deg":158,"wind_dir":"SSE","gust_mph":19.7,"high_f":71.2,"rain_pct":45,"sunrise":"6:44 AM","sunset":"5:01 PM","timezone":"America/Chicago","timezone_abbr":"CST","marine":null,"fetched_at":"2027-03-01T12:00:00Z"}`,
	FeedConditions: `{"forecast":[{"date":"2027-03-01","high_f":71.2,"low_f":55,"precip_chance":45,"wind_max_mph":14.2,"sunrise":"6:44 AM","sunset":"5:01 PM"}],"hourly":[],"tides":null,"river":null}`,
	FeedLightning:  `{"status":"caution","nearest_mi":20.7,"last_strike_at":"2027-03-01T11:51:00Z","strikes_10mi_30min":0,"strikes_30mi_30min":1,"all_clear_at":null,"source":"GOES-19 GLM","updated_at":"2027-03-01T11:59:40Z"}`,
	FeedStrikes:    `{"strikes":[{"at":"2027-03-01T11:51:00Z","distance_mi":20.7,"bearing_deg":90}],"source":"GOES-19 GLM","updated_at":"2027-03-01T11:59:40Z"}`,
	FeedAlerts:     `{"alerts":[{"id":"urn:1","event":"Heat Advisory","severity":"Moderate","urgency":"Expected","headline":"Heat","description":"Hot","instruction":null,"onset":"2027-03-01T10:00:00Z","ends":"2027-03-01T20:00:00Z","sender":"NWS"}]}`,
}

// The five readings of one location, as paths under /v1/locations/{id}.
var siteOps = map[string]string{
	FeedWeather: "/weather", FeedConditions: "/conditions", FeedLightning: "/lightning",
	FeedStrikes: "/lightning/strikes", FeedAlerts: "/alerts",
}

func newSiteHarness(t *testing.T) *siteHarness {
	t.Helper()
	s := &siteHarness{store: newFakeStore(), status: map[string]int{}}
	seedLocs(s.store)
	s.store.apiAccess[2] = true
	// Location 70 (public, account 1) gets coordinates and a camera, so a
	// restricted viewer can be given one location and not the other.
	seventy := int32(70)
	for i := range s.store.locs {
		if s.store.locs[i].SublocationID == 70 {
			s.store.locs[i].Lat, s.store.locs[i].Lng = pgtype.Float8{Float64: 29.9, Valid: true}, pgtype.Float8{Float64: -90, Valid: true}
		}
	}
	s.store.cameras = append(s.store.cameras, cam(14, 1, "active", func(r *db.ListCamerasV1Row) { r.SublocationID = &seventy }))
	s.store.fs = &fakeStreams{}
	s.h = routerFor(t, Deps{
		Store: s.store, Streams: s.store.fs,
		Now: func() time.Time { return testNow },
		SiteFeed: func(_ context.Context, feed string, site Site) (int, []byte) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.asked = append(s.asked, fmt.Sprintf("%s %d %.1f %.1f", feed, site.LocationID, site.Lat, site.Lng))
			if st := s.status[feed]; st != 0 {
				return st, []byte(`{"error":"x"}`)
			}
			return http.StatusOK, []byte(siteBodies[feed])
		},
	}, &s.api)
	return s
}

func (s *siteHarness) get(t *testing.T, who map[string]string, path string) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, s.h, http.MethodGet, "/v1"+path, who, nil)
}

func (s *siteHarness) askedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.asked)
}

// tokenFor makes a token of an account with the given scopes.
func (s *siteHarness) tokenFor(t *testing.T, account int32, admin string, scopes ...string) map[string]string {
	t.Helper()
	rec := call(t, s.h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/tokens", account), as(admin), map[string]any{"name": "t", "scopes": scopes})
	if rec.Code != http.StatusCreated {
		t.Fatalf("token: %d %s", rec.Code, rec.Body.String())
	}
	return bearer(decode[createdToken](t, rec.Body.Bytes()).Token)
}

var requestIDIn = regexp.MustCompile(`"request_id":"[^"]*"`)

// sameRefusal is a response with the one thing that differs between any two
// requests (the request id) taken out: status, content type and body.
func sameRefusal(rec *httptest.ResponseRecorder) string {
	return fmt.Sprintf("%d %s %s", rec.Code, rec.Header().Get("Content-Type"), requestIDIn.ReplaceAllString(rec.Body.String(), `"request_id":""`))
}

// ── Who is answered ──────────────────────────────────────────────────

// An account admin, a viewer of all cameras, a token with read:weather and
// NationCam staff each read every reading of a private location, and what
// they are given is the reading worked out for that location's coordinates.
func TestSiteConditionsForThoseWhoMaySee(t *testing.T) {
	s := newSiteHarness(t)
	tok := s.tokenFor(t, 1, "alice", "read:weather")
	for who, hdr := range map[string]map[string]string{"admin": as("alice"), "viewer": as("victor"), "token": tok, "staff": staff()} {
		for feed, op := range siteOps {
			before := s.askedCount()
			rec := s.get(t, hdr, "/locations/7"+op)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s: %d %s", who, feed, rec.Code, rec.Body.String())
			}
			wantCache := sitePrivateCache
			if feed == FeedLightning || feed == FeedStrikes {
				wantCache = "no-store"
			}
			if got := rec.Header().Get("Cache-Control"); got != wantCache {
				t.Errorf("%s %s: Cache-Control = %q, want %q", who, feed, got, wantCache)
			}
			s.mu.Lock()
			asked := s.asked[before:]
			s.mu.Unlock()
			if len(asked) != 1 || asked[0] != feed+" 7 30.2 -90.1" {
				t.Errorf("%s %s asked for %v", who, feed, asked)
			}
		}
	}

	// The shapes.
	w := decode[Weather](t, s.get(t, as("alice"), "/locations/7/weather").Body.Bytes())
	if w.TempF != 68.4 || w.Condition != "Partly cloudy" || w.Timezone != "America/Chicago" {
		t.Errorf("weather = %+v", w)
	}
	c := decode[Conditions](t, s.get(t, as("alice"), "/locations/7/conditions").Body.Bytes())
	if len(c.Forecast) != 1 || c.Forecast[0].HighF != 71.2 {
		t.Errorf("conditions = %+v", c)
	}
	l := decode[Lightning](t, s.get(t, as("alice"), "/locations/7/lightning").Body.Bytes())
	if l.Status != "caution" || l.NearestMi == nil || *l.NearestMi != 20.7 || l.AllClearAt != nil {
		t.Errorf("lightning = %+v", l)
	}
	st := decode[struct {
		Data      []Strike `json:"data"`
		Source    string   `json:"source"`
		UpdatedAt string   `json:"updated_at"`
	}](t, s.get(t, as("alice"), "/locations/7/lightning/strikes").Body.Bytes())
	if len(st.Data) != 1 || st.Data[0].BearingDeg != 90 || st.Data[0].DistanceMi != 20.7 || st.Source == "" || st.UpdatedAt == "" {
		t.Errorf("strikes = %+v", st)
	}
	a := decode[struct{ Data []Alert }](t, s.get(t, as("alice"), "/locations/7/alerts").Body.Bytes())
	if len(a.Data) != 1 || a.Data[0].Event != "Heat Advisory" {
		t.Errorf("alerts = %+v", a)
	}
}

// Everyone who may not see a location is answered exactly as for an id that
// does not exist, on every reading, and nothing is worked out for them: a
// member of another account, another account's token, a restricted viewer
// with no camera there, and a member asking about a location NationCam runs
// itself. Nothing in the answer says a location is there.
func TestSiteConditionsHideWhatTheCallerMayNotSee(t *testing.T) {
	s := newSiteHarness(t)
	s.store.picks["victor"] = []int32{14} // victor: location 70 only
	other := s.tokenFor(t, 2, "bob", "read:weather", "read:locations")
	outsiders := map[string]struct {
		hdr map[string]string
		loc int
	}{
		"member of another account":   {as("bob"), 7},
		"another account's token":     {other, 7},
		"restricted viewer, not here": {as("victor"), 7},
		"signed in, no account":       {as("nobody"), 7},
		"member, a staff location":    {as("alice"), 90},
		"own token, a staff location": {s.tokenFor(t, 1, "alice", "read:weather"), 90},
	}
	for who, o := range outsiders {
		for feed, op := range siteOps {
			got := s.get(t, o.hdr, fmt.Sprintf("/locations/%d%s", o.loc, op))
			unknown := s.get(t, o.hdr, "/locations/424242"+op)
			if got.Code != http.StatusNotFound {
				t.Errorf("%s %s: %d %s, want 404", who, feed, got.Code, got.Body.String())
			}
			if sameRefusal(got) != sameRefusal(unknown) {
				t.Errorf("%s %s: a location that exists and one that does not are told apart:\n exists  %s\n unknown %s", who, feed, sameRefusal(got), sameRefusal(unknown))
			}
			if strings.Contains(got.Body.String(), "coordinates") || strings.Contains(got.Body.String(), "Pier") {
				t.Errorf("%s %s: the refusal says something about the location: %s", who, feed, got.Body.String())
			}
			if cc := got.Header().Get("Cache-Control"); cc != unknown.Header().Get("Cache-Control") {
				t.Errorf("%s %s: Cache-Control differs: %q", who, feed, cc)
			}
		}
	}
	if n := s.askedCount(); n != 0 {
		t.Errorf("%d readings were worked out for callers who may not see the location: %v", n, s.asked)
	}

	// The list of an account: not a member, and no such account, are one answer.
	for who, hdr := range map[string]map[string]string{"member of another account": as("bob"), "another account's token": other, "signed in, no account": as("nobody")} {
		got, unknown := s.get(t, hdr, "/accounts/1/site-conditions"), s.get(t, hdr, "/accounts/424242/site-conditions")
		if got.Code != http.StatusNotFound || sameRefusal(got) != sameRefusal(unknown) {
			t.Errorf("%s: account list: %s vs %s", who, sameRefusal(got), sameRefusal(unknown))
		}
	}

	// The restricted viewer still reads the location that holds his camera.
	if rec := s.get(t, as("victor"), "/locations/70/weather"); rec.Code != http.StatusOK {
		t.Errorf("restricted viewer, his own location: %d %s", rec.Code, rec.Body.String())
	}
}

// A token must hold read:weather: read:locations alone is not enough.
func TestSiteConditionsNeedTheScope(t *testing.T) {
	s := newSiteHarness(t)
	tok := s.tokenFor(t, 1, "alice", "read:locations", "read:cameras", "read:archive")
	paths := []string{"/accounts/1/site-conditions"}
	for _, op := range siteOps {
		paths = append(paths, "/locations/7"+op)
	}
	for _, p := range paths {
		rec := s.get(t, tok, p)
		if rec.Code != http.StatusForbidden || decodeError(t, rec).Code != "forbidden" {
			t.Errorf("%s without read:weather: %d %s", p, rec.Code, rec.Body.String())
		}
	}
	if s.askedCount() != 0 {
		t.Errorf("a reading was worked out for a token without the scope")
	}
	if !slices.Contains(TokenScopes, scopeReadWeather) {
		t.Errorf("read:weather cannot be given to a token")
	}
	// No credential at all.
	if rec := s.get(t, nil, "/locations/7/weather"); rec.Code != http.StatusUnauthorized {
		t.Errorf("no credential: %d", rec.Code)
	}
}

// A private location of an account whose service is off: its members and
// its token are refused with the reason the media operations give; staff are
// served; a public location of the same account is not affected.
func TestSiteConditionsFrozenAccount(t *testing.T) {
	for name, freeze := range offStates() {
		s := newSiteHarness(t)
		tok := s.tokenFor(t, 1, "alice", "read:weather")
		s.store.setBilling(1, freeze)
		members := map[string]map[string]string{"admin": as("alice"), "viewer": as("victor"), "token": tok}
		for feed, op := range siteOps {
			for who, hdr := range members {
				before := s.askedCount()
				rec := s.get(t, hdr, "/locations/7"+op)
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), billing.FrozenViewing) {
					t.Errorf("%s: %s %s: %d %s, want 403 with the reason", name, who, feed, rec.Code, rec.Body.String())
				}
				if s.askedCount() != before {
					t.Errorf("%s: %s %s: a reading was worked out for a frozen location", name, who, feed)
				}
				if rec := s.get(t, hdr, "/locations/70"+op); rec.Code != http.StatusOK {
					t.Errorf("%s: %s %s at the public location: %d %s", name, who, feed, rec.Code, rec.Body.String())
				}
			}
			if rec := s.get(t, staff(), "/locations/7"+op); rec.Code != http.StatusOK {
				t.Errorf("%s: staff %s: %d %s", name, feed, rec.Code, rec.Body.String())
			}
		}
		// Someone who may not see the location learns nothing from the freeze.
		if got, unknown := s.get(t, as("bob"), "/locations/7/weather"), s.get(t, as("bob"), "/locations/424242/weather"); sameRefusal(got) != sameRefusal(unknown) {
			t.Errorf("%s: an outsider is told the frozen location apart: %s", name, sameRefusal(got))
		}
	}
	for name, on := range onStates() {
		s := newSiteHarness(t)
		s.store.setBilling(1, on)
		if rec := s.get(t, as("victor"), "/locations/7/weather"); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
}

// A location with no coordinates: 404, and the message says why, but only to
// a caller who may see the location.
func TestSiteConditionsWithoutCoordinates(t *testing.T) {
	s := newSiteHarness(t)
	for i := range s.store.locs {
		if s.store.locs[i].SublocationID == 70 {
			s.store.locs[i].Lat = pgtype.Float8{}
		}
	}
	for feed, op := range siteOps {
		for who, hdr := range map[string]map[string]string{"admin": as("alice"), "staff": staff()} {
			rec := s.get(t, hdr, "/locations/70"+op)
			if rec.Code != http.StatusNotFound || !strings.Contains(decodeError(t, rec).Message, "no coordinates") {
				t.Errorf("%s %s: %d %s", who, feed, rec.Code, rec.Body.String())
			}
		}
		got, unknown := s.get(t, as("bob"), "/locations/70"+op), s.get(t, as("bob"), "/locations/424242"+op)
		if sameRefusal(got) != sameRefusal(unknown) || strings.Contains(got.Body.String(), "coordinates") {
			t.Errorf("%s: an outsider learns the location has no coordinates: %s", feed, got.Body.String())
		}
	}
	if s.askedCount() != 0 {
		t.Errorf("a reading was asked for with no coordinates")
	}
}

// What the sources' own failures become.
func TestSiteConditionsUpstreamStates(t *testing.T) {
	s := newSiteHarness(t)
	s.status[FeedLightning], s.status[FeedStrikes] = http.StatusServiceUnavailable, http.StatusServiceUnavailable
	for _, op := range []string{"/lightning", "/lightning/strikes"} {
		rec := s.get(t, as("alice"), "/locations/7"+op)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(decodeError(t, rec).Message, "not as clear") {
			t.Errorf("stale %s: %d %s", op, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"status":"clear"`) || strings.Contains(rec.Body.String(), `"data"`) {
			t.Errorf("stale %s answered a reading: %s", op, rec.Body.String())
		}
	}
	s.status[FeedWeather] = http.StatusBadGateway
	if rec := s.get(t, as("alice"), "/locations/7/weather"); rec.Code != http.StatusBadGateway {
		t.Errorf("weather source down: %d %s", rec.Code, rec.Body.String())
	}
	s.status[FeedConditions] = http.StatusTeapot
	rec := s.get(t, as("alice"), "/locations/7/conditions")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "418") {
		t.Errorf("unexpected status: %d %s", rec.Code, rec.Body.String())
	}

	// A server with no readings wired: 503, after the same checks.
	bare := newFakeStore()
	seedLocs(bare)
	h := routerFor(t, Deps{Store: bare})
	if rec := call(t, h, http.MethodGet, "/v1/locations/7/weather", as("alice"), nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("no SiteFeed: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodGet, "/v1/locations/7/weather", as("bob"), nil); rec.Code != http.StatusNotFound {
		t.Errorf("no SiteFeed, outsider: %d", rec.Code)
	}
}

// ── The list ─────────────────────────────────────────────────────────

type siteList struct {
	Data []SiteConditions `json:"data"`
}

func f32(v float32) pgtype.Float4 { return pgtype.Float4{Float32: v, Valid: true} }

func (s *siteHarness) list(t *testing.T, who map[string]string) map[int32]SiteConditions {
	t.Helper()
	rec := s.get(t, who, "/accounts/1/site-conditions")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != sitePrivateCache {
		t.Errorf("list Cache-Control = %q", cc)
	}
	out := map[int32]SiteConditions{}
	for _, l := range decode[siteList](t, rec.Body.Bytes()).Data {
		out[l.LocationID] = l
	}
	return out
}

func TestListAccountSiteConditions(t *testing.T) {
	s := newSiteHarness(t)
	ago := func(d time.Duration) time.Time { return testNow.Add(-d) }
	obs := func(loc int32, source, kind string, at time.Time, temp float32) db.ListLatestSiteObservationsRow {
		return db.ListLatestSiteObservationsRow{SublocationID: loc, Source: source, Kind: kind, ObservedAt: at, TempF: f32(temp), WindMph: f32(8.5)}
	}
	glm := func(loc int32, at time.Time, status string, strikes int32) db.ListLatestSiteObservationsRow {
		return db.ListLatestSiteObservationsRow{SublocationID: loc, Source: "goes-glm", Kind: "observed", ObservedAt: at,
			LightningStatus: pgText(status), LightningNearestMi: f32(7.25), Strikes10mi: &strikes, Strikes30mi: &strikes}
	}
	station := obs(7, "nws:KMSY", "observed", ago(40*time.Minute), 66)
	station.DistanceMi = f32(6.2)
	ended := ago(time.Minute)
	later := testNow.Add(time.Hour)
	s.store.obs = []db.ListLatestSiteObservationsRow{
		obs(7, "open-meteo", "model", ago(30*time.Minute), 60), // older model row
		obs(7, "open-meteo", "model", ago(10*time.Minute), 68.4),
		station, // newer than nothing: the model still ranks first
		glm(7, ago(5*time.Minute), "alert", 3),
		obs(70, "nws:KNEW", "observed", ago(50*time.Minute), 71),
		glm(70, ago(40*time.Minute), "clear", 0),            // too old to mean anything
		obs(71, "open-meteo", "model", ago(3*time.Hour), 1), // outside the window
		obs(9, "open-meteo", "model", ago(5*time.Minute), 99),
	}
	s.store.siteAlerts = []fakeSiteAlert{
		{loc: 7, lastSeen: ago(5 * time.Minute), ends: &later},
		{loc: 7, lastSeen: ago(5 * time.Minute)},
		{loc: 7, lastSeen: ago(5 * time.Minute), ends: &ended}, // over
		{loc: 7, lastSeen: ago(2 * time.Hour)},                 // no longer seen
		{loc: 71, lastSeen: ago(5 * time.Minute)},              // a location that is not recorded
		{loc: 9, lastSeen: ago(5 * time.Minute)},
	}
	// The recorder fetched the alerts of 7 and 70 on its last pass; never 71's.
	s.store.alertsChecked = map[int32]time.Time{7: ago(5 * time.Minute), 70: ago(5 * time.Minute), 9: ago(5 * time.Minute)}

	got := s.list(t, as("alice"))
	if len(got) != 3 {
		t.Fatalf("alice sees %d locations: %+v", len(got), got)
	}
	pier := got[7]
	if pier.Name != "Pier" || pier.Service != "on" || !pier.HasCoordinates {
		t.Errorf("pier = %+v", pier)
	}
	if r := pier.Reading; r == nil || r.Source != "open-meteo" || r.Kind != "model" || r.TempF == nil || *r.TempF != 68.4 || !r.ObservedAt.Equal(ago(10*time.Minute)) || r.DistanceMi != nil {
		t.Errorf("pier reading = %+v", pier.Reading)
	}
	if l := pier.Lightning; l == nil || l.Status != "alert" || l.Strikes10mi != 3 || l.NearestMi == nil || *l.NearestMi != 7.25 {
		t.Errorf("pier lightning = %+v", pier.Lightning)
	}
	if pier.AlertsInForce == nil || *pier.AlertsInForce != 2 {
		t.Errorf("pier alerts = %v", pier.AlertsInForce)
	}
	marina := got[70]
	if r := marina.Reading; r == nil || r.Source != "nws:KNEW" || r.Kind != "observed" {
		t.Errorf("marina reading = %+v", marina.Reading)
	}
	if marina.Lightning != nil {
		t.Errorf("a 40-minute-old lightning status was shown: %+v", marina.Lightning)
	}
	if marina.AlertsInForce == nil || *marina.AlertsInForce != 0 {
		t.Errorf("marina alerts = %v, want a known zero", marina.AlertsInForce)
	}
	dock := got[71] // no coordinates, nothing recorded
	if dock.HasCoordinates || dock.Reading != nil || dock.Lightning != nil || dock.AlertsInForce != nil {
		t.Errorf("dock = %+v", dock)
	}
	// Database only: no reading was worked out.
	if s.askedCount() != 0 {
		t.Errorf("the list asked a weather source: %v", s.asked)
	}

	// A station on the site outranks the model.
	s.store.obs = append(s.store.obs, obs(7, "station:12", "observed", ago(20*time.Minute), 67))
	if r := s.list(t, as("alice"))[7].Reading; r == nil || r.Source != "station:12" {
		t.Errorf("with a site station: %+v", r)
	}

	// A token and a viewer of everything see the same; a restricted viewer
	// only the location that holds a camera picked for them.
	tok := s.tokenFor(t, 1, "alice", "read:weather")
	if n := len(s.list(t, tok)); n != 3 {
		t.Errorf("token sees %d", n)
	}
	if n := len(s.list(t, as("victor"))); n != 3 {
		t.Errorf("viewer of all sees %d", n)
	}
	s.store.picks["victor"] = []int32{14}
	only := s.list(t, as("victor"))
	if len(only) != 1 || only[70].Reading == nil {
		t.Errorf("restricted viewer sees %+v", only)
	}

	// Frozen: the private location says so and shows nothing; the public one
	// is as before; staff see everything, and are told it is frozen.
	s.store.setBilling(1, offStates()["frozen"])
	frozen := s.list(t, as("alice"))
	if p := frozen[7]; p.Service != "frozen" || p.Reading != nil || p.Lightning != nil || p.AlertsInForce != nil {
		t.Errorf("frozen pier = %+v", p)
	}
	if frozen[70].Service != "on" || frozen[70].Reading == nil {
		t.Errorf("public location of a frozen account = %+v", frozen[70])
	}
	// Staff may still read it, but the service field tells them the truth.
	if p := s.list(t, staff())[7]; p.Service != "frozen" || p.Reading == nil {
		t.Errorf("staff, frozen pier = %+v", p)
	}
}

// The six operations are in the spec under their own tag, each behind the
// scope, and none is offered to the website's credential.
func TestSiteConditionsInTheSpec(t *testing.T) {
	s := newSiteHarness(t)
	want := []string{"get-location-weather", "get-location-conditions", "get-location-lightning",
		"list-location-lightning-strikes", "list-location-alerts", "list-account-site-conditions"}
	found := map[string]bool{}
	for path, item := range s.api.OpenAPI().Paths {
		op := item.Get
		if op == nil || !slices.Contains(want, op.OperationID) {
			continue
		}
		found[op.OperationID] = true
		if len(op.Tags) != 1 || op.Tags[0] != tagSite {
			t.Errorf("%s tags = %v", op.OperationID, op.Tags)
		}
		if len(op.Security) != 1 || !slices.Equal(op.Security[0][securityScheme], []string{scopeReadWeather}) {
			t.Errorf("%s security = %v", op.OperationID, op.Security)
		}
		if strings.Contains(path, "slug") || strings.Contains(path, "catalogue") {
			t.Errorf("%s is at %s", op.OperationID, path)
		}
	}
	if len(found) != len(want) {
		t.Errorf("in the spec: %v", found)
	}
	// The website's own credential reaches the Catalogue only.
	site := newFakeStore()
	seedLocs(site)
	h := routerFor(t, Deps{Store: site, SiteKey: "k", SiteFeed: func(context.Context, string, Site) (int, []byte) {
		t.Error("a reading was worked out for the website's credential")
		return 200, nil
	}})
	for _, p := range []string{"/v1/locations/7/weather", "/v1/accounts/1/site-conditions"} {
		if rec := call(t, h, http.MethodGet, p, bearer("nc_site_k"), nil); rec.Code == http.StatusOK {
			t.Errorf("the website's credential read %s: %s", p, rec.Body.String())
		}
	}
}
