package siteweather

import (
	"context"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
)

// A reading fetched after a gap row of the same step replaces it; a gap row
// offered later never replaces the reading.
func TestAReadingReplacesAGapRowAndNeverTheReverse(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	j := newJob(u, store, nola(1, 10))
	j.Sources = []string{SourceOpenMeteo}

	u.set("500", "", "")
	j.Tick(context.Background(), tickAt)
	gapsOf(t, store, SourceOpenMeteo, ReasonUpstream5xx, 1)

	// The boot pass of a restarted server, a few minutes on, gets the step.
	u.set("", "", "")
	j.Tick(context.Background(), tickAt.Add(4*time.Minute))
	rows := store.of(SourceOpenMeteo)
	if len(rows) != 1 || rows[0].Status != StatusOK || rows[0].Error != "" || rows[0].TempF == nil || !rows[0].ObservedAt.Equal(tickAt) {
		t.Fatalf("the gap row was not replaced by the reading: %+v", rows)
	}

	// And a failure after that leaves the reading alone.
	u.set("500", "", "")
	j.Tick(context.Background(), tickAt.Add(5*time.Minute))
	if rows := store.of(SourceOpenMeteo); len(rows) != 1 || rows[0].Status != StatusOK || rows[0].TempF == nil {
		t.Errorf("a gap row replaced a reading: %+v", rows)
	}
}

// stationFeed is a station whose latest observation the test sets.
type stationFeed struct {
	obs     StationObs
	lookups int
	panicIn string
}

func (s *stationFeed) Station(context.Context, float64, float64) (StationInfo, error) {
	s.lookups++
	if s.panicIn == "station" {
		panic("station lookup blew up")
	}
	return StationInfo{ID: "KNEW", Lat: 30.04, Lng: -90.03, Timezone: "America/Chicago"}, nil
}

func (s *stationFeed) Latest(context.Context, string) (StationObs, error) {
	if s.panicIn == "latest" {
		panic("station read blew up")
	}
	return s.obs, nil
}

// The NWS publishes an observation with values missing and fills them in
// later: what was NULL is filled, what was stored is never changed.
func TestALaterObservationFillsOnlyWhatWasMissing(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	feed := &stationFeed{obs: StationObs{StationID: "KNEW", ObservedAt: tickAt.Add(-15 * time.Minute), TempF: f64(61)}}
	j := newJob(u, store, nola(1, 10))
	j.Sources, j.Stations = []string{SourceNWS}, feed

	j.Tick(context.Background(), tickAt)
	rows := store.of(SourceNWS)
	if len(rows) != 1 || !near(rows[0].TempF, 61) || rows[0].WindMph != nil {
		t.Fatalf("first sighting = %+v", rows)
	}
	// Fifteen minutes on the same observation has its wind, and (wrongly) a
	// different temperature.
	feed.obs.TempF, feed.obs.WindMph, feed.obs.PrecipIn = f64(99), f64(12), f64(0.1)
	j.Tick(context.Background(), tickAt.Add(15*time.Minute))
	rows = store.of(SourceNWS)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	r := rows[0]
	if !near(r.WindMph, 12) || !near(r.PrecipIn, 0.1) || r.PrecipIntervalS == nil || *r.PrecipIntervalS != 3600 {
		t.Errorf("the missing values were not filled: %+v", r)
	}
	if !near(r.TempF, 61) {
		t.Errorf("a stored value was changed: temp %v, want 61", *r.TempF)
	}
}

// Alerts are the NWS: a 429 on them pauses it (for what Retry-After asks),
// and while it is paused no alerts request is made at all.
func TestAlertsHonourTheNWSPause(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	nws := &NWS{BaseURL: u.srv.URL, fetcher: fetcher{Timeout: 150 * time.Millisecond, RetryDelay: time.Millisecond}}
	j := newJob(u, store, nola(1, 10), nola(2, 20), nola(3, 30), nola(4, 40), nola(5, 50))
	j.Sources, j.Stations, j.Alerts = []string{SourceNWS}, nil, nws.Alerts
	asked := func() int {
		u.mu.Lock()
		defer u.mu.Unlock()
		return u.alerts
	}

	// Recorded: both products, the one with no end by its expiry.
	j.Tick(context.Background(), tickAt)
	if asked() != 5 || len(store.alerts) != 10 {
		t.Fatalf("%d alert requests, %d alerts stored; want 5 and 10", asked(), len(store.alerts))
	}
	got, err := nws.Alerts(context.Background(), 29.95, -90.07)
	if err != nil || len(got) != 2 || got[0].Event != "Flood Watch" || got[0].Severity != "Severe" || got[0].Onset == nil ||
		!got[0].Ends.Equal(time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)) || !got[1].Ends.Equal(time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)) {
		t.Fatalf("alerts = %+v, %v", got, err)
	}
	before := asked()

	// A 429: at most the requests already in flight, then the NWS is paused.
	u.set("", "429", "1200")
	at := tickAt.Add(15 * time.Minute)
	j.Tick(context.Background(), at)
	if n := asked() - before; n < 1 || n > Concurrency {
		t.Fatalf("%d alert requests in the pass that met a 429, want at most %d", n, Concurrency)
	}
	h, _ := j.Health(context.Background())
	paused := false
	for _, s := range h.PerSource {
		paused = paused || (s.Source == SourceNWS && s.PausedUntil != nil)
	}
	j.mu.Lock()
	until := j.paused[SourceNWS]
	j.mu.Unlock()
	if !until.Equal(at.Add(20 * time.Minute)) {
		t.Fatalf("the NWS is paused until %v (shown %v), want 20 minutes on", until, paused)
	}

	// Still paused a quarter hour on: no request at all, though it would work.
	u.set("", "", "")
	before = asked()
	j.Tick(context.Background(), tickAt.Add(30*time.Minute))
	if asked() != before {
		t.Fatalf("%d alert requests were made while the NWS was paused", asked()-before)
	}
	// And after the pause it is asked again.
	j.Tick(context.Background(), tickAt.Add(45*time.Minute))
	if asked() != before+5 {
		t.Errorf("%d alert requests after the pause, want 5", asked()-before)
	}

	// A pause the stations caused stops the alerts too.
	u2, store2 := newUpstream(t), newFakeStore()
	j2 := newJob(u2, store2, nola(1, 10))
	j2.Sources = []string{SourceNWS}
	j2.Alerts = (&NWS{BaseURL: u2.srv.URL}).Alerts
	j2.mu.Lock()
	j2.paused = map[string]time.Time{SourceNWS: tickAt.Add(time.Minute)}
	j2.mu.Unlock()
	j2.Tick(context.Background(), tickAt)
	if u2.alerts != 0 || u2.points != 0 {
		t.Errorf("a paused NWS was asked: %d alerts, %d points", u2.alerts, u2.points)
	}
}

// A location whose station lookup fails is looked up once, not on every
// pass. Outside the NWS's coverage (/points answers 404) is definitive and is
// left for a day; a failure that passes (a 5xx, a timeout) is asked again
// after an hour, so an NWS outage does not cost a day of observations.
func TestAFailedStationLookupIsNotRepeatedEveryPass(t *testing.T) {
	for mode, want := range map[string]struct {
		points int // requests the one lookup makes
		reason string
		wait   time.Duration
	}{
		"404":  {1, ReasonUpstreamError, LookupRetryAfter}, // outside coverage: definitive
		"500":  {2, ReasonUpstream5xx, LookupRetrySoon},    // one retry inside the one lookup
		"hang": {2, ReasonTimeout, LookupRetrySoon},
	} {
		u, store := newUpstream(t), newFakeStore()
		site := nola(1, 10)
		j := newJob(u, store)
		j.Sources = []string{SourceNWS}
		j.ListSites = func(context.Context) ([]Site, []Uncovered, error) { return []Site{site}, nil, nil }
		u.set("", mode, "")
		// A request that hung is still being counted after the client gave
		// up on it, so the count is read under the upstream's lock.
		points := func() int {
			u.mu.Lock()
			defer u.mu.Unlock()
			return u.points
		}

		const passes = 3 // 45 minutes: inside the shorter wait
		for i := 0; i < passes; i++ {
			j.Tick(context.Background(), tickAt.Add(time.Duration(i)*Interval))
		}
		if points() != want.points {
			t.Fatalf("%s: %d /points requests over %d passes, want %d (one lookup)", mode, points(), passes, want.points)
		}
		// Every pass still has its gap row, with the lookup's reason.
		gapsOf(t, store, SourceNWS, want.reason, passes)

		// Moving the location asks again at once.
		site.Lat += 0.5
		moved := tickAt.Add(passes * Interval)
		j.Tick(context.Background(), moved)
		if points() != 2*want.points {
			t.Errorf("%s: moved location: %d /points requests, want %d", mode, points(), 2*want.points)
		}
		// And so does the wait going by, when the NWS answers again.
		u.set("", "", "")
		if want.wait > LookupRetrySoon {
			// Outside coverage is not asked about again after the short wait.
			j.Tick(context.Background(), moved.Add(LookupRetrySoon))
		}
		j.Tick(context.Background(), moved.Add(want.wait-time.Minute))
		if points() != 2*want.points {
			t.Errorf("%s: asked again before %s was out: %d /points requests", mode, want.wait, points())
		}
		j.Tick(context.Background(), moved.Add(want.wait))
		if points() != 2*want.points+1 || store.stations[1] != "KNEW" {
			t.Errorf("%s: after %s: %d /points requests, station %q", mode, want.wait, points(), store.stations[1])
		}
	}
	if LookupRetryAfter != 24*time.Hour || LookupRetrySoon != time.Hour {
		t.Errorf("waits are %s (outside coverage) and %s (passing failure), want 24h and 1h", LookupRetryAfter, LookupRetrySoon)
	}

	// A 429 is the pause's business, not a failed lookup.
	u, store := newUpstream(t), newFakeStore()
	j := newJob(u, store, nola(1, 10))
	j.Sources = []string{SourceNWS}
	u.set("", "429", "60")
	j.Tick(context.Background(), tickAt)
	u.set("", "", "")
	j.Tick(context.Background(), tickAt.Add(Interval))
	if u.points != 2 || store.stations[1] != "KNEW" {
		t.Errorf("after a 429: %d /points requests, station %q", u.points, store.stations[1])
	}
}

// A database that never answers a station write cannot hold the pass.
func TestAHungStationWriteCannotHoldThePass(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	store.hangStation = true
	j := newJob(u, store, nola(1, 10))
	j.Sources = []string{SourceNWS}
	j.WriteTimeout = 50 * time.Millisecond

	// The server's context is never cancelled: only the write's own bound
	// can end it.
	done := make(chan struct{})
	go func() {
		defer close(done)
		j.Tick(context.Background(), tickAt)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the pass is still waiting on a station write after 5 s")
	}
	// The sample itself was still taken and stored.
	if rows := store.of(SourceNWS); len(rows) != 1 || rows[0].Status != StatusOK {
		t.Errorf("station rows = %+v", rows)
	}
	if WriteTimeout != 10*time.Second {
		t.Error("a write is not bounded at 10 seconds")
	}
}

type panicModel struct{}

func (panicModel) Current(context.Context, []Point) ([]ModelReading, error) {
	panic("model blew up")
}

// A panic anywhere in a pass is logged and over: the other sources are
// recorded, the next pass runs, and the process is not taken down.
func TestAPanicNeverLeavesTheRecorder(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	j := newJob(u, store, nola(1, 10))
	feed := &stationFeed{panicIn: "latest", obs: StationObs{StationID: "KNEW", ObservedAt: tickAt, TempF: f64(61)}}
	j.Model, j.Stations = panicModel{}, feed
	j.Alerts = func(context.Context, float64, float64) ([]Alert, error) { panic("alerts blew up") }

	j.Tick(context.Background(), tickAt) // would end the test binary
	if rows := store.of(SourceGLM); len(rows) != 1 || rows[0].Status != StatusOK {
		t.Fatalf("lightning was not recorded beside three panicking sources: %+v", rows)
	}

	// The next pass runs (the pass lock was released) and records again.
	feed.panicIn = ""
	j.Model = &OpenMeteo{BaseURL: u.srv.URL, APIKey: "test-key"}
	j.Tick(context.Background(), tickAt.Add(Interval))
	if len(store.of(SourceOpenMeteo)) != 1 || len(store.of(SourceNWS)) != 1 || len(store.of(SourceGLM)) != 2 {
		t.Errorf("the pass after a panic: %d model, %d station, %d lightning rows",
			len(store.of(SourceOpenMeteo)), len(store.of(SourceNWS)), len(store.of(SourceGLM)))
	}

	// A panic outside any source (listing the sites) ends that pass only.
	j.ListSites = func(context.Context) ([]Site, []Uncovered, error) { panic("site list blew up") }
	j.Tick(context.Background(), tickAt.Add(2*Interval))
	j.ListSites = func(context.Context) ([]Site, []Uncovered, error) { return []Site{nola(1, 10)}, nil, nil }
	j.Tick(context.Background(), tickAt.Add(3*Interval))
	if n := len(store.of(SourceGLM)); n != 3 {
		t.Errorf("%d lightning rows after a pass that panicked and one that did not, want 3", n)
	}
}

// A camera that moved has its old row closed and its new one opened in one
// transaction: if that fails nothing changed, and the next pass does both.
func TestAMoveIsOneTransaction(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	sites := []Site{nola(1, 10), nola(2, 20)}
	j := newJob(u, store)
	j.Sources = nil
	j.ListSites = func(context.Context) ([]Site, []Uncovered, error) { return sites, nil, nil }
	j.Tick(context.Background(), tickAt)
	if store.moves != 1 || len(store.placements) != 2 {
		t.Fatalf("%d transactions, placements %+v", store.moves, store.placements)
	}
	j.Tick(context.Background(), tickAt.Add(Interval)) // nothing moved: no transaction
	if store.moves != 1 {
		t.Errorf("a pass with nothing to change opened a transaction")
	}

	// Camera 10 moves to location 2 and camera 20 leaves, and the database fails.
	sites = []Site{nola(2, 10)}
	store.failMove = true
	j.Tick(context.Background(), tickAt.Add(2*Interval))
	open, _ := store.OpenPlacements(context.Background())
	if store.moves != 2 || len(open) != 2 || len(store.placements) != 2 {
		t.Fatalf("a failed move changed the placements: %+v", store.placements)
	}
	// The next pass does all of it, at its own time, in one go.
	store.failMove = false
	at := tickAt.Add(3 * Interval)
	j.Tick(context.Background(), at)
	open, _ = store.OpenPlacements(context.Background())
	if store.moves != 3 || len(open) != 1 || open[0].CameraID != 10 || open[0].LocationID != 2 || !open[0].From.Equal(at) || len(store.placements) != 3 {
		t.Errorf("after the retry: %d transactions, open %+v, all %+v", store.moves, open, store.placements)
	}
}

// Lightning minutes are counted per quarter hour, by any server, however
// passes overlap: the rows add up to the minutes there were.
func TestLightningMinutesAreNeverCountedTwice(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	// Close flashes every minute from 03:02 to 03:28: alert from 03:02 on.
	var flashes []lightning.Flash
	for m := 2; m <= 28; m++ {
		flashes = append(flashes, lightning.Flash{Lat: 29.95 + 2.0/69, Lon: -90.07, Time: tickAt.Add(time.Duration(m-15) * time.Minute)})
	}
	job := func(fedAt time.Time) *Job {
		j := newJob(u, store, nola(1, 10))
		j.Sources = []string{SourceGLM}
		j.Lightning = freshLightning(fedAt, flashes...)
		return j
	}
	second := tickAt.Add(Interval) // 03:30
	boot := tickAt.Add(7*time.Minute + 20*time.Second)

	// One server takes 03:15; a second boots at 03:22 and both take 03:30,
	// in either order, with a third pass thrown in.
	a := job(second)
	a.Tick(context.Background(), tickAt)
	b := job(second)
	b.Tick(context.Background(), boot)
	b.Tick(context.Background(), second)
	a.Tick(context.Background(), second)
	b.Tick(context.Background(), second.Add(20*time.Second))

	rows := store.of(SourceGLM)
	if len(rows) != 2 || !rows[0].ObservedAt.Equal(tickAt) || !rows[1].ObservedAt.Equal(second) {
		t.Fatalf("rows = %+v, want one on each quarter hour", rows)
	}
	// 03:01..03:15 holds 14 alert minutes (03:02 on), 03:16..03:30 all 15.
	if *rows[0].LightningAlertMin != 14 || *rows[1].LightningAlertMin != 15 {
		t.Errorf("alert minutes = %d and %d, want 14 and 15", *rows[0].LightningAlertMin, *rows[1].LightningAlertMin)
	}
	total := 0
	for _, r := range rows {
		total += int(*r.LightningAlertMin) + int(*r.LightningCautionMin)
	}
	if total != 29 {
		t.Errorf("%d minutes recorded over a half hour that had 29 in alert", total)
	}

	// The boot pass alone writes the quarter hour before it, and does not
	// count what happened after that boundary.
	store2 := newFakeStore()
	c := newJob(u, store2, nola(1, 10))
	c.Sources = []string{SourceGLM}
	c.Lightning = freshLightning(boot, flashes...)
	c.Tick(context.Background(), boot)
	rows = store2.of(SourceGLM)
	if len(rows) != 1 || !rows[0].ObservedAt.Equal(tickAt) || *rows[0].LightningAlertMin != 14 || *rows[0].Strikes10mi != 14 {
		t.Errorf("boot pass row = %+v (alert min %d, strikes %d)", rows, *rows[0].LightningAlertMin, *rows[0].Strikes10mi)
	}
}

// A location's alerts count as checked only when the fetch for it answered
// and what it listed was stored, a fetch that found nothing included. A
// failed fetch, a paused NWS, an NWS that is not a source and an alert that
// could not be stored all leave the time alone, so a reader can tell "none in
// force" from "not known".
func TestAlertsCheckedOnlyAfterASuccessfulFetch(t *testing.T) {
	u, store := newUpstream(t), newFakeStore()
	j := newJob(u, store, nola(1, 10), nola(2, 20), nola(3, 30))
	j.Sources, j.Stations = []string{SourceNWS}, nil
	sites, _, _ := j.ListSites(context.Background())
	lat := map[float64]int32{}
	for i := range sites {
		sites[i].Lat += float64(i) / 100 // tell the three apart by latitude
		lat[sites[i].Lat] = sites[i].LocationID
	}
	j.ListSites = func(context.Context) ([]Site, []Uncovered, error) { return sites, nil, nil }
	j.Alerts = func(_ context.Context, la, _ float64) ([]Alert, error) {
		switch lat[la] {
		case 1:
			return nil, nil // answered: none in force
		case 2:
			return []Alert{{ID: "urn:oid:2", Event: "Flood Watch"}}, nil
		}
		return nil, &UpstreamError{Reason: ReasonTimeout}
	}
	j.Tick(context.Background(), tickAt)
	if !store.checked[1].Equal(tickAt) || !store.checked[2].Equal(tickAt) {
		t.Errorf("checked = %v, want locations 1 (no alerts) and 2 at the pass's time", store.checked)
	}
	if _, ok := store.checked[3]; ok {
		t.Errorf("a failed alerts fetch was noted as a check: %v", store.checked)
	}

	// The NWS paused: nothing is fetched, so nothing is noted.
	j.mu.Lock()
	j.paused = map[string]time.Time{SourceNWS: tickAt.Add(20 * time.Minute)}
	j.mu.Unlock()
	j.Tick(context.Background(), tickAt.Add(15*time.Minute))
	if !store.checked[1].Equal(tickAt) || !store.checked[2].Equal(tickAt) || len(store.checked) != 2 {
		t.Errorf("a paused pass moved the check: %v", store.checked)
	}

	// An alert that could not be stored: the count would be wrong, so the
	// location is not noted; the one with nothing to store still is.
	j.mu.Lock()
	j.paused = nil
	j.mu.Unlock()
	store.mu.Lock()
	store.failAlert = true
	store.mu.Unlock()
	later := tickAt.Add(30 * time.Minute)
	j.Tick(context.Background(), later)
	if !store.checked[1].Equal(later) || !store.checked[2].Equal(tickAt) {
		t.Errorf("after a failed alert write: %v", store.checked)
	}

	// The NWS is not a source: alerts are never fetched and never noted.
	u2, store2 := newUpstream(t), newFakeStore()
	j2 := newJob(u2, store2, nola(1, 10))
	j2.Sources = []string{SourceOpenMeteo, SourceGLM}
	j2.Alerts = func(context.Context, float64, float64) ([]Alert, error) { return nil, nil }
	j2.Tick(context.Background(), tickAt)
	if len(store2.checked) != 0 {
		t.Errorf("alerts were noted as checked without the NWS: %v", store2.checked)
	}
}
