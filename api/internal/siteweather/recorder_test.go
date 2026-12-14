package siteweather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
)

// ── A store that behaves like the tables ─────────────────────────────

type fakeStore struct {
	mu         sync.Mutex
	rows       map[string]Reading // by primary key
	alerts     map[string][2]time.Time
	checked    map[int32]time.Time // alerts_checked_at
	failAlert  bool                // UpsertAlert fails
	placements []fakePlacement
	stations   map[int32]string
	stationMi  map[int32]float64
	timezones  map[int32]string
	// What a test makes the database do: fail the next placement
	// transaction, or hang on a station write until its context ends.
	failMove    bool
	hangStation bool
	moves       int
	// Closing days (days_test.go): site_days by "location|day|source", the
	// alert spans Stored answers, and how often a day was offered.
	days      map[string]DayRow
	spans     []AlertSpan
	dayWrites int
	failDay   bool
	// recorded_at of each row and computed_at of each closed day, on a
	// logical clock (clock), so "stored after the day was closed" is exact.
	recorded       map[string]time.Time
	computed       map[string]time.Time
	clock          int64
	changedQueries int
	// The gap fill's advisory lock: held by this process, or by another
	// server (fillLockHeld).
	fillLocked   bool
	fillLockHeld bool
}

// tick is the fake database's now(): strictly later at every call.
func (s *fakeStore) tick() time.Time {
	s.clock++
	return time.Unix(0, s.clock)
}

type fakePlacement struct {
	Placement
	To *time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{rows: map[string]Reading{}, alerts: map[string][2]time.Time{}, checked: map[int32]time.Time{},
		stations: map[int32]string{}, stationMi: map[int32]float64{}, timezones: map[int32]string{}}
}

func (s *fakeStore) InsertObservation(_ context.Context, r Reading) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Status != StatusOK && r.Error == "" {
		return false, errors.New("check violation: a failed row needs a reason")
	}
	key := fmt.Sprintf("%d|%s|%s", r.LocationID, r.Source, r.ObservedAt.UTC().Format(time.RFC3339))
	have, dup := s.rows[key]
	if s.recorded == nil {
		s.recorded = map[string]time.Time{}
	}
	switch {
	case !dup:
		s.rows[key] = r
		s.recorded[key] = s.tick()
		return true, nil
	case r.Status != StatusOK:
		return false, nil // a gap row replaces nothing
	case have.Status != StatusOK:
		s.rows[key] = r // a reading replaces a gap row
		s.recorded[key] = s.tick()
		return true, nil
	}
	// Two readings: only what the stored one lacks is filled.
	changed := false
	fill := func(have **float64, offered *float64) {
		if *have == nil && offered != nil {
			*have, changed = offered, true
		}
	}
	fill(&have.Lat, r.Lat)
	fill(&have.Lng, r.Lng)
	fill(&have.DistanceMi, r.DistanceMi)
	fill(&have.TempF, r.TempF)
	fill(&have.FeelsF, r.FeelsF)
	fill(&have.HumidityPct, r.HumidityPct)
	fill(&have.WindMph, r.WindMph)
	fill(&have.GustMph, r.GustMph)
	fill(&have.WindDirDeg, r.WindDirDeg)
	fill(&have.PrecipIn, r.PrecipIn)
	fill(&have.VisibilityMi, r.VisibilityMi)
	fill(&have.CloudCoverPct, r.CloudCoverPct)
	fill(&have.LightningNearestMi, r.LightningNearestMi)
	if have.PrecipIntervalS == nil && r.PrecipIntervalS != nil {
		have.PrecipIntervalS, changed = r.PrecipIntervalS, true
	}
	if have.WeatherCode == nil && r.WeatherCode != nil {
		have.WeatherCode, changed = r.WeatherCode, true
	}
	if changed {
		s.rows[key] = have
	}
	return changed, nil
}

func (s *fakeStore) UpsertAlert(_ context.Context, loc int32, a Alert, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failAlert {
		return errors.New("the alert was not stored")
	}
	key := fmt.Sprintf("%d|%s", loc, a.ID)
	seen, ok := s.alerts[key]
	if !ok {
		seen[0] = at
	}
	seen[1] = at
	s.alerts[key] = seen
	return nil
}

func (s *fakeStore) SetAlertsChecked(_ context.Context, loc int32, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if at.After(s.checked[loc]) {
		s.checked[loc] = at
	}
	return nil
}

func (s *fakeStore) OpenPlacements(context.Context) ([]Placement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Placement
	for _, p := range s.placements {
		if p.To == nil {
			out = append(out, p.Placement)
		}
	}
	return out, nil
}

// MovePlacements is one transaction: with failMove set nothing changes.
func (s *fakeStore) MovePlacements(_ context.Context, closeCameras []int32, open []Placement, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moves++
	if s.failMove {
		return errors.New("the transaction failed")
	}
	for _, cam := range closeCameras {
		for i := range s.placements {
			if s.placements[i].CameraID == cam && s.placements[i].To == nil {
				s.placements[i].To = &at
			}
		}
	}
next:
	for _, p := range open {
		for _, have := range s.placements {
			if have.CameraID == p.CameraID && have.To == nil {
				continue next // the one-open-row index
			}
		}
		s.placements = append(s.placements, fakePlacement{Placement: p})
	}
	return nil
}

func (s *fakeStore) SetStation(ctx context.Context, loc int32, id string, mi float64, tz string) error {
	s.mu.Lock()
	hang := s.hangStation
	s.mu.Unlock()
	if hang {
		<-ctx.Done() // a database that never answers
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stations[loc], s.stationMi[loc] = id, mi
	if tz != "" {
		s.timezones[loc] = tz
	}
	return nil
}

func (s *fakeStore) SetTimezone(_ context.Context, loc int32, tz string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timezones[loc] == "" {
		s.timezones[loc] = tz
	}
	return nil
}

func (s *fakeStore) GapCounts(_ context.Context, since time.Time) (map[int32]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[int32]int{}
	for _, r := range s.rows {
		if r.Status == StatusFailed && !r.ObservedAt.Before(since) {
			out[r.LocationID]++
		}
	}
	return out, nil
}

// of returns the stored rows of a source ("nws" matches every station),
// by location then time.
func (s *fakeStore) of(source string) []Reading {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Reading
	for _, r := range s.rows {
		if r.Source == source || counterOf(r.Source) == source {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].LocationID != out[b].LocationID {
			return out[a].LocationID < out[b].LocationID
		}
		return out[a].ObservedAt.Before(out[b].ObservedAt)
	})
	return out
}

func (s *fakeStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.rows)
}

// ── The upstreams, from the recorded payloads ────────────────────────

type upstream struct {
	t   *testing.T
	srv *httptest.Server

	mu sync.Mutex
	// What each upstream does: "" answers the recorded payload; "500", "429"
	// and "hang" fail that way.
	model, nws string
	retryAfter string
	// What was asked.
	modelBatches []int // coordinates per Open-Meteo request
	modelKeys    []string
	points       int
	stationLists int
	latest       map[string]int
	alerts       int
	agents       []string
}

func payload(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newUpstream(t *testing.T) *upstream {
	u := &upstream{t: t, latest: map[string]int{}}
	var recorded []json.RawMessage
	if err := json.Unmarshal(payload(t, "openmeteo_current.json"), &recorded); err != nil || len(recorded) != 2 {
		t.Fatalf("openmeteo fixture: %v", err)
	}
	fail := func(w http.ResponseWriter, r *http.Request, mode string) bool {
		switch mode {
		case "404":
			http.Error(w, "Data Unavailable For Requested Point", http.StatusNotFound)
		case "500":
			http.Error(w, "upstream exploded: secret-internal-detail", http.StatusInternalServerError)
		case "429":
			u.mu.Lock()
			if u.retryAfter != "" {
				w.Header().Set("Retry-After", u.retryAfter)
			}
			u.mu.Unlock()
			http.Error(w, "slow down: secret-internal-detail", http.StatusTooManyRequests)
		case "hang":
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
		default:
			return false
		}
		return true
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/forecast", func(w http.ResponseWriter, r *http.Request) {
		n := len(strings.Split(r.URL.Query().Get("latitude"), ","))
		u.mu.Lock()
		u.modelBatches = append(u.modelBatches, n)
		u.modelKeys = append(u.modelKeys, r.URL.Query().Get("apikey"))
		mode := u.model
		u.mu.Unlock()
		if got := r.URL.Query().Get("current"); len(strings.Split(got, ",")) != 10 {
			t.Errorf("current asks for %q, want exactly 10 variables", got)
		}
		if fail(w, r, mode) {
			return
		}
		if n == 1 {
			_, _ = w.Write(recorded[0])
			return
		}
		out := make([]json.RawMessage, n)
		for i := range out {
			out[i] = recorded[i%2]
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	nws := func(count func(), body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			u.mu.Lock()
			count()
			u.agents = append(u.agents, r.Header.Get("User-Agent"))
			mode := u.nws
			u.mu.Unlock()
			if fail(w, r, mode) {
				return
			}
			_, _ = w.Write(payload(t, body))
		}
	}
	mux.HandleFunc("/points/", nws(func() { u.points++ }, "nws_points.json"))
	mux.HandleFunc("/gridpoints/LIX/68,88/stations", nws(func() { u.stationLists++ }, "nws_stations.json"))
	mux.HandleFunc("/alerts/active", func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.alerts++
		u.agents = append(u.agents, r.Header.Get("User-Agent"))
		mode := u.nws
		u.mu.Unlock()
		if fail(w, r, mode) {
			return
		}
		_, _ = w.Write([]byte(alertsBody))
	})
	mux.HandleFunc("/stations/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.Split(strings.TrimPrefix(r.URL.Path, "/stations/"), "/")[0]
		nws(func() { u.latest[id]++ }, "nws_observation_latest.json")(w, r)
	})
	u.srv = httptest.NewServer(mux)
	t.Cleanup(u.srv.Close)
	return u
}

// alertsBody is /alerts/active as the NWS answers it, cut down to what is
// read: one product with an end, one with only an expiry.
const alertsBody = `{"type":"FeatureCollection","features":[
 {"properties":{"id":"urn:oid:2.49.0.1.840.0.aaa","event":"Flood Watch","severity":"Severe","headline":"Flood Watch until 9 AM",
   "onset":"2026-12-14T00:00:00-06:00","ends":"2026-12-14T09:00:00-06:00","expires":"2026-12-14T03:00:00-06:00"}},
 {"properties":{"id":"urn:oid:2.49.0.1.840.0.bbb","event":"Dense Fog Advisory","severity":"Moderate","headline":"Fog",
   "onset":"2026-12-14T01:00:00-06:00","ends":null,"expires":"2026-12-14T08:00:00-06:00"}}]}`

func (u *upstream) set(model, nws, retryAfter string) {
	u.mu.Lock()
	u.model, u.nws, u.retryAfter = model, nws, retryAfter
	u.mu.Unlock()
}

func (u *upstream) batches() []int {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := append([]int(nil), u.modelBatches...)
	sort.Sort(sort.Reverse(sort.IntSlice(out)))
	return out
}

// The recorded payloads are for this instant: the Open-Meteo step is
// 2026-12-14T03:15Z and the KNEW observation 03:00Z.
var tickAt = time.Date(2026, 12, 14, 3, 15, 0, 0, time.UTC)

func nola(id int32, cams ...int32) Site {
	acct := int32(7)
	return Site{LocationID: id, AccountID: &acct, Lat: 29.95, Lng: -90.07, Cameras: cams}
}

// freshLightning is a GLM store fed at the given time, with these flashes.
func freshLightning(at time.Time, flashes ...lightning.Flash) *lightning.Store {
	s := lightning.NewStore()
	s.SetSites([]lightning.Site{{Slug: "nola", Lat: 29.95, Lon: -90.07}})
	s.Add(flashes, at)
	s.MarkFetched(at)
	return s
}

// newJob is a recorder on the fake store and the fake upstreams, with every
// source on and a commercial key, recording the given sites.
func newJob(u *upstream, store *fakeStore, sites ...Site) *Job {
	quick := fetcher{Timeout: 150 * time.Millisecond, RetryDelay: time.Millisecond}
	return &Job{
		Store:        store,
		ListSites:    func(context.Context) ([]Site, []Uncovered, error) { return sites, nil, nil },
		Sources:      []string{SourceOpenMeteo, SourceNWS, SourceGLM},
		Model:        &OpenMeteo{BaseURL: u.srv.URL, APIKey: "test-key", fetcher: quick},
		Stations:     &NWS{BaseURL: u.srv.URL, UserAgent: NWSUserAgent(""), fetcher: quick},
		Lightning:    freshLightning(tickAt),
		OpenMeteoKey: true,
		Now:          func() time.Time { return tickAt },
	}
}

func near(got *float64, want float64) bool { return got != nil && math.Abs(*got-want) < 0.01 }

// ── Tests ────────────────────────────────────────────────────────────

func TestNextTickIsOnTheQuarterHour(t *testing.T) {
	for now, want := range map[string]string{
		"2026-12-14T03:00:00Z": "2026-12-14T03:15:00Z", // on a boundary: the next one
		"2026-12-14T03:00:01Z": "2026-12-14T03:15:00Z",
		"2026-12-14T03:14:59Z": "2026-12-14T03:15:00Z",
		"2026-12-14T03:46:10Z": "2026-12-14T04:00:00Z",
		"2026-12-31T23:59:00Z": "2027-01-01T00:00:00Z",
	} {
		n, _ := time.Parse(time.RFC3339, now)
		if got := NextTick(n, Interval).Format(time.RFC3339); got != want {
			t.Errorf("NextTick(%s) = %s, want %s", now, got, want)
		}
	}
	if Interval != 15*time.Minute || BootDelay != 60*time.Second || TickCap != 5*time.Minute || Concurrency != 2 || RequestTimeout != 15*time.Second {
		t.Error("the recorder's cadence, cap, concurrency or timeout changed")
	}
}

func TestTickRecordsEverySourceWithItsLabel(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	known := nola(3, 30)
	known.StationID, known.StationMi = "KMSY", f64(11)
	j := newJob(u, store, nola(1, 10, 11), nola(2, 20), known)
	j.Alerts = func(context.Context, float64, float64) ([]Alert, error) {
		return []Alert{{ID: "urn:oid:1", Event: "Flood Watch", Severity: "Severe"}, {ID: ""}}, nil
	}
	j.Tick(context.Background(), tickAt)

	// The model at the site: one request for all three, with the key.
	if got := u.batches(); len(got) != 1 || got[0] != 3 || u.modelKeys[0] != "test-key" {
		t.Fatalf("open-meteo requests = %v keys %v", got, u.modelKeys)
	}
	model := store.of(SourceOpenMeteo)
	if len(model) != 3 {
		t.Fatalf("model rows = %+v", model)
	}
	m := model[0]
	if m.Kind != KindModel || m.Status != StatusOK || m.Backfilled || !m.ObservedAt.Equal(tickAt) || m.DistanceMi != nil ||
		!near(m.TempF, 60.9) || !near(m.FeelsF, 60.6) || !near(m.HumidityPct, 95) || !near(m.WindMph, 8.2) || !near(m.GustMph, 21.3) ||
		!near(m.WindDirDeg, 150) || !near(m.PrecipIn, 0.024) || m.PrecipIntervalS == nil || *m.PrecipIntervalS != 900 ||
		!near(m.VisibilityMi, 19028.872/5280) || !near(m.CloudCoverPct, 100) || m.WeatherCode == nil || *m.WeatherCode != 61 ||
		!near(m.Lat, 29.95) || m.AccountID == nil || *m.AccountID != 7 {
		t.Errorf("model row = %+v", m)
	}

	// The nearest station: found once per location that had none, read once
	// per distinct station, labelled observed with its distance.
	if u.points != 2 || u.stationLists != 2 {
		t.Errorf("station lookups: %d points, %d lists; want 2 and 2 (location 3 already had one)", u.points, u.stationLists)
	}
	if len(u.latest) != 2 || u.latest["KNEW"] != 1 || u.latest["KMSY"] != 1 {
		t.Errorf("latest observation calls = %v, want one per distinct station", u.latest)
	}
	if store.stations[1] != "KNEW" || store.stations[2] != "KNEW" || store.stations[3] != "" || store.timezones[1] != "America/Chicago" {
		t.Errorf("stored stations %v timezones %v", store.stations, store.timezones)
	}
	if mi := store.stationMi[1]; mi < 6 || mi > 9 {
		t.Errorf("KNEW is %.1f mi from the site, want about 7", mi)
	}
	obs := store.of(SourceNWS)
	if len(obs) != 3 || obs[0].Source != "nws:KNEW" || obs[2].Source != "nws:KMSY" {
		t.Fatalf("station rows = %+v", obs)
	}
	o := obs[0]
	if o.Kind != KindObserved || o.Status != StatusOK || !o.ObservedAt.Equal(tickAt.Add(-15*time.Minute)) ||
		!near(o.TempF, 64.4) || !near(o.WindMph, 16.668/1.609344) || o.GustMph != nil || !near(o.VisibilityMi, 10) ||
		!near(o.HumidityPct, 93.88) || !near(o.WindDirDeg, 110) || o.PrecipIn != nil || o.PrecipIntervalS != nil ||
		o.DistanceMi == nil || *o.DistanceMi < 6 || *o.DistanceMi > 9 || !near(o.Lat, 30.05) || o.WeatherCode != nil {
		t.Errorf("station row = %+v", o)
	}
	for _, ua := range u.agents {
		if strings.Contains(ua, "@") || !strings.Contains(ua, "nationcam.com") {
			t.Fatalf("NWS User-Agent %q: must name NationCam and carry no email address", ua)
		}
	}

	// Lightning: sampled from the buffer on the pass's minute.
	glm := store.of(SourceGLM)
	if len(glm) != 3 || glm[0].Kind != KindObserved || glm[0].LightningStatus != lightning.StatusClear || !glm[0].ObservedAt.Equal(tickAt) ||
		*glm[0].Strikes30mi != 0 || *glm[0].LightningAlertMin != 0 || glm[0].TempF != nil {
		t.Errorf("lightning rows = %+v", glm)
	}

	// Alerts: one per location, the one with no id skipped.
	if len(store.alerts) != 3 {
		t.Errorf("alerts = %v", store.alerts)
	}
	// The timezone the model gave is not needed where the NWS already gave one.
	if store.timezones[3] != "America/Chicago" {
		t.Errorf("location 3 has no timezone: %v", store.timezones)
	}

	h, err := j.Health(context.Background())
	if err != nil || !h.Enabled || h.Sites != 3 || h.Cameras != 4 || h.LastTickAt == nil || !h.LastTickAt.Equal(tickAt) ||
		h.CallUnitsToday != 3 || !h.OpenMeteoKey || len(h.Gaps) != 0 || len(h.PerSource) != 4 {
		t.Fatalf("health = %+v, %v", h, err)
	}
	for _, s := range h.PerSource {
		if s.OK != 3 || s.Failed != 0 || s.LastOKAt == nil || s.PausedUntil != nil {
			t.Errorf("source %+v", s)
		}
	}
}

// Coordinates go 50 to a request, never more.
func TestOpenMeteoBatchesFiftyToARequest(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	sites := make([]Site, 120)
	for i := range sites {
		sites[i] = nola(int32(i+1), int32(1000+i))
	}
	j := newJob(u, store, sites...)
	j.Sources = []string{SourceOpenMeteo}
	j.Tick(context.Background(), tickAt)
	if got := u.batches(); len(got) != 3 || got[0] != 50 || got[1] != 50 || got[2] != 20 {
		t.Fatalf("requests carried %v coordinates, want 50, 50, 20", got)
	}
	if n := len(store.of(SourceOpenMeteo)); n != 120 {
		t.Errorf("%d rows, want 120", n)
	}
	if h, _ := j.Health(context.Background()); h.CallUnitsToday != 120 {
		t.Errorf("call units = %d, want one per location", h.CallUnitsToday)
	}
	if _, err := (&OpenMeteo{BaseURL: u.srv.URL, APIKey: "k"}).Current(context.Background(), make([]Point, 51)); err == nil {
		t.Error("the client took 51 points in one request")
	}
}

var fixedReasons = map[string]bool{ReasonTimeout: true, ReasonUpstream5xx: true, ReasonRateLimited: true,
	ReasonFeedStale: true, ReasonUpstreamError: true, ReasonBadResponse: true, ReasonStationSilent: true}

// gapsOf checks that every row of the source is a gap with exactly this
// reason, on the quarter hour, with no values.
func gapsOf(t *testing.T, store *fakeStore, source, reason string, want int) {
	t.Helper()
	rows := store.of(source)
	if len(rows) != want {
		t.Fatalf("%s: %d rows, want %d gap rows: %+v", source, len(rows), want, rows)
	}
	for _, r := range rows {
		if r.Status != StatusFailed || r.Error != reason || !fixedReasons[r.Error] ||
			r.TempF != nil || r.WindMph != nil || r.PrecipIn != nil || r.LightningStatus != "" || r.Lat != nil {
			t.Errorf("%s: gap row = %+v, want reason %q and no values", source, r, reason)
		}
		if !r.ObservedAt.Equal(r.ObservedAt.Truncate(Interval)) {
			t.Errorf("%s: gap row at %s is not on a quarter hour", source, r.ObservedAt)
		}
		if strings.Contains(r.Error, "secret") {
			t.Errorf("%s: upstream text reached a gap row: %q", source, r.Error)
		}
	}
}

func TestFailuresAreExplicitGapRows(t *testing.T) {
	sites := []Site{nola(1, 10), nola(2, 20)}

	t.Run("5xx, after one retry", func(t *testing.T) {
		u, store := newUpstream(t), newFakeStore()
		u.set("500", "500", "")
		j := newJob(u, store, sites...)
		j.Tick(context.Background(), tickAt)
		gapsOf(t, store, SourceOpenMeteo, ReasonUpstream5xx, 2)
		gapsOf(t, store, SourceNWS, ReasonUpstream5xx, 2)
		if len(u.modelBatches) != 2 {
			t.Errorf("open-meteo was asked %d times, want 2 (one retry)", len(u.modelBatches))
		}
		// The other source is not held up by them.
		if glm := store.of(SourceGLM); len(glm) != 2 || glm[0].Status != StatusOK {
			t.Errorf("lightning rows = %+v", glm)
		}
		h, _ := j.Health(context.Background())
		if len(h.Gaps) != 2 || h.Gaps[0].LocationID != 1 || h.Gaps[0].Gaps != 2 {
			t.Errorf("health gaps = %+v", h.Gaps)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		u, store := newUpstream(t), newFakeStore()
		u.set("hang", "hang", "")
		j := newJob(u, store, sites...)
		j.Tick(context.Background(), tickAt)
		gapsOf(t, store, SourceOpenMeteo, ReasonTimeout, 2)
		gapsOf(t, store, SourceNWS, ReasonTimeout, 2)
	})

	t.Run("a station that answers for a known station id", func(t *testing.T) {
		u, store := newUpstream(t), newFakeStore()
		u.set("", "500", "")
		known := nola(1, 10)
		known.StationID = "KNEW"
		j := newJob(u, store, known)
		j.Tick(context.Background(), tickAt)
		if rows := store.of(SourceNWS); len(rows) != 1 || rows[0].Source != "nws:KNEW" || rows[0].Error != ReasonUpstream5xx {
			t.Errorf("rows = %+v", rows)
		}
	})

	t.Run("a station gone silent", func(t *testing.T) {
		u, store := newUpstream(t), newFakeStore()
		j := newJob(u, store, sites...)
		late := tickAt.Add(3 * time.Hour) // the recorded observation is now 3 h 15 min old
		j.Lightning = freshLightning(late)
		j.Tick(context.Background(), late)
		gapsOf(t, store, SourceNWS, ReasonStationSilent, 2)
	})

	t.Run("stale lightning feed", func(t *testing.T) {
		u, store := newUpstream(t), newFakeStore()
		j := newJob(u, store, sites...)
		j.Lightning = freshLightning(tickAt.Add(-lightning.StaleAfter - time.Minute))
		j.Tick(context.Background(), tickAt)
		gapsOf(t, store, SourceGLM, ReasonFeedStale, 2)
	})

	t.Run("a lightning feed never fetched", func(t *testing.T) {
		u, store := newUpstream(t), newFakeStore()
		j := newJob(u, store, sites...)
		j.Lightning = lightning.NewStore()
		j.Tick(context.Background(), tickAt)
		gapsOf(t, store, SourceGLM, ReasonFeedStale, 2)
	})
}

// A 429 is a gap, pauses the source for what Retry-After asks (never more
// than 30 minutes), and is not retried; the source is called again after.
func TestRateLimitPausesTheSource(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	u.set("429", "", "1200") // 20 minutes
	j := newJob(u, store, nola(1, 10), nola(2, 20))
	j.Sources = []string{SourceOpenMeteo, SourceNWS}

	j.Tick(context.Background(), tickAt)
	gapsOf(t, store, SourceOpenMeteo, ReasonRateLimited, 2)
	if len(u.modelBatches) != 1 {
		t.Fatalf("a 429 was retried: %d requests", len(u.modelBatches))
	}
	h, _ := j.Health(context.Background())
	var paused *time.Time
	for _, s := range h.PerSource {
		if s.Source == SourceOpenMeteo {
			paused = s.PausedUntil
		} else if s.PausedUntil != nil {
			t.Errorf("%s is paused too", s.Source)
		}
	}
	if paused == nil || !paused.Equal(tickAt.Add(20*time.Minute)) {
		t.Fatalf("paused until %v, want 20 minutes on", paused)
	}

	// 15 minutes on: still paused. No request at all, and the gap is stored.
	u.set("", "", "")
	j.Tick(context.Background(), tickAt.Add(15*time.Minute))
	if len(u.modelBatches) != 1 {
		t.Fatalf("open-meteo was called while paused: %d requests", len(u.modelBatches))
	}
	gapsOf(t, store, SourceOpenMeteo, ReasonRateLimited, 4)
	// The other source went on being recorded throughout.
	if obs := store.of(SourceNWS); len(obs) != 2 || obs[0].Status != StatusOK {
		t.Errorf("station rows = %+v", obs)
	}

	// 30 minutes on: called again.
	j.Tick(context.Background(), tickAt.Add(30*time.Minute))
	if len(u.modelBatches) != 2 {
		t.Fatalf("open-meteo was not called after the pause: %d requests", len(u.modelBatches))
	}

	for asked, want := range map[time.Duration]time.Duration{
		0: DefaultPause, time.Minute: time.Minute, 20 * time.Minute: 20 * time.Minute, 6 * time.Hour: MaxPause,
	} {
		if got := PauseFor(asked); got != want {
			t.Errorf("PauseFor(%s) = %s, want %s", asked, got, want)
		}
	}
	if MaxPause != 30*time.Minute {
		t.Error("the longest pause is not 30 minutes")
	}
	if got := retryAfter("90", tickAt); got != 90*time.Second {
		t.Errorf("Retry-After 90 = %s", got)
	}
	if got := retryAfter(tickAt.Add(5*time.Minute).Format(http.TimeFormat), tickAt); got != 5*time.Minute {
		t.Errorf("Retry-After as a date = %s", got)
	}
	if got := retryAfter("soon", tickAt); got != 0 {
		t.Errorf("unreadable Retry-After = %s", got)
	}
}

// A 429 from the NWS pauses the NWS only.
func TestRateLimitOnTheStationSource(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	u.set("", "429", "")
	j := newJob(u, store, nola(1, 10))
	j.Tick(context.Background(), tickAt)
	gapsOf(t, store, SourceNWS, ReasonRateLimited, 1)
	if rows := store.of(SourceOpenMeteo); len(rows) != 1 || rows[0].Status != StatusOK {
		t.Errorf("model rows = %+v", rows)
	}
	h, _ := j.Health(context.Background())
	for _, s := range h.PerSource {
		if (s.Source == SourceNWS) != (s.PausedUntil != nil) {
			t.Errorf("source %+v", s)
		}
		if s.Source == SourceNWS && !s.PausedUntil.Equal(tickAt.Add(DefaultPause)) {
			t.Errorf("nws paused until %s", s.PausedUntil)
		}
	}
}

// Two servers running the same pass (a deploy) store each sample once.
func TestSecondWriteOfTheSameSampleChangesNothing(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	a, b := newJob(u, store, nola(1, 10), nola(2, 20)), newJob(u, store, nola(1, 10), nola(2, 20))
	a.Tick(context.Background(), tickAt)
	first := store.count()
	if first != 6 {
		t.Fatalf("%d rows after one pass, want 6", first)
	}
	before := store.of(SourceOpenMeteo)[0]
	b.Tick(context.Background(), tickAt)
	a.Tick(context.Background(), tickAt)
	if store.count() != first {
		t.Errorf("%d rows after the same pass three times, want %d", store.count(), first)
	}
	if after := store.of(SourceOpenMeteo)[0]; after.TempF != before.TempF {
		t.Error("a second write replaced the row")
	}
	if n := len(store.placements); n != 2 {
		t.Errorf("%d placement rows, want 2", n)
	}
	if ok, err := store.InsertObservation(context.Background(), before); ok || err != nil {
		t.Errorf("insert of a stored sample = %v, %v", ok, err)
	}
}

func TestPlacementsFollowTheCamera(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	sites := []Site{nola(1, 10, 11), nola(2, 20)}
	j := newJob(u, store)
	j.Sources = nil // placements do not depend on any source
	j.ListSites = func(context.Context) ([]Site, []Uncovered, error) { return sites, nil, nil }

	j.Tick(context.Background(), tickAt)
	j.Tick(context.Background(), tickAt.Add(15*time.Minute)) // nothing moved: nothing written
	if len(store.placements) != 3 {
		t.Fatalf("placements = %+v", store.placements)
	}
	for _, p := range store.placements {
		if p.To != nil || !p.From.Equal(tickAt) {
			t.Errorf("placement %+v", p)
		}
	}

	// Camera 11 moves to location 2; camera 20 stops being recorded.
	moved := tickAt.Add(30 * time.Minute)
	sites = []Site{nola(1, 10), nola(2, 11)}
	j.Tick(context.Background(), moved)
	type row struct {
		cam, loc int32
		open     bool
	}
	var got []row
	for _, p := range store.placements {
		got = append(got, row{p.CameraID, p.LocationID, p.To == nil})
		if p.To != nil && !p.To.Equal(moved) {
			t.Errorf("placement %+v closed at the wrong time", p)
		}
	}
	sort.Slice(got, func(a, b int) bool {
		if got[a].cam != got[b].cam {
			return got[a].cam < got[b].cam
		}
		return got[a].loc < got[b].loc
	})
	want := []row{{10, 1, true}, {11, 1, false}, {11, 2, true}, {20, 2, false}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("placements = %v, want %v", got, want)
	}
	// Nothing was removed: the closed rows are still there.
	if len(store.placements) != 4 {
		t.Errorf("%d placement rows, want 4", len(store.placements))
	}

	// A failed site list closes nothing.
	j.ListSites = func(context.Context) ([]Site, []Uncovered, error) { return nil, nil, errors.New("db down") }
	j.Tick(context.Background(), moved.Add(15*time.Minute))
	open, _ := store.OpenPlacements(context.Background())
	if len(open) != 2 {
		t.Errorf("a failed site list changed the placements: %+v", store.placements)
	}
}

// The licence rule, at each of the two places that hold it.
func TestWithoutAKeyOpenMeteoIsNeverCalled(t *testing.T) {
	// 1. With no key the effective sources leave open-meteo out whatever was
	// configured, and a source left out is never called, even with a client
	// that could.
	sources, notes := EffectiveSources("open-meteo,nws,goes-glm", false, true)
	u, store := newUpstream(t), newFakeStore()
	j := newJob(u, store, nola(1, 10), nola(2, 20))
	j.Sources, j.OpenMeteoKey = sources, false
	j.Tick(context.Background(), tickAt)
	if len(u.modelBatches) != 0 {
		t.Fatalf("open-meteo was called %d times without a key", len(u.modelBatches))
	}
	if rows := store.of(SourceOpenMeteo); len(rows) != 0 {
		t.Errorf("open-meteo rows without a key (not even gap rows are due): %+v", rows)
	}
	if len(store.of(SourceNWS)) != 2 || len(store.of(SourceGLM)) != 2 {
		t.Errorf("the other sources were not recorded")
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "OPEN_METEO_API_KEY") || !strings.Contains(notes[0], "non-commercial") {
		t.Errorf("notes = %q", notes)
	}
	h, _ := j.Health(context.Background())
	if h.OpenMeteoKey || strings.Contains(strings.Join(h.Sources, ","), SourceOpenMeteo) || h.CallUnitsToday != 0 {
		t.Errorf("health = %+v", h)
	}

	// 2. The client itself makes no request without a key.
	u2 := newUpstream(t)
	_, err := (&OpenMeteo{BaseURL: u2.srv.URL}).Current(context.Background(), []Point{{29.95, -90.07}})
	if !errors.Is(err, ErrNoOpenMeteoKey) || len(u2.modelBatches) != 0 {
		t.Fatalf("a client with no key: err %v, %d requests", err, len(u2.modelBatches))
	}
	// And with one it calls the paid host, never the free one.
	if OpenMeteoCustomerURL != "https://customer-api.open-meteo.com" {
		t.Errorf("the client's host is %q", OpenMeteoCustomerURL)
	}
}

func TestEffectiveSources(t *testing.T) {
	for _, tc := range []struct {
		name, configured  string
		key, lightningJob bool
		want              string
		notes             int
	}{
		{"default, with a key", "", true, true, "open-meteo,nws,goes-glm", 0},
		{"default, no key", "", false, true, "nws,goes-glm", 1},
		{"asked for, no key", "open-meteo", false, true, "", 1},
		{"only open-meteo, with a key", "open-meteo", true, true, "open-meteo", 0},
		{"owner declined open-meteo", "nws,goes-glm", true, true, "nws,goes-glm", 0},
		{"spaces, case and order", " GOES-GLM , Nws ", true, true, "nws,goes-glm", 0},
		{"lightning job off", "", true, false, "open-meteo,nws", 1},
		{"unknown source", "nws,weatherbug", true, true, "nws", 1},
		{"nothing left", "weatherbug", false, false, "", 1},
	} {
		got, notes := EffectiveSources(tc.configured, tc.key, tc.lightningJob)
		if strings.Join(got, ",") != tc.want || len(notes) != tc.notes {
			t.Errorf("%s: sources %v notes %q, want %q and %d notes", tc.name, got, notes, tc.want, tc.notes)
		}
	}
}

func TestLightningSampleCountsTheMinutes(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	// One flash 2 mi away, 8 minutes before the pass; one 20 mi away, 40
	// minutes before (aged out of the 30-minute window by now).
	closeBy := lightning.Flash{Lat: 29.95 + 2.0/69, Lon: -90.07, Time: tickAt.Add(-8 * time.Minute)}
	far := lightning.Flash{Lat: 29.95 + 20.0/69, Lon: -90.07, Time: tickAt.Add(-40 * time.Minute)}
	j := newJob(u, store, nola(1, 10))
	j.Sources = []string{SourceGLM}
	j.Lightning = freshLightning(tickAt, closeBy, far)
	j.Tick(context.Background(), tickAt)
	rows := store.of(SourceGLM)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	r := rows[0]
	// Minutes -14..0: the far flash keeps it at caution for -14..-11 and has
	// aged out by -10; the close one makes it alert for -8..0; -10 and -9
	// are clear.
	if r.LightningStatus != lightning.StatusAlert || *r.Strikes10mi != 1 || *r.Strikes30mi != 1 || !near(r.LightningNearestMi, 2) ||
		*r.LightningAlertMin != 9 || *r.LightningCautionMin != 4 {
		t.Errorf("lightning row = %+v (alert %d caution %d)", r, *r.LightningAlertMin, *r.LightningCautionMin)
	}

	// The pass a minute after a restart samples the same quarter hour under
	// the same key: the stored row stays and no minute is counted twice.
	boot := tickAt.Add(7*time.Minute + 20*time.Second)
	j2 := newJob(u, store, nola(1, 10))
	j2.Sources = []string{SourceGLM}
	j2.Lightning = freshLightning(boot, closeBy)
	j2.Tick(context.Background(), boot)
	rows = store.of(SourceGLM)
	if len(rows) != 1 || !rows[0].ObservedAt.Equal(tickAt) || *rows[0].LightningAlertMin != 9 {
		t.Errorf("after the boot pass: %+v", rows)
	}
}

func TestReasonsNeverCarryUpstreamText(t *testing.T) {
	for _, err := range []error{
		errors.New(`pq: relation "site_observations" does not exist`),
		fmt.Errorf("Get \"https://customer-api.open-meteo.com/v1/forecast?apikey=SECRET\": dial tcp: no route"),
		context.DeadlineExceeded, context.Canceled,
		&UpstreamError{Reason: ReasonUpstream5xx}, &UpstreamError{},
	} {
		if got := ReasonOf(err); !fixedReasons[got] {
			t.Errorf("ReasonOf(%v) = %q, not one of the fixed words", err, got)
		}
	}
	if ReasonOf(context.DeadlineExceeded) != ReasonTimeout || ReasonOf(fmt.Errorf("wrapped: %w", context.DeadlineExceeded)) != ReasonTimeout {
		t.Error("a deadline is not a timeout")
	}
	if g := Gap(Site{LocationID: 1}, SourceOpenMeteo, KindModel, tickAt, ""); g.Error == "" || g.Status != StatusFailed {
		t.Errorf("a gap with no reason = %+v", g)
	}
	// An upstream error's own text names only the reason.
	if msg := (&UpstreamError{Reason: ReasonRateLimited}).Error(); strings.Contains(msg, "http") {
		t.Errorf("error text %q", msg)
	}
}

func TestPrecedence(t *testing.T) {
	order := []string{"station:42", SourceOpenMeteo, "nws:KMSY", "backfill:open-meteo", "backfill:nws:KMSY", SourceGLM}
	want := []int{0, 1, 2, 3, 3, 4}
	for i, s := range order {
		if got := Rank(s); got != want[i] {
			t.Errorf("Rank(%q) = %d, want %d", s, got, want[i])
		}
	}
	if NWSUserAgent("") != "NationCam weather recorder (nationcam.com)" || NWSUserAgent(" ops@nationcam.com ") != "NationCam weather recorder (ops@nationcam.com)" {
		t.Errorf("user agents %q %q", NWSUserAgent(""), NWSUserAgent(" ops@nationcam.com "))
	}
}
