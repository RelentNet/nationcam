package siteweather

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// countingModel is a live model upstream that counts its calls.
type countingModel struct{ calls atomic.Int32 }

func (m *countingModel) Current(_ context.Context, pts []Point) ([]ModelReading, error) {
	m.calls.Add(1)
	return nil, errors.New("must not be asked while paused")
}

// 9. A 429 during a gap fill pauses that source for the live recorder too
// (politeness), and the live recorder then writes its normal "rate limited"
// gap rows without asking; a fill never starts while a source is paused,
// and runs again once the pause is over.
func TestAFillsRateLimitPausesTheRecorderPolitely(t *testing.T) {
	ctx := context.Background()
	store, past, hist := newFakeStore(), &fakePast{}, &fakeHistory{}
	s := fillSite()
	recordFrom(store, s, fillAt.Add(-48*time.Hour), fillAt.Add(-24*time.Hour))
	job := fillJob(store, past, hist, s)
	live, feed := &countingModel{}, &stationFeed{}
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

	// The live pass inside the pause: gap rows, no request.
	job.Tick(ctx, fillAt.Add(time.Minute))
	if live.calls.Load() != 0 || feed.lookups != 0 {
		t.Errorf("the live recorder asked a paused source: %d model, %d station", live.calls.Load(), feed.lookups)
	}
	for _, src := range []string{SourceOpenMeteo, PrefixNWS + s.StationID} {
		r, ok := store.rows[keyOf(s.LocationID, src, fillAt)]
		if !ok || r.Status != StatusFailed || r.Error != ReasonRateLimited {
			t.Errorf("%s at %v = %+v (%v), want a rate limited gap row", src, fillAt, r, ok)
		}
	}

	// A fill while paused never starts: no request, nothing written.
	past.err, hist.err = nil, nil
	if _, err := job.Fill(ctx, fillAt.Add(2*time.Minute)); !errors.Is(err, ErrSourcePaused) {
		t.Errorf("boot fill while paused: %v", err)
	}
	if _, err := job.Backfill(ctx, s.LocationID, fillAt.Add(-48*time.Hour), fillAt.Add(-time.Hour)); !errors.Is(err, ErrSourcePaused) {
		t.Errorf("staff fill while paused: %v", err)
	}
	if len(hist.requests()) != 1 || past.calls.Load() != 1 || len(filled(store, PrefixBackfill)) != 0 {
		t.Errorf("a paused fill asked: %d station, %d model requests", len(hist.requests()), past.calls.Load())
	}

	// After the pause it runs.
	job.Now = func() time.Time { return fillAt.Add(6 * time.Minute) }
	if res, err := job.Fill(ctx, fillAt.Add(6*time.Minute)); err != nil || res.Written == 0 {
		t.Errorf("after the pause: %+v, %v", res, err)
	}
}
