package siteweather

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ── The gap fill's half of the fake store ────────────────────────────

func (s *fakeStore) LocationStays(_ context.Context, loc int32) ([]Stay, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Stay
	for _, p := range s.placements {
		if p.LocationID == loc {
			out = append(out, Stay{LocationID: loc, From: p.From, To: p.To})
		}
	}
	return out, nil
}

// TryFillLock is the advisory lock: fillLockHeld is another server
// holding it.
func (s *fakeStore) TryFillLock(context.Context) (func(), bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fillLockHeld || s.fillLocked {
		return nil, false, nil
	}
	s.fillLocked = true
	return func() {
		s.mu.Lock()
		s.fillLocked = false
		s.mu.Unlock()
	}, true, nil
}

func (s *fakeStore) FirstRecorded(_ context.Context, loc int32) (time.Time, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var first time.Time
	for _, r := range s.rows {
		if r.LocationID == loc && !r.Backfilled && (first.IsZero() || r.ObservedAt.Before(first)) {
			first = r.ObservedAt
		}
	}
	return first, !first.IsZero(), nil
}

// ── Upstreams with a past ────────────────────────────────────────────

// fakePast is the model's past: a value on every 15-minute step from
// pastDays days before fillAt to the end of the next day, the same at every
// point. Steps in skip are not answered; steps in nulls are answered with
// every value null; shift moves every time by that much (an answer off the
// grid).
type fakePast struct {
	mu     sync.Mutex
	days   []int
	points []int
	err    error
	skip   map[int64]bool
	nulls  map[int64]bool
	shift  time.Duration
	extra  []ModelReading // added to every series
	after  func()         // called after answering, when set
	delay  time.Duration  // how long each request takes
	calls  atomic.Int32
	// What a test makes it do: block until its context ends or release is
	// closed (nil: never blocks), counting requests in flight.
	block    bool
	release  chan struct{}
	inflight atomic.Int32
	maxIn    atomic.Int32
}

func (f *fakePast) Past(ctx context.Context, pts []Point, pastDays int) ([][]ModelReading, error) {
	f.calls.Add(1)
	n := f.inflight.Add(1)
	defer f.inflight.Add(-1)
	for {
		m := f.maxIn.Load()
		if n <= m || f.maxIn.CompareAndSwap(m, n) {
			break
		}
	}
	if f.block {
		select {
		case <-ctx.Done():
			return nil, &UpstreamError{Reason: ReasonTimeout}
		case <-f.release:
		}
	}
	time.Sleep(f.delay)
	if f.after != nil {
		defer f.after()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.days = append(f.days, pastDays)
	f.points = append(f.points, len(pts))
	if f.err != nil {
		return nil, f.err
	}
	var series []ModelReading
	end := fillAt.Truncate(24 * time.Hour).Add(48 * time.Hour)
	for t := fillAt.Truncate(24 * time.Hour).Add(-time.Duration(pastDays) * 24 * time.Hour); t.Before(end); t = t.Add(StepModel) {
		switch {
		case f.skip[t.Unix()]:
			continue
		case f.nulls[t.Unix()]:
			series = append(series, ModelReading{ObservedAt: t.Add(f.shift), IntervalS: 900})
			continue
		}
		series = append(series, ModelReading{ObservedAt: t.Add(f.shift), IntervalS: 900, TempF: f64(50), PrecipIn: f64(0.01), WindMph: f64(5)})
	}
	series = append(series, f.extra...)
	out := make([][]ModelReading, len(pts))
	for i := range pts {
		out[i] = series
	}
	return out, nil
}

// fakeHistory is a station that reported at :53 every hour. Hours in nulls
// have an observation with no value; extra is added to every answer.
type fakeHistory struct {
	mu    sync.Mutex
	spans []span
	ids   []string
	err   error
	nulls map[int64]bool
	extra []StationObs
	// block: wait until the context ends or release is closed.
	block    bool
	release  chan struct{}
	inflight atomic.Int32
	maxIn    atomic.Int32
	started  chan struct{} // gets a value as each request starts, when set
	delay    time.Duration // how long each request takes
}

func (f *fakeHistory) History(ctx context.Context, id string, start, end time.Time) ([]StationObs, bool, error) {
	n := f.inflight.Add(1)
	defer f.inflight.Add(-1)
	for {
		m := f.maxIn.Load()
		if n <= m || f.maxIn.CompareAndSwap(m, n) {
			break
		}
	}
	if f.started != nil {
		f.started <- struct{}{}
	}
	if f.block {
		select {
		case <-ctx.Done():
			return nil, false, &UpstreamError{Reason: ReasonTimeout}
		case <-f.release:
		}
	}
	time.Sleep(f.delay)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.spans = append(f.spans, span{start, end})
	f.ids = append(f.ids, id)
	if f.err != nil {
		return nil, false, f.err
	}
	var out []StationObs
	for t := start.Truncate(time.Hour).Add(53 * time.Minute); !t.After(end); t = t.Add(time.Hour) {
		if t.Before(start) {
			continue
		}
		if f.nulls[t.Unix()] {
			out = append(out, StationObs{StationID: id, ObservedAt: t, Lat: 30.05, Lng: -90.03, HasCoords: true})
			continue
		}
		out = append(out, StationObs{StationID: id, ObservedAt: t, TempF: f64(49), PrecipIn: f64(0.02),
			Lat: 30.05, Lng: -90.03, HasCoords: true})
	}
	out = append(out, f.extra...)
	return out, false, nil
}

func (f *fakeHistory) requests() []span {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]span(nil), f.spans...)
}

// fillAt is the fake clock of the fill tests.
var fillAt = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func fillSite() Site {
	s := nola(5, 51)
	s.StationID, s.StationMi, s.Timezone = "KNEW", f64(8.3), "America/Chicago"
	return s
}

// fillJob is a recorder that can fill, on the fake store, with every source
// on, recording the given sites.
func fillJob(store *fakeStore, past *fakePast, hist *fakeHistory, sites ...Site) *Job {
	return &Job{
		Store:          store,
		Fills:          store,
		ListSites:      func(context.Context) ([]Site, []Uncovered, error) { return sites, nil, nil },
		Sources:        []string{SourceOpenMeteo, SourceNWS, SourceGLM},
		PastModel:      past,
		StationHistory: hist,
		OpenMeteoKey:   true,
		Now:            func() time.Time { return fillAt },
	}
}

// recordFrom stores what the recorder would have: a model sample every 15
// minutes and a station one at :53 every hour, in (from, to], except at the
// times the holes cover; and the camera's stay from `from`.
func recordFrom(store *fakeStore, s Site, from, to time.Time, holes ...span) {
	inHole := func(t time.Time) bool {
		for _, h := range holes {
			if t.After(h.from) && !t.After(h.to) {
				return true
			}
		}
		return false
	}
	ctx := context.Background()
	for t := from.Add(StepModel); !t.After(to); t = t.Add(StepModel) {
		if !inHole(t) {
			_, _ = store.InsertObservation(ctx, Reading{LocationID: s.LocationID, AccountID: s.AccountID, Source: SourceOpenMeteo, Kind: KindModel,
				ObservedAt: t, Status: StatusOK, TempF: f64(51)})
		}
	}
	for t := from.Truncate(time.Hour).Add(53 * time.Minute); !t.After(to); t = t.Add(time.Hour) {
		if t.After(from) && !inHole(t) {
			_, _ = store.InsertObservation(ctx, Reading{LocationID: s.LocationID, AccountID: s.AccountID, Source: PrefixNWS + s.StationID, Kind: KindObserved,
				ObservedAt: t, Status: StatusOK, TempF: f64(50)})
		}
	}
	store.mu.Lock()
	for _, c := range s.Cameras {
		store.placements = append(store.placements, fakePlacement{Placement: Placement{CameraID: c, LocationID: s.LocationID, From: from}})
	}
	store.mu.Unlock()
}

func filled(store *fakeStore, prefix string) []Reading {
	store.mu.Lock()
	defer store.mu.Unlock()
	var out []Reading
	for _, r := range store.rows {
		if strings.HasPrefix(r.Source, prefix) {
			out = append(out, r)
		}
	}
	return out
}

func sourceOf(t *testing.T, res FillResult, source string) FillSource {
	t.Helper()
	for _, s := range res.Sources {
		if s.Source == source {
			return s
		}
	}
	t.Fatalf("no %s in %+v", source, res.Sources)
	return FillSource{}
}

// ── Tests ────────────────────────────────────────────────────────────

func TestFillAsksOnlyForTheGaps(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	start := fillAt.Add(-72 * time.Hour)
	// The recorder was down for two hours a day ago, and has not yet written
	// the last hour (the fill leaves its last 30 minutes alone).
	hole := span{fillAt.Add(-26 * time.Hour), fillAt.Add(-24 * time.Hour)}
	recordFrom(store, s, start, fillAt.Add(-time.Hour), hole)
	// A gap row in the hole is not a good sample: its step is filled too,
	// and the gap row is left as it is.
	gapAt := hole.from.Add(StepModel)
	_, _ = store.InsertObservation(context.Background(), Gap(s, SourceOpenMeteo, KindModel, gapAt, ReasonTimeout))
	recordedBefore := len(filled(store, SourceOpenMeteo)) + len(filled(store, PrefixNWS))

	job := fillJob(store, past, hist, s)
	res, err := job.Fill(context.Background(), fillAt)
	if err != nil {
		t.Fatal(err)
	}

	// The model: 8 steps of the hole plus fillAt-45m and fillAt-30m.
	model := filled(store, SourceBackfillModel)
	if len(model) != 10 {
		t.Fatalf("model rows filled = %d, want 10", len(model))
	}
	for _, r := range model {
		inHole := r.ObservedAt.After(hole.from) && !r.ObservedAt.After(hole.to)
		recent := r.ObservedAt.After(fillAt.Add(-time.Hour)) && !r.ObservedAt.After(fillAt.Add(-FillSettle))
		if !inHole && !recent {
			t.Errorf("model filled at %s, which had a sample", r.ObservedAt)
		}
		if !r.Backfilled || r.Kind != KindModel || r.Status != StatusOK || r.PrecipIntervalS == nil || *r.PrecipIntervalS != 900 {
			t.Errorf("model row = %+v", r)
		}
	}
	// The station: the two hours of the hole, not the hour in progress.
	station := filled(store, PrefixBackfillNWS+"KNEW")
	if len(station) != 2 {
		t.Fatalf("station rows filled = %d, want 2: %+v", len(station), station)
	}
	for _, r := range station {
		if !r.Backfilled || r.Kind != KindObserved || r.DistanceMi == nil || r.Lat == nil {
			t.Errorf("station row = %+v", r)
		}
		if r.ObservedAt.Before(hole.from) || r.ObservedAt.After(hole.to) {
			t.Errorf("station filled at %s, outside the hole", r.ObservedAt)
		}
	}
	// The requests: one for the model, a day and a bit back; one for the
	// station, covering only the missing hours.
	if len(past.days) != 1 || past.days[0] != 3 {
		t.Errorf("past_days asked = %v, want [3]", past.days)
	}
	if req := hist.requests(); len(req) != 1 || req[0].from.Before(hole.from) || req[0].to.After(hole.to) {
		t.Errorf("station history asked for %+v, want within the hole %+v", req, hole)
	}
	// Nothing recorded was touched: same rows, the gap row still a gap.
	if n := len(filled(store, SourceOpenMeteo)) + len(filled(store, PrefixNWS)); n != recordedBefore {
		t.Errorf("recorded rows %d → %d", recordedBefore, n)
	}
	if r := store.rows[keyOf(s.LocationID, SourceOpenMeteo, gapAt)]; r.Status != StatusFailed {
		t.Errorf("the recorded gap row was changed: %+v", r)
	}
	if res.Written != 12 || res.Requests != 2 || res.Failed != 0 {
		t.Errorf("result = %+v", res)
	}
	if m := sourceOf(t, res, SourceBackfillModel); m.Missing != 10 || m.Written != 10 || m.Note != "" {
		t.Errorf("model source = %+v", m)
	}

	// Run again: nothing is missing, nothing is asked, nothing is written.
	again, err := job.Fill(context.Background(), fillAt)
	if err != nil {
		t.Fatal(err)
	}
	if again.Written != 0 || again.Requests != 0 || past.calls.Load() != 1 || len(hist.requests()) != 1 {
		t.Errorf("second fill = %+v, model calls %d, station calls %d", again, past.calls.Load(), len(hist.requests()))
	}
}

func keyOf(loc int32, source string, at time.Time) string {
	return fmt.Sprintf("%d|%s|%s", loc, source, at.UTC().Format(time.RFC3339))
}

func TestFillKeepsToEachSourcesBounds(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	// Recorded since 100 days ago, and then the recorder never ran again.
	first := fillAt.Add(-100 * 24 * time.Hour)
	recordFrom(store, s, first.Add(-StepModel), first)

	res, err := fillJob(store, past, hist, s).Fill(context.Background(), fillAt)
	if err != nil {
		t.Fatal(err)
	}
	if len(past.days) != 1 || past.days[0] != ModelPastDays {
		t.Errorf("past_days asked = %v, want [%d]", past.days, ModelPastDays)
	}
	for _, r := range filled(store, SourceBackfillModel) {
		if r.ObservedAt.Before(fillAt.Add(-ModelPastDays * 24 * time.Hour)) {
			t.Fatalf("model filled at %s, more than %d days back", r.ObservedAt, ModelPastDays)
		}
	}
	for _, sp := range hist.requests() {
		if sp.from.Before(fillAt.Add(-StationHistoryDays*24*time.Hour)) || sp.to.Sub(sp.from) > StationHistoryChunk {
			t.Fatalf("station history asked for %s – %s", sp.from, sp.to)
		}
	}
	station := filled(store, PrefixBackfillNWS)
	for _, r := range station {
		if r.ObservedAt.Before(fillAt.Add(-StationHistoryDays * 24 * time.Hour)) {
			t.Fatalf("station filled at %s, more than %d days back", r.ObservedAt, StationHistoryDays)
		}
	}
	// 7 days of hours less the last one in progress, a day to a request.
	if len(station) < StationHistoryDays*24-2 || len(hist.requests()) > maxStationRequests {
		t.Errorf("station rows %d over %d requests", len(station), len(hist.requests()))
	}
	if res.Written == 0 {
		t.Error("nothing filled")
	}
}

func TestFillNeverBeforeTheFirstStayNorOutsideAStay(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	day := 24 * time.Hour
	// Recorded from 3 days ago; frozen (the stay closed) from 2 days to 1
	// day ago; recorded again since. Nothing was stored in any of it.
	stayed := fillAt.Add(-3 * day)
	frozen, back := fillAt.Add(-2*day), fillAt.Add(-day)
	_, _ = store.InsertObservation(context.Background(), Reading{LocationID: s.LocationID, Source: SourceGLM, Kind: KindObserved,
		ObservedAt: stayed, Status: StatusOK})
	store.placements = []fakePlacement{
		{Placement: Placement{CameraID: 51, LocationID: s.LocationID, From: stayed}, To: &frozen},
		{Placement: Placement{CameraID: 51, LocationID: s.LocationID, From: back}},
	}
	if _, err := fillJob(store, past, hist, s).Fill(context.Background(), fillAt); err != nil {
		t.Fatal(err)
	}
	rows := append(filled(store, SourceBackfillModel), filled(store, PrefixBackfillNWS)...)
	if len(rows) == 0 {
		t.Fatal("nothing filled")
	}
	for _, r := range rows {
		if !r.ObservedAt.After(stayed) {
			t.Errorf("%s filled at %s, before the first stay", r.Source, r.ObservedAt)
		}
		if r.ObservedAt.After(frozen) && !r.ObservedAt.After(back) {
			t.Errorf("%s filled at %s, while the account was not recorded", r.Source, r.ObservedAt)
		}
	}

	// A location with no stay, or nothing ever recorded, is not filled.
	store2 := newFakeStore()
	res, err := fillJob(store2, past, hist, s).Fill(context.Background(), fillAt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Written != 0 || sourceOf(t, res, SourceBackfillModel).Note != FillNoteNotRecorded {
		t.Errorf("never recorded: %+v", res)
	}
}

func TestFillWithoutAKeyNeverAsksOpenMeteo(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	recordFrom(store, s, fillAt.Add(-48*time.Hour), fillAt.Add(-24*time.Hour))
	job := fillJob(store, past, hist, s)
	// What EffectiveSources leaves without a key: open-meteo is not in use,
	// even with a model fetcher set.
	sources, _ := EffectiveSources(DefaultSources, false, true)
	job.Sources, job.OpenMeteoKey = sources, false
	res, err := job.Fill(context.Background(), fillAt)
	if err != nil {
		t.Fatal(err)
	}
	if past.calls.Load() != 0 || len(filled(store, SourceBackfillModel)) != 0 {
		t.Fatalf("Open-Meteo was asked %d times without a key", past.calls.Load())
	}
	if m := sourceOf(t, res, SourceBackfillModel); m.Note != FillNoteNotInUse {
		t.Errorf("model source = %+v", m)
	}
	if len(filled(store, PrefixBackfillNWS)) == 0 {
		t.Error("the station was not filled")
	}

	// The client itself makes no request without a key.
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer srv.Close()
	_, err = (&OpenMeteo{BaseURL: srv.URL}).Past(context.Background(), []Point{{Lat: 29.95, Lng: -90.07}}, 3)
	if !errors.Is(err, ErrNoOpenMeteoKey) || asked.Load() != 0 {
		t.Fatalf("Past without a key: err %v, %d requests", err, asked.Load())
	}
}

func TestFillHonoursAPausedSourceAndWritesNothingOnFailure(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	recordFrom(store, s, fillAt.Add(-48*time.Hour), fillAt.Add(-24*time.Hour))
	job := fillJob(store, past, hist, s)
	job.paused = map[string]time.Time{SourceOpenMeteo: fillAt.Add(10 * time.Minute)}
	// A fill never starts while a source it would ask is paused.
	if _, err := job.Fill(context.Background(), fillAt); !errors.Is(err, ErrSourcePaused) || past.calls.Load() != 0 || len(hist.requests()) != 0 {
		t.Fatalf("fill while Open-Meteo is paused: %v, %d model, %d station requests", err, past.calls.Load(), len(hist.requests()))
	}
	// A 429 in the middle of a fill stops that source's requests there.
	job.paused = nil
	past.err = &UpstreamError{Reason: ReasonRateLimited}
	hist.err = &UpstreamError{Reason: ReasonRateLimited, RetryAfter: 5 * time.Minute}

	res, err := job.Fill(context.Background(), fillAt)
	if err != nil {
		t.Fatal(err)
	}
	// The 429 pauses the fill's own requests to that upstream, never the
	// live recorder's.
	if past.calls.Load() != 1 || !job.fillPausedAt(FillPauseModel, fillAt) || job.pausedAt(SourceOpenMeteo, fillAt) {
		t.Errorf("Open-Meteo asked %d times, fill paused %v, live paused %v", past.calls.Load(),
			job.fillPausedAt(FillPauseModel, fillAt), job.pausedAt(SourceOpenMeteo, fillAt))
	}
	if m := sourceOf(t, res, SourceBackfillModel); m.Note != ReasonRateLimited || m.Written != 0 || m.Missing == 0 {
		t.Errorf("model source = %+v", m)
	}
	// It stops the station's requests, and writes no row (no gap row under
	// a backfill source).
	if len(hist.requests()) != 1 || !job.fillPausedAt(FillPauseNWS, fillAt) || job.pausedAt(SourceNWS, fillAt) {
		t.Errorf("station requests %d, fill paused %v", len(hist.requests()), job.fillPausedAt(FillPauseNWS, fillAt))
	}
	if n := sourceOf(t, res, PrefixBackfillNWS+"KNEW"); n.Note != ReasonRateLimited || n.Written != 0 {
		t.Errorf("station source = %+v", n)
	}
	if len(filled(store, PrefixBackfill)) != 0 || res.Failed != 2 {
		t.Errorf("rows written on failure: %d, result %+v", len(filled(store, PrefixBackfill)), res)
	}

	// A 5xx: nothing written, the reason given, never the upstream's text.
	job.fillPaused = nil
	past.err, hist.err = &UpstreamError{Reason: ReasonUpstream5xx}, nil
	res, err = job.Fill(context.Background(), fillAt)
	if err != nil {
		t.Fatal(err)
	}
	if m := sourceOf(t, res, SourceBackfillModel); m.Note != ReasonUpstream5xx || len(filled(store, SourceBackfillModel)) != 0 {
		t.Errorf("model source = %+v", m)
	}
}

func TestFilledReadingsAreNeverPrimary(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	hole := span{fillAt.Add(-26 * time.Hour), fillAt.Add(-24 * time.Hour)}
	// The station kept recording through the hole; only the model missed it.
	recordFrom(store, s, fillAt.Add(-72*time.Hour), fillAt.Add(-time.Hour))
	store.mu.Lock()
	for k, r := range store.rows {
		if r.Source == SourceOpenMeteo && r.ObservedAt.After(hole.from) && !r.ObservedAt.After(hole.to) {
			delete(store.rows, k)
		}
	}
	store.mu.Unlock()
	if _, err := fillJob(store, past, hist, s).Fill(context.Background(), fillAt); err != nil {
		t.Fatal(err)
	}
	rows, alerts, _ := store.Stored(context.Background(), s.LocationID, fillAt.Add(-72*time.Hour), fillAt)
	photo := hole.from.Add(time.Hour)
	l := Link([]time.Time{photo}, Placements{Current: s.LocationID, Stays: []Stay{{LocationID: s.LocationID, From: fillAt.Add(-72 * time.Hour)}}}, rows, alerts)[0]
	if l.Primary == nil || l.Primary.Source != PrefixNWS+"KNEW" {
		t.Fatalf("primary = %+v, want the recorded station", l.Primary)
	}
	var sawFilled bool
	for _, r := range l.Readings {
		sawFilled = sawFilled || r.Source == SourceBackfillModel
	}
	if !sawFilled {
		t.Error("the filled-in model reading is not among the readings")
	}
}

func TestFillWorksOutClosedDaysAgain(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	// fillAt is 06:00 in Chicago on 2026-12-14; 2026-12-12 is closed, and so
	// is 12-13 (closed at 02:00 on the 14th). The hole is in 12-12.
	hole := span{time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC), time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)}
	recordFrom(store, s, fillAt.Add(-72*time.Hour), fillAt.Add(-time.Hour), hole)
	res, err := fillJob(store, past, hist, s).Fill(context.Background(), fillAt)
	if err != nil {
		t.Fatal(err)
	}
	row, ok := store.day(s.LocationID, "2026-12-12", SourceBackfillModel)
	if !ok || row.Samples != 8 {
		t.Fatalf("2026-12-12's filled-in model row = %+v (%v)", row, ok)
	}
	// Today is not over: it is not stored.
	if _, ok := store.day(s.LocationID, "2026-12-14", SourceBackfillModel); ok {
		t.Error("a day not over was stored")
	}
	if res.Days == 0 {
		t.Errorf("result = %+v", res)
	}
}

func TestBackfillOnlyARecordedLocation(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	// Recorded for a while, then nothing for the last 40 hours.
	recordFrom(store, s, fillAt.Add(-48*time.Hour), fillAt.Add(-40*time.Hour))
	job := fillJob(store, past, hist, s)
	// Location 6 is not among the recorded sites: no coordinates, no plan
	// that records, or frozen. It is refused, and nothing is asked.
	if _, err := job.Backfill(context.Background(), 6, fillAt.Add(-48*time.Hour), fillAt); !errors.Is(err, ErrNotRecorded) {
		t.Fatalf("err = %v, want ErrNotRecorded", err)
	}
	if past.calls.Load() != 0 || len(hist.requests()) != 0 {
		t.Fatal("a location not recorded was filled")
	}
	// The span is kept to: only the six hours asked for.
	from, to := fillAt.Add(-36*time.Hour), fillAt.Add(-30*time.Hour)
	res, err := job.Backfill(context.Background(), s.LocationID, from, to)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range filled(store, PrefixBackfill) {
		if !r.ObservedAt.After(from) || r.ObservedAt.After(to) {
			t.Errorf("%s filled at %s, outside the span", r.Source, r.ObservedAt)
		}
	}
	if res.Written != 6*4+6 {
		t.Errorf("written = %d, want %d", res.Written, 6*4+6)
	}
	// While a fill of the same location runs another is refused.
	job.claim([]int32{s.LocationID}, true)
	_, err = job.Backfill(context.Background(), s.LocationID, from, to)
	job.unclaim([]int32{s.LocationID})
	if !errors.Is(err, ErrFillRunning) {
		t.Errorf("err = %v, want ErrFillRunning", err)
	}
	// Nothing to fill from.
	if _, err := (&Job{ListSites: job.ListSites}).Backfill(context.Background(), s.LocationID, from, to); !errors.Is(err, ErrCannotFill) {
		t.Errorf("err = %v, want ErrCannotFill", err)
	}
}

func TestMissingSteps(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 14, h, m, 0, 0, time.UTC) }
	w := []span{{at(10, 7), at(11, 0)}}
	good := []time.Time{at(10, 30), at(10, 44)}
	got := missingSteps(w, StepModel, good)
	// 10:15 lies partly before the window; 10:30 and 10:45 have samples.
	want := []time.Time{at(11, 0)}
	if len(got) != len(want) || !got[0].Equal(want[0]) {
		t.Fatalf("missing = %v, want %v", got, want)
	}
	if got := missingSteps(w, StepStation, nil); len(got) != 0 {
		t.Fatalf("an hour that is not whole in the window: %v", got)
	}
}

func TestRecordedWindows(t *testing.T) {
	at := func(d int) time.Time { return fillAt.Add(time.Duration(d) * 24 * time.Hour) }
	to := at(-5)
	stays := []Stay{{From: at(-10), To: &to}, {From: at(-6)}, {From: at(-2)}}
	got := recordedWindows(stays, at(-8), at(-20), at(0), fillAt)
	if len(got) != 1 || !got[0].from.Equal(at(-8)) || !got[0].to.Equal(at(0)) {
		t.Fatalf("windows = %+v", got)
	}
	if got := recordedWindows(nil, at(-8), at(-20), at(0), fillAt); got != nil {
		t.Fatalf("no stays: %+v", got)
	}
}

// ── The clients, on the documented shapes ────────────────────────────

func TestOpenMeteoPastReadsTheFifteenMinuteSeries(t *testing.T) {
	var asked url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query()
		_, _ = w.Write(payload(t, "openmeteo_past.json"))
	}))
	defer srv.Close()
	all, err := (&OpenMeteo{BaseURL: srv.URL, APIKey: "k"}).Past(context.Background(), []Point{{Lat: 29.95, Lng: -90.07}}, 3)
	if err != nil || len(all) != 1 {
		t.Fatal(err, len(all))
	}
	got := all[0]
	if asked.Get("past_days") != "3" || asked.Get("forecast_days") != "1" || asked.Get("apikey") != "k" ||
		len(strings.Split(asked.Get("minutely_15"), ",")) != 9 || asked.Get("current") != "" || asked.Get("timeformat") != "unixtime" {
		t.Errorf("query = %v", asked)
	}
	if len(got) != 4 || !got[3].ObservedAt.Equal(tickAt) || got[0].IntervalS != 900 {
		t.Fatalf("readings = %+v", got)
	}
	if got[1].TempF != nil || !near(got[0].TempF, 61.2) || !near(got[0].VisibilityMi, 10) || got[2].VisibilityMi != nil ||
		got[2].WeatherCode == nil || *got[2].WeatherCode != 61 || !near(got[2].PrecipIn, 0.05) || got[0].CloudCoverPct != nil {
		t.Errorf("values = %+v %+v %+v", got[0], got[1], got[2])
	}
	if _, err := (&OpenMeteo{BaseURL: srv.URL, APIKey: "k"}).Past(context.Background(), []Point{{}}, ModelPastDays+1); err == nil {
		t.Error("past_days over 92 was asked for")
	}
}

func TestNWSHistoryReadsTheObservationList(t *testing.T) {
	var asked *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r
		_, _ = w.Write(payload(t, "nws_history.json"))
	}))
	defer srv.Close()
	c := &NWS{BaseURL: srv.URL}
	start, end := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC), time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC)
	got, full, err := c.History(context.Background(), "KNEW", start, end)
	if err != nil {
		t.Fatal(err)
	}
	q := asked.URL.Query()
	if asked.URL.Path != "/stations/KNEW/observations" || q.Get("start") != "2026-12-14T01:00:00Z" || q.Get("end") != "2026-12-14T03:00:00Z" ||
		q.Get("limit") != "500" || !strings.HasPrefix(asked.Header.Get("User-Agent"), "NationCam weather recorder") {
		t.Errorf("request = %s %v", asked.URL, asked.Header)
	}
	if full || len(got) != 3 || !got[0].ObservedAt.Equal(time.Date(2026, 12, 14, 1, 53, 0, 0, time.UTC)) || !got[2].ObservedAt.Equal(end.Add(-7*time.Minute)) {
		t.Fatalf("observations = %+v", got)
	}
	last := got[2]
	if !near(last.TempF, 60.98) || !near(last.WindMph, 11.41) || !near(last.GustMph, 20.8) || !near(last.PrecipIn, 0.1) ||
		!near(last.VisibilityMi, 5.0) || !last.HasCoords || last.Lat != 30.05 {
		t.Errorf("last = %+v", last)
	}
	if got[1].PrecipIn != nil {
		t.Error("a special with no hourly precipitation was given one")
	}
	// A bad station id or a span longer than a request covers asks nothing.
	asked = nil
	if _, _, err := c.History(context.Background(), "../x", start, end); err == nil || asked != nil {
		t.Error("a bad station id was asked for")
	}
	if _, _, err := c.History(context.Background(), "KNEW", start, start.Add(StationHistoryChunk+time.Hour)); err == nil || asked != nil {
		t.Error("a span over a day was asked for")
	}
}
