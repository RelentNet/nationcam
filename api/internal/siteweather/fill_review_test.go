package siteweather

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// countingModel is a live model upstream that counts its calls and answers
// one reading per point.
type countingModel struct{ calls atomic.Int32 }

func (m *countingModel) Current(_ context.Context, pts []Point) ([]ModelReading, error) {
	m.calls.Add(1)
	out := make([]ModelReading, len(pts))
	for i := range out {
		out[i] = ModelReading{ObservedAt: fillAt, IntervalS: 900, TempF: f64(55)}
	}
	return out, nil
}

// A fill must never cost a live reading: a 429 to a fill pauses only the
// fill's own further requests to that upstream (for what Retry-After asked),
// never the live recorder, which keeps asking and recording through it.
func TestAFillsRateLimitNeverPausesTheLiveRecorder(t *testing.T) {
	ctx := context.Background()
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	recordFrom(store, s, fillAt.Add(-48*time.Hour), fillAt.Add(-24*time.Hour))
	job := fillJob(store, past, hist, s)
	live := &countingModel{}
	feed := &stationFeed{obs: StationObs{StationID: "KNEW", ObservedAt: fillAt.Add(-10 * time.Minute), TempF: f64(54)}}
	job.Model, job.Stations = live, feed
	past.err = &UpstreamError{Reason: ReasonRateLimited, RetryAfter: 5 * time.Minute}
	hist.err = &UpstreamError{Reason: ReasonRateLimited, RetryAfter: 5 * time.Minute}

	res, err := job.Backfill(ctx, s.LocationID, fillAt.Add(-48*time.Hour), fillAt.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(filled(store, PrefixBackfill)) != 0 || res.Written != 0 || len(hist.requests()) != 1 || past.calls.Load() != 1 {
		t.Fatalf("a rate-limited fill: %+v, %d station requests, %d model requests", res, len(hist.requests()), past.calls.Load())
	}
	if job.pausedAt(SourceOpenMeteo, fillAt) || job.pausedAt(SourceNWS, fillAt) {
		t.Fatal("a fill's 429 paused the live recorder")
	}

	// The live pass right after: it asks both upstreams and records.
	job.Tick(ctx, fillAt.Add(time.Minute))
	if live.calls.Load() != 1 {
		t.Errorf("the live model was asked %d times, want 1", live.calls.Load())
	}
	for _, src := range []string{SourceOpenMeteo, PrefixNWS + s.StationID} {
		for _, r := range store.of(src) {
			if r.ObservedAt.After(fillAt.Add(-time.Hour)) && r.Status != StatusOK {
				t.Errorf("%s at %v = %+v, want a reading", src, r.ObservedAt, r)
			}
		}
	}
	if r, ok := store.rows[keyOf(s.LocationID, PrefixNWS+"KNEW", fillAt.Add(-10*time.Minute))]; !ok || r.Status != StatusOK {
		t.Errorf("the live station reading = %+v (%v)", r, ok)
	}

	// Another fill inside the fill's own pause: it asks neither upstream,
	// says why, and is not done.
	past.err, hist.err = nil, nil
	res, err = job.Backfill(ctx, s.LocationID, fillAt.Add(-48*time.Hour), fillAt.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(hist.requests()) != 1 || past.calls.Load() != 1 || res.Done {
		t.Errorf("a fill inside its pause asked: %d station, %d model requests, %+v", len(hist.requests()), past.calls.Load(), res)
	}
	if m := sourceOf(t, res, SourceBackfillModel); m.Note != FillNotePaused {
		t.Errorf("model source = %+v", m)
	}

	// After what Retry-After asked, it runs.
	job.Now = func() time.Time { return fillAt.Add(6 * time.Minute) }
	if res, err := job.Fill(ctx, fillAt.Add(6*time.Minute)); err != nil || res.Written == 0 || !res.Done {
		t.Errorf("after the pause: %+v, %v", res, err)
	}
}

// The other way round stays: no fill starts while the live recorder has a
// source paused.
func TestNoFillStartsWhileTheLiveRecorderIsPaused(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	recordFrom(store, s, fillAt.Add(-48*time.Hour), fillAt.Add(-24*time.Hour))
	job := fillJob(store, past, hist, s)
	job.failedCall(SourceNWS, fillAt, &UpstreamError{Reason: ReasonRateLimited})
	if _, err := job.Backfill(context.Background(), s.LocationID, fillAt.Add(-48*time.Hour), fillAt); !errors.Is(err, ErrSourcePaused) {
		t.Fatalf("err = %v, want ErrSourcePaused", err)
	}
	if past.calls.Load() != 0 || len(hist.requests()) != 0 {
		t.Fatal("a fill asked while the live recorder was paused")
	}
}

// Lower priority: no fill request starts while a live pass runs; one in
// flight when a pass starts is cancelled and asked again after it.
func TestFillRequestsGiveWayToTheLivePass(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	recordFrom(store, s, fillAt.Add(-48*time.Hour), fillAt.Add(-time.Hour), span{fillAt.Add(-30 * time.Hour), fillAt.Add(-28 * time.Hour)})
	job := fillJob(store, past, hist, s)
	job.Sources = []string{SourceNWS}

	// A pass is running: the fill waits.
	job.beginPass()
	done := make(chan FillResult, 1)
	go func() {
		res, _ := job.Backfill(context.Background(), s.LocationID, fillAt.Add(-48*time.Hour), fillAt)
		done <- res
	}()
	time.Sleep(50 * time.Millisecond)
	if n := len(hist.requests()); n != 0 {
		t.Fatalf("%d fill requests during a live pass", n)
	}
	job.endPass()
	res := <-done
	if res.Written != 2 || res.Failed != 0 {
		t.Fatalf("after the pass: %+v", res)
	}

	// A request in flight when a pass starts is cancelled, then asked again.
	store2 := newFakeStore()
	recordFrom(store2, s, fillAt.Add(-48*time.Hour), fillAt.Add(-time.Hour), span{fillAt.Add(-30 * time.Hour), fillAt.Add(-28 * time.Hour)})
	hist2 := &fakeHistory{block: true, release: make(chan struct{}), started: make(chan struct{}, 4)}
	job2 := fillJob(store2, past, hist2, s)
	job2.Sources = []string{SourceNWS}
	go func() {
		res, _ := job2.Backfill(context.Background(), s.LocationID, fillAt.Add(-48*time.Hour), fillAt)
		done <- res
	}()
	<-hist2.started
	job2.beginPass() // cancels the request in flight
	time.Sleep(20 * time.Millisecond)
	close(hist2.release)
	select {
	case <-hist2.started:
		t.Fatal("a fill request started during the pass")
	case <-time.After(30 * time.Millisecond):
	}
	job2.endPass()
	res = <-done
	if res.Written != 2 || res.Failed != 0 || res.Requests != 1 {
		t.Fatalf("after the pass: %+v", res)
	}
}

// At most one fill request in flight per upstream, whatever number of fills
// run at once.
func TestOneFillRequestInFlightPerUpstream(t *testing.T) {
	store := newFakeStore()
	past := &fakePast{delay: 15 * time.Millisecond}
	hist := &fakeHistory{delay: 15 * time.Millisecond}
	var sites []Site
	for i := int32(0); i < 4; i++ {
		s := fillSite()
		s.LocationID, s.Cameras = 20+i, []int32{60 + i}
		s.StationID = []string{"KNEW", "KMSY", "KASD", "KHDC"}[i]
		recordFrom(store, s, fillAt.Add(-48*time.Hour), fillAt.Add(-time.Hour), span{fillAt.Add(-30 * time.Hour), fillAt.Add(-28 * time.Hour)})
		sites = append(sites, s)
	}
	job := fillJob(store, past, hist, sites...)
	var wg sync.WaitGroup
	for _, s := range sites {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := job.Backfill(context.Background(), s.LocationID, fillAt.Add(-48*time.Hour), fillAt); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if past.maxIn.Load() != 1 || hist.maxIn.Load() != 1 {
		t.Errorf("in flight at once: %d model, %d station", past.maxIn.Load(), hist.maxIn.Load())
	}
	if len(hist.requests()) != 4 || past.calls.Load() != 4 {
		t.Errorf("requests: %d station, %d model", len(hist.requests()), past.calls.Load())
	}
}

// A step answered with every value null is no reading: it is not stored,
// counts as unanswered, and is asked for again by the next fill.
func TestFillNeverStoresAStepWithNoValue(t *testing.T) {
	store := newFakeStore()
	hole := span{fillAt.Add(-26 * time.Hour), fillAt.Add(-24 * time.Hour)}
	past := &fakePast{nulls: map[int64]bool{}}
	hist := &fakeHistory{nulls: map[int64]bool{}}
	for t := hole.from.Add(StepModel); !t.After(hole.to); t = t.Add(StepModel) {
		past.nulls[t.Unix()] = true
	}
	for t := hole.from.Truncate(time.Hour).Add(53 * time.Minute); !t.After(hole.to); t = t.Add(time.Hour) {
		hist.nulls[t.Unix()] = true
	}
	s := fillSite()
	recordFrom(store, s, fillAt.Add(-72*time.Hour), fillAt.Add(-time.Hour), hole)
	job := fillJob(store, past, hist, s)
	res, err := job.Fill(context.Background(), fillAt)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range filled(store, PrefixBackfill) {
		if r.ObservedAt.After(hole.from) && !r.ObservedAt.After(hole.to) {
			t.Errorf("%s at %s stored with no value: %+v", r.Source, r.ObservedAt, r)
		}
	}
	if m := sourceOf(t, res, SourceBackfillModel); m.Missing != 10 || m.Written != 2 || m.Note != FillNoteUnanswered {
		t.Errorf("model source = %+v", m)
	}
	if n := sourceOf(t, res, PrefixBackfillNWS+"KNEW"); n.Missing != 2 || n.Written != 0 || n.Note != FillNoteUnanswered {
		t.Errorf("station source = %+v", n)
	}
	// Still missing: the next fill asks again.
	again, _ := job.Fill(context.Background(), fillAt)
	if again.Requests != 2 {
		t.Errorf("second fill = %+v, want both asked again", again)
	}

	// The clients leave such steps out too.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/forecast" {
			_, _ = w.Write([]byte(`[{"timezone":"America/Chicago","minutely_15_units":{"visibility":"ft"},"minutely_15":{"time":[1797215400,1797216300],
"temperature_2m":[61,null],"apparent_temperature":[60,null],"relative_humidity_2m":[88,null],"weather_code":[3,null],"wind_speed_10m":[7,null],
"wind_gusts_10m":[15,null],"wind_direction_10m":[170,null],"precipitation":[0,null],"visibility":[52800,null]}},
{"timezone":"America/Chicago","minutely_15_units":{"visibility":"ft"},"minutely_15":{"time":[1797215400],"temperature_2m":[null],"apparent_temperature":[null],
"relative_humidity_2m":[null],"weather_code":[null],"wind_speed_10m":[null],"wind_gusts_10m":[null],"wind_direction_10m":[null],"precipitation":[null],"visibility":[null]}}]`))
			return
		}
		body := map[string]any{"features": []any{
			map[string]any{"properties": map[string]any{"timestamp": "2026-12-14T01:53:00+00:00", "temperature": map[string]any{"value": 15.6, "unitCode": "wmoUnit:degC"}}},
			map[string]any{"properties": map[string]any{"timestamp": "2026-12-14T02:53:00+00:00", "temperature": map[string]any{"value": nil, "unitCode": "wmoUnit:degC"}}},
		}}
		_ = json.NewEncoder(w).Encode(body)
	}))
	defer srv.Close()
	series, err := (&OpenMeteo{BaseURL: srv.URL, APIKey: "k"}).Past(context.Background(), []Point{{Lat: 1, Lng: 2}, {Lat: 3, Lng: 4}}, 2)
	if err != nil || len(series) != 2 || len(series[0]) != 1 || len(series[1]) != 0 {
		t.Errorf("past = %+v, %v", series, err)
	}
	obs, _, err := (&NWS{BaseURL: srv.URL}).History(context.Background(), "KNEW", time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC), time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC))
	if err != nil || len(obs) != 1 {
		t.Errorf("history = %+v, %v", obs, err)
	}
}

// What was fetched is stored, and its days closed again, even when the
// caller goes away (a staff request dropped, a deploy) in the middle.
func TestAFillFinishesWhatItFetchedWhenTheCallerGoesAway(t *testing.T) {
	store, hist := newFakeStore(), &fakeHistory{}
	s := fillSite()
	// A hole on 2026-12-12 (Chicago), a closed day.
	hole := span{time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC), time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)}
	recordFrom(store, s, fillAt.Add(-72*time.Hour), fillAt.Add(-time.Hour), hole)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	past := &fakePast{after: cancel}
	job := fillJob(store, past, hist, s)
	job.Sources = []string{SourceOpenMeteo}
	if _, err := job.Backfill(ctx, s.LocationID, fillAt.Add(-72*time.Hour), fillAt); err != nil {
		t.Fatal(err)
	}
	// The hole's 8 steps and the two before the last 30 minutes.
	if n := len(filled(store, SourceBackfillModel)); n != 10 {
		t.Fatalf("model rows stored = %d, want 10", n)
	}
	if row, ok := store.day(s.LocationID, "2026-12-12", SourceBackfillModel); !ok || row.Samples != 8 {
		t.Errorf("2026-12-12's filled-in row = %+v (%v)", row, ok)
	}
}

// A fill cut off before it worked out its days leaves rows newer than their
// day's summary; a later fill of the same range works those days out again,
// however old, even with nothing left to fetch.
func TestALaterFillClosesTheDaysAnInterruptedFillLeft(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	day := "2026-11-24" // 20 days back: past the day-close pass's 7
	tz, _ := time.LoadLocation(s.Timezone)
	from, to, _ := DayBounds(day, tz)
	hole := span{from.Add(10 * time.Hour), from.Add(12 * time.Hour)}
	recordFrom(store, s, fillAt.Add(-30*24*time.Hour), fillAt.Add(-time.Hour), hole)
	// The day was closed with the hole in it.
	rows, alerts, _ := store.Stored(context.Background(), s.LocationID, from, to)
	if err := store.WriteDay(context.Background(), s.LocationID, Summarise(rows, alerts, day, tz)); err != nil {
		t.Fatal(err)
	}
	// An earlier fill stored the hole's model steps, then was cut off.
	for t := hole.from.Add(StepModel); !t.After(hole.to); t = t.Add(StepModel) {
		_, _ = store.InsertObservation(context.Background(), Reading{LocationID: s.LocationID, AccountID: s.AccountID,
			Source: SourceBackfillModel, Kind: KindModel, ObservedAt: t, Status: StatusOK, Backfilled: true, TempF: f64(50)})
	}
	job := fillJob(store, past, hist, s)
	job.Sources = []string{SourceOpenMeteo}
	res, err := job.Backfill(context.Background(), s.LocationID, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 0 || res.Written != 0 {
		t.Errorf("nothing was missing, yet %+v", res)
	}
	if row, ok := store.day(s.LocationID, day, SourceBackfillModel); !ok || row.Samples != 8 || res.Days == 0 {
		t.Errorf("%s's filled-in row = %+v (%v), days %d", day, row, ok, res.Days)
	}
}

// One history request per station, shared by its locations; one model
// request for a batch of locations.
func TestAStationIsReadOnceAndLocationsAreBatched(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	hole := span{fillAt.Add(-26 * time.Hour), fillAt.Add(-24 * time.Hour)}
	var sites []Site
	for i := int32(0); i < 3; i++ {
		s := fillSite()
		s.LocationID, s.Cameras = 30+i, []int32{70 + i}
		s.Lat += float64(i) / 100
		recordFrom(store, s, fillAt.Add(-72*time.Hour), fillAt.Add(-time.Hour), hole)
		sites = append(sites, s)
	}
	res, err := fillJob(store, past, hist, sites...).Fill(context.Background(), fillAt)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist.requests()) != 1 || past.calls.Load() != 1 || len(past.points) != 1 || past.points[0] != 3 {
		t.Errorf("requests: %d station, %d model (points %v)", len(hist.requests()), past.calls.Load(), past.points)
	}
	if n := len(filled(store, PrefixBackfillNWS+"KNEW")); n != 6 || res.Written != 6+30 {
		t.Errorf("station rows %d, result %+v", n, res)
	}
}

func TestModelBatches(t *testing.T) {
	repeat := func(n, d int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = d
		}
		return out
	}
	sizes := func(b [][]int) []int {
		var out []int
		for _, x := range b {
			out = append(out, len(x))
		}
		return out
	}
	for _, c := range []struct {
		days []int
		want []int
	}{
		{repeat(120, 2), []int{50, 50, 20}},         // a short outage: OpenMeteoBatch to a request
		{repeat(9, ModelPastDays), []int{4, 4, 1}},  // the whole record: 400 location-days
		{append(repeat(3, 2), 92, 92), []int{4, 1}}, // a long one joins while 4 × 93 fits
		{repeat(60, 7), []int{50, 10}},              // a week: 8 days × 50 = 400
		{repeat(60, 8), []int{44, 16}},              // 9 × 44 = 396
	} {
		got := sizes(modelBatches(c.days))
		if len(got) != len(c.want) {
			t.Errorf("batches of %v = %v, want %v", c.days[:1], got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("batches of %d × %d days = %v, want %v", len(c.days), c.days[0], got, c.want)
				break
			}
		}
	}
}

// The fill after boot cut off by its cap says what is left, and the fill
// after the next pass goes on until it is done.
func TestABootFillCutShortGoesOnAfterTheNextPass(t *testing.T) {
	store := newFakeStore()
	past := &fakePast{block: true, release: make(chan struct{})}
	hist := &fakeHistory{}
	s := fillSite()
	recordFrom(store, s, fillAt.Add(-72*time.Hour), fillAt.Add(-time.Hour), span{fillAt.Add(-26 * time.Hour), fillAt.Add(-24 * time.Hour)})
	job := fillJob(store, past, hist, s)
	job.FillCap = 50 * time.Millisecond
	job.setFillPending(true)
	job.bootFill(context.Background())
	job.mu.Lock()
	pending := job.fillPending
	job.mu.Unlock()
	if !pending || len(filled(store, SourceBackfillModel)) != 0 {
		t.Fatalf("a fill cut short: pending %v", pending)
	}
	// The next pass: the model answers now.
	close(past.release)
	job.FillCap = 0
	job.bootFill(context.Background())
	job.mu.Lock()
	pending = job.fillPending
	job.mu.Unlock()
	if pending || len(filled(store, SourceBackfillModel)) != 10 {
		t.Errorf("after the next pass: pending %v, %d model rows", pending, len(filled(store, SourceBackfillModel)))
	}
}

// Two servers booting together fill once: the other holds the lock.
func TestTwoServersFillOnce(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	recordFrom(store, s, fillAt.Add(-72*time.Hour), fillAt.Add(-time.Hour), span{fillAt.Add(-26 * time.Hour), fillAt.Add(-24 * time.Hour)})
	store.fillLockHeld = true
	job := fillJob(store, past, hist, s)
	if _, err := job.Fill(context.Background(), fillAt); !errors.Is(err, ErrFillRunning) {
		t.Fatalf("err = %v, want ErrFillRunning", err)
	}
	if past.calls.Load() != 0 || len(hist.requests()) != 0 {
		t.Fatal("asked while another server fills")
	}
	// A staff fill does not need the lock.
	if res, err := job.Backfill(context.Background(), s.LocationID, fillAt.Add(-48*time.Hour), fillAt); err != nil || res.Written == 0 {
		t.Errorf("staff fill: %+v, %v", res, err)
	}
	store.fillLockHeld = false
	if _, err := job.Fill(context.Background(), fillAt); err != nil {
		t.Fatal(err)
	}
	if store.fillLocked {
		t.Error("the lock was not given back")
	}
}

// A staff fill is refused only while a fill of the same location runs.
func TestAStaffFillIsRefusedOnlyForTheSameLocation(t *testing.T) {
	store, past := newFakeStore(), &fakePast{}
	hist := &fakeHistory{block: true, release: make(chan struct{}), started: make(chan struct{}, 8)}
	a, b := fillSite(), fillSite()
	b.LocationID, b.Cameras, b.StationID = 6, []int32{52}, "KMSY"
	for _, s := range []Site{a, b} {
		recordFrom(store, s, fillAt.Add(-72*time.Hour), fillAt.Add(-time.Hour), span{fillAt.Add(-26 * time.Hour), fillAt.Add(-24 * time.Hour)})
	}
	job := fillJob(store, past, hist, a, b)
	job.Sources = []string{SourceNWS}
	done := make(chan error, 1)
	go func() {
		_, err := job.Backfill(context.Background(), a.LocationID, fillAt.Add(-48*time.Hour), fillAt)
		done <- err
	}()
	<-hist.started // the fill of a is asking
	if _, err := job.Backfill(context.Background(), a.LocationID, fillAt.Add(-48*time.Hour), fillAt); !errors.Is(err, ErrFillRunning) {
		t.Errorf("the same location: %v, want ErrFillRunning", err)
	}
	other := make(chan error, 1)
	go func() {
		_, err := job.Backfill(context.Background(), b.LocationID, fillAt.Add(-48*time.Hour), fillAt)
		other <- err
	}()
	close(hist.release)
	if err := <-other; err != nil {
		t.Errorf("another location: %v", err)
	}
	if err := <-done; err != nil {
		t.Error(err)
	}
}

// An answer that does not keep to what was asked (a time off the 15-minute
// grid or outside the days asked for; an observation outside the span) is
// discarded whole: nothing of it is written.
func TestAnAnswerOutsideWhatWasAskedIsDiscarded(t *testing.T) {
	for _, c := range []struct {
		name  string
		past  *fakePast
		hist  *fakeHistory
		model bool
	}{
		{"model, a year back", &fakePast{extra: []ModelReading{{ObservedAt: fillAt.Add(-365 * 24 * time.Hour), TempF: f64(1)}}}, &fakeHistory{}, true},
		{"model, off the grid", &fakePast{extra: []ModelReading{{ObservedAt: fillAt.Add(-25*time.Hour + 7*time.Minute), TempF: f64(1)}}}, &fakeHistory{}, true},
		{"station, outside the span", &fakePast{}, &fakeHistory{extra: []StationObs{{StationID: "KNEW", ObservedAt: fillAt.Add(-5 * 24 * time.Hour), TempF: f64(1)}}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := newFakeStore()
			s := fillSite()
			recordFrom(store, s, fillAt.Add(-72*time.Hour), fillAt.Add(-time.Hour), span{fillAt.Add(-26 * time.Hour), fillAt.Add(-24 * time.Hour)})
			res, err := fillJob(store, c.past, c.hist, s).Fill(context.Background(), fillAt)
			if err != nil {
				t.Fatal(err)
			}
			src, other := SourceBackfillModel, PrefixBackfillNWS+"KNEW"
			if !c.model {
				src, other = other, src
			}
			if n := len(filled(store, src)); n != 0 {
				t.Errorf("%d rows written from a discarded answer", n)
			}
			if got := sourceOf(t, res, src); got.Note != ReasonBadResponse {
				t.Errorf("%s = %+v", src, got)
			}
			if len(filled(store, other)) == 0 {
				t.Errorf("the other source was not filled")
			}
		})
	}
}

// A filled-in row takes the owner of its time: the account of the recorded
// row nearest it at the location, not today's.
func TestFilledRowsTakeTheOwnerOfTheirTime(t *testing.T) {
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	then, now := int32(3), int32(7)
	s.AccountID = &then
	hole := span{fillAt.Add(-30 * time.Hour), fillAt.Add(-26 * time.Hour)}
	// Recorded under account 3 until the hole, under 7 after it.
	recordFrom(store, s, fillAt.Add(-72*time.Hour), hole.from)
	s.AccountID = &now
	recordFrom(store, s, hole.to, fillAt.Add(-time.Hour))
	if _, err := fillJob(store, past, hist, s).Fill(context.Background(), fillAt); err != nil {
		t.Fatal(err)
	}
	mid := hole.from.Add(hole.to.Sub(hole.from) / 2)
	rows := filled(store, PrefixBackfill)
	if len(rows) == 0 {
		t.Fatal("nothing filled")
	}
	for _, r := range rows {
		if !r.ObservedAt.After(hole.from) || r.ObservedAt.After(hole.to) {
			continue
		}
		// The rows nearer one side than the other by more than an hour.
		if d := r.ObservedAt.Sub(mid); d > -time.Hour && d < time.Hour {
			continue
		}
		want := now
		if r.ObservedAt.Before(mid) {
			want = then
		}
		if r.AccountID == nil || *r.AccountID != want {
			t.Errorf("%s at %s stored under %v, want %d", r.Source, r.ObservedAt, r.AccountID, want)
		}
	}
}
