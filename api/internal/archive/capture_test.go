package archive

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

// fakeClock is a clock the test moves by hand.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func utc(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestDue(t *testing.T) {
	for _, tc := range []struct {
		at       string
		interval int
		want     bool
	}{
		{"2026-09-26T17:00:00Z", 1, true},
		{"2026-09-26T17:01:00Z", 1, true},
		{"2026-09-26T17:59:00Z", 1, true},
		{"2026-09-26T17:00:00Z", 5, true},
		{"2026-09-26T17:05:00Z", 5, true},
		{"2026-09-26T17:55:00Z", 5, true},
		{"2026-09-26T17:01:00Z", 5, false},
		{"2026-09-26T17:04:00Z", 5, false},
		{"2026-09-26T17:06:00Z", 5, false},
		{"2026-09-26T17:00:00Z", 15, true},
		{"2026-09-26T17:45:00Z", 15, true},
		{"2026-09-26T17:05:00Z", 15, false},
		{"2026-09-26T17:00:00Z", 0, false},
		{"2026-09-26T17:00:00Z", -5, false},
	} {
		if got := Due(utc(tc.at), tc.interval); got != tc.want {
			t.Errorf("Due(%s, %d) = %v, want %v", tc.at, tc.interval, got, tc.want)
		}
	}
	// A 5-minute camera is due 288 times a day and a 1-minute one 1,440,
	// always on a minute whose file name ends in 0 or 5.
	day := utc("2026-09-26T05:00:00Z") // midnight in Chicago
	n1, n5 := 0, 0
	for m := range 1440 {
		tick := day.Add(time.Duration(m) * time.Minute)
		if Due(tick, 1) {
			n1++
		}
		if Due(tick, 5) {
			n5++
			if name := tick.In(Location).Format(FileLayout); name[3] != '0' && name[3] != '5' {
				t.Errorf("5-minute camera due at %s", name)
			}
		}
	}
	if n1 != 1440 || n5 != 288 {
		t.Errorf("due %d and %d times a day, want 1440 and 288", n1, n5)
	}
}

// legacyCaptureAll is CaptureAll exactly as it was before capture intervals
// (DAN-208): one still per source, filed under `at`.
func legacyCaptureAll(j *Job, ctx context.Context, at time.Time) {
	sources, err := j.ListSources(ctx)
	if err != nil {
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, s := range sources {
		wg.Add(1)
		go func(s Source) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			jpeg, err := j.Capture(cctx, s)
			if err != nil {
				return
			}
			_, _ = j.Store.Write(Key{VideoID: s.VideoID}, at, jpeg)
		}(s)
	}
	wg.Wait()
}

// contents reads every file of a tree, by slash path.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, f := range tree(t, dir) {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		out[f] = string(b)
	}
	return out
}

// For cameras at 15 minutes the standard lane writes exactly what the job
// wrote before intervals existed: the same files, with the same bytes, at
// the same times, whether their interval is given as 15 or not given at all.
// Fast cameras in the same list are not its business.
func TestStandardLaneUnchangedFor15MinuteSources(t *testing.T) {
	standard := []Source{
		{VideoID: 1, Src: "ok"}, // as main.go built it before DAN-208
		{VideoID: 2, Src: "fail", IntervalMinutes: 15},
		{VideoID: 3, Src: "skip", IntervalMinutes: 15},
		{VideoID: 4, Src: "ok", IntervalMinutes: 15},
		{VideoID: 5, Src: "ok", IntervalMinutes: 60}, // not a value this build knows
	}
	capture := func(_ context.Context, s Source) ([]byte, error) {
		switch s.Src {
		case "fail":
			return nil, errors.New("boom")
		case "skip":
			return nil, ErrSkip
		}
		return fmt.Appendf(nil, "jpeg of %d", s.VideoID), nil
	}
	// A day of quarter hours, across midnight in Chicago.
	var ticks []time.Time
	for tick := utc("2026-09-26T00:00:00Z"); tick.Before(utc("2026-09-27T00:00:00Z")); tick = tick.Add(15 * time.Minute) {
		ticks = append(ticks, tick)
	}

	oldDir, newDir := t.TempDir(), t.TempDir()
	old := &Job{Store: &Store{Dir: oldDir}, Capture: capture,
		ListSources: func(context.Context) ([]Source, error) { return standard, nil }}
	withFast := append([]Source{{VideoID: 8, Src: "ok", IntervalMinutes: 1}, {VideoID: 9, Src: "ok", IntervalMinutes: 5}}, standard...)
	now := &Job{Store: &Store{Dir: newDir}, Capture: capture,
		ListSources: func(context.Context) ([]Source, error) { return withFast, nil }}
	for _, tick := range ticks {
		// The standard loop's own schedule is NextTick, as it always was.
		if got := NextTick(tick.Add(-time.Second), 15*time.Minute); !got.Equal(tick) {
			t.Fatalf("NextTick before %s = %s", tick, got)
		}
		legacyCaptureAll(old, context.Background(), tick)
		now.CaptureAll(context.Background(), tick)
	}

	want, got := contents(t, oldDir), contents(t, newDir)
	if len(want) != 3*96 {
		t.Fatalf("the legacy job wrote %d files, want %d", len(want), 3*96)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("standard lane wrote %d files, the job before intervals wrote %d; the trees differ", len(got), len(want))
	}
	for f := range got {
		if m := f[len(f)-6 : len(f)-4]; m != "00" && m != "15" && m != "30" && m != "45" {
			t.Fatalf("standard lane wrote %s, off the quarter hour", f)
		}
	}
	// And the standard lane never drops a capture as late.
	for _, c := range now.Stats.Snapshot().Cameras {
		if c.Late != 0 {
			t.Errorf("camera %d: late = %d in the standard lane", c.CameraID, c.Late)
		}
	}
}

// The fast lane captures the 1-minute sources every minute and the 5-minute
// ones on :00/:05/..., files them under the tick's own minute, and leaves the
// 15-minute sources to the standard lane.
func TestFastLane(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{}
	var order []int32
	var mu sync.Mutex
	j := &Job{
		Store: &Store{Dir: dir}, Now: clock.Now, FastConcurrency: 1,
		ListSources: func(context.Context) ([]Source, error) {
			return []Source{
				{VideoID: 1, Src: "s", IntervalMinutes: 15},
				{VideoID: 2, Src: "s", IntervalMinutes: 5},
				{VideoID: 3, Src: "s", IntervalMinutes: 1},
				{VideoID: 4, Src: "s"},
			}, nil
		},
		Capture: func(_ context.Context, s Source) ([]byte, error) {
			mu.Lock()
			order = append(order, s.VideoID)
			mu.Unlock()
			return []byte("jpeg"), nil
		},
	}
	start := utc("2026-09-26T17:00:00Z") // 12:00 in Chicago
	for m := range 11 {
		tick := start.Add(time.Duration(m) * time.Minute)
		clock.Set(tick)
		j.CaptureFast(context.Background(), tick)
	}
	want := []string{"2/2026-09-26/1200.jpg", "2/2026-09-26/1205.jpg", "2/2026-09-26/1210.jpg"}
	for m := range 11 {
		want = append(want, fmt.Sprintf("3/2026-09-26/12%02d.jpg", m))
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("tree = %v, want %v", got, want)
	}
	// On a minute when both are due, the 1-minute camera goes first.
	if order[0] != 3 || order[1] != 2 {
		t.Errorf("capture order at :00 = %v, want camera 3 then 2", order[:2])
	}
	stats := j.Stats.Snapshot()
	if len(stats.Cameras) != 2 || stats.Cameras[0].CameraID != 2 || stats.Cameras[0].Frames != 3 || stats.Cameras[0].IntervalMinutes != 5 ||
		stats.Cameras[1].Frames != 11 || stats.Cameras[1].IntervalMinutes != 1 {
		t.Errorf("stats = %+v", stats.Cameras)
	}
	if last := stats.Cameras[1].LastCaptureAt; !last.Equal(start.Add(10 * time.Minute)) {
		t.Errorf("last capture = %s", last)
	}
	// Every frame after a camera's first was the same bytes as the one before.
	if stats.Cameras[1].Unchanged != 10 || stats.Cameras[0].Unchanged != 2 {
		t.Errorf("unchanged = %d and %d, want 10 and 2", stats.Cameras[1].Unchanged, stats.Cameras[0].Unchanged)
	}

	// Both lanes together at :15: each camera is written once, by its lane.
	tick := start.Add(15 * time.Minute)
	clock.Set(tick)
	before := len(order)
	j.CaptureFast(context.Background(), tick)
	j.CaptureAll(context.Background(), tick)
	if got := len(order) - before; got != 4 {
		t.Errorf("%d captures at :15, want one per camera (4)", got)
	}
}

// A fast capture that cannot start within LateAfter of its tick is dropped
// and counted; nothing is written for it, and the pass ends without waiting.
func TestFastLaneDropsLateCaptures(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{}
	tick := utc("2026-09-26T17:00:00Z")
	clock.Set(tick)
	var sources []Source
	for id := int32(1); id <= 6; id++ {
		sources = append(sources, Source{VideoID: id, Src: "s", IntervalMinutes: 1})
	}
	captures := 0
	j := &Job{
		Store: &Store{Dir: dir}, Now: clock.Now, FastConcurrency: 1,
		ListSources: func(context.Context) ([]Source, error) { return sources, nil },
		// Each capture takes 12 seconds of the fake clock: the first three
		// start at +0, +12 and +24 s; the fourth would start at +36 s.
		Capture: func(context.Context, Source) ([]byte, error) {
			captures++
			clock.Advance(12 * time.Second)
			return []byte("0123456789"), nil
		},
	}
	j.CaptureFast(context.Background(), tick)

	if captures != 3 {
		t.Fatalf("%d captures ran, want 3", captures)
	}
	files := tree(t, dir)
	if len(files) != 3 {
		t.Fatalf("tree = %v, want 3 frames", files)
	}
	for _, f := range files {
		if filepath.Base(f) != "1200.jpg" {
			t.Errorf("%s: a frame was filed under another minute", f)
		}
	}
	var frames, late int64
	for _, c := range j.Stats.Snapshot().Cameras {
		frames += c.Frames
		late += c.Late
		if c.Frames+c.Late != 1 {
			t.Errorf("camera %d: frames %d, late %d", c.CameraID, c.Frames, c.Late)
		}
		if c.Frames == 1 && (c.Bytes != 10 || c.AvgBytes != 10 || c.MaxBytes != 10 || c.AvgMs != 12000 || c.MaxMs != 12000) {
			t.Errorf("camera %d measurements = %+v", c.CameraID, c)
		}
	}
	if frames != 3 || late != 3 {
		t.Errorf("frames = %d, late = %d, want 3 and 3", frames, late)
	}

	// Exactly at the limit is still in time; one millisecond over is not.
	for _, tc := range []struct {
		after time.Duration
		late  int64
	}{{30 * time.Second, 0}, {30*time.Second + time.Millisecond, 1}} {
		j := &Job{
			Store: &Store{Dir: t.TempDir()}, Now: clock.Now,
			ListSources: func(context.Context) ([]Source, error) { return sources[:1], nil },
			Capture:     func(context.Context, Source) ([]byte, error) { return []byte("x"), nil },
		}
		clock.Set(tick.Add(tc.after))
		j.CaptureFast(context.Background(), tick)
		if got := j.Stats.Snapshot().Cameras[0].Late; got != tc.late {
			t.Errorf("started %s after the tick: late = %d, want %d", tc.after, got, tc.late)
		}
	}
}

// When the fast lane cannot keep up, the cameras dropped are not the same
// ones every minute.
func TestFastLaneSpreadsDrops(t *testing.T) {
	clock := &fakeClock{}
	var sources []Source
	for id := int32(1); id <= 4; id++ {
		sources = append(sources, Source{VideoID: id, Src: "s", IntervalMinutes: 1})
	}
	j := &Job{
		Store: &Store{Dir: t.TempDir()}, Now: clock.Now, FastConcurrency: 1,
		ListSources: func(context.Context) ([]Source, error) { return sources, nil },
		Capture: func(context.Context, Source) ([]byte, error) {
			clock.Advance(20 * time.Second) // two fit in a minute's 30 s
			return []byte("x"), nil
		},
	}
	start := utc("2026-09-26T17:00:00Z")
	for m := range 8 {
		tick := start.Add(time.Duration(m) * time.Minute)
		clock.Set(tick)
		j.CaptureFast(context.Background(), tick)
	}
	for _, c := range j.Stats.Snapshot().Cameras {
		if c.Frames != 4 || c.Late != 4 {
			t.Errorf("camera %d: frames %d, late %d, want 4 and 4", c.CameraID, c.Frames, c.Late)
		}
	}
}

// A stuck fast lane does not hold up the standard lane: they share nothing.
func TestFastLaneDoesNotBlockStandardLane(t *testing.T) {
	dir := t.TempDir()
	release := make(chan struct{})
	entered := make(chan struct{}, 8)
	// The clock stands still at the tick, so nothing is late.
	tick := utc("2026-09-26T17:00:00Z")
	j := &Job{
		Store: &Store{Dir: dir}, FastConcurrency: 2, Concurrency: 1,
		Now: func() time.Time { return tick },
		ListSources: func(context.Context) ([]Source, error) {
			return []Source{
				{VideoID: 1, Src: "s", IntervalMinutes: 1}, {VideoID: 2, Src: "s", IntervalMinutes: 1},
				{VideoID: 3, Src: "s", IntervalMinutes: 15}, {VideoID: 4, Src: "s"},
			}, nil
		},
		Capture: func(_ context.Context, s Source) ([]byte, error) {
			if s.IntervalMinutes == 1 {
				entered <- struct{}{}
				<-release // the streaming server is not answering
			}
			return []byte("jpeg"), nil
		},
	}
	fastDone := make(chan struct{})
	go func() { j.CaptureFast(context.Background(), tick); close(fastDone) }()
	for range 2 { // every fast worker is stuck
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the fast lane did not start its captures")
		}
	}

	standardDone := make(chan struct{})
	go func() { j.CaptureAll(context.Background(), tick); close(standardDone) }()
	select {
	case <-standardDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the standard lane waited for the fast lane")
	}
	day, file := Day(tick), tick.In(Location).Format(FileLayout)
	if got, want := tree(t, dir), []string{"3/" + day + "/" + file, "4/" + day + "/" + file}; !reflect.DeepEqual(got, want) {
		t.Errorf("tree = %v, want %v", got, want)
	}
	close(release)
	<-fastDone
}

// Failures and unchanged stills are counted per camera; a skipped source
// (nothing to capture) is not listed at all.
func TestStats(t *testing.T) {
	clock := &fakeClock{}
	n := 0
	j := &Job{
		Store: &Store{Dir: t.TempDir()}, Now: clock.Now, FastConcurrency: 1,
		ListSources: func(context.Context) ([]Source, error) {
			return []Source{
				{VideoID: 1, Src: "changing", IntervalMinutes: 1}, {VideoID: 2, Src: "frozen", IntervalMinutes: 1},
				{VideoID: 3, Src: "fail", IntervalMinutes: 1}, {VideoID: 4, Src: "skip", IntervalMinutes: 1},
			}, nil
		},
		Capture: func(_ context.Context, s Source) ([]byte, error) {
			n++
			switch s.Src {
			case "fail":
				return nil, errors.New("boom")
			case "skip":
				return nil, ErrSkip
			case "frozen":
				clock.Advance(100 * time.Millisecond)
				return []byte("the same still"), nil
			}
			clock.Advance(time.Duration(n) * time.Millisecond)
			return fmt.Appendf(nil, "still %04d", n), nil
		},
	}
	start := utc("2026-09-26T17:00:00Z")
	for m := range 5 {
		tick := start.Add(time.Duration(m) * time.Minute)
		clock.Set(tick)
		j.CaptureFast(context.Background(), tick)
	}
	snap := j.Stats.Snapshot()
	if snap.Since.IsZero() || len(snap.Cameras) != 3 {
		t.Fatalf("snapshot = %+v", snap)
	}
	changing, frozen, failing := snap.Cameras[0], snap.Cameras[1], snap.Cameras[2]
	if changing.Frames != 5 || changing.Unchanged != 0 || changing.Bytes != 50 || changing.AvgBytes != 10 || changing.Failed != 0 {
		t.Errorf("changing = %+v", changing)
	}
	if changing.MaxMs < changing.AvgMs || changing.MaxMs == 0 {
		t.Errorf("changing timings = avg %d, max %d", changing.AvgMs, changing.MaxMs)
	}
	if frozen.Frames != 5 || frozen.Unchanged != 4 || frozen.AvgMs != 100 || frozen.MaxMs != 100 || frozen.MaxBytes != 14 {
		t.Errorf("frozen = %+v", frozen)
	}
	if failing.Frames != 0 || failing.Failed != 5 || !failing.LastCaptureAt.IsZero() || failing.AvgBytes != 0 {
		t.Errorf("failing = %+v", failing)
	}
	if !frozen.LastCaptureAt.Equal(start.Add(4 * time.Minute)) {
		t.Errorf("last capture = %s", frozen.LastCaptureAt)
	}
	if got := (*Stats)(nil).Snapshot(); got.Cameras == nil || len(got.Cameras) != 0 {
		t.Errorf("nil stats = %+v", got)
	}
}

// A camera at one photo a minute: 1,440 frames a day, with their thumbnails.
func seedDenseDay(t *testing.T, dir, cam, day string) {
	t.Helper()
	minutes := rand.New(rand.NewSource(1)).Perm(1440) // written in no order
	for _, m := range minutes {
		name := fmt.Sprintf("%02d%02d.jpg", m/60, m%60)
		touch(t, dir, cam, day, name)
	}
	for _, m := range minutes[:100] {
		touch(t, dir, cam, filepath.Join(day, ThumbsDir), fmt.Sprintf("%02d%02d.w320.jpg", m/60, m%60))
	}
}

func TestFramesOfADenseDay(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	seedDenseDay(t, s.Dir, "7", "2026-09-26")
	frames, err := s.Frames(Key{VideoID: 7}, "2026-09-26")
	if err != nil || len(frames) != 1440 {
		t.Fatalf("Frames = %d frames, %v; want 1440", len(frames), err)
	}
	for i, f := range frames {
		want := fmt.Sprintf("%02d:%02d", i/60, i%60)
		if f.Time != want {
			t.Fatalf("frame %d is %s, want %s: not sorted by time", i, f.Time, want)
		}
		if wantURL := fmt.Sprintf("/api/snapshots/7/2026-09-26/%02d%02d.jpg", i/60, i%60); f.URL != wantURL {
			t.Fatalf("frame %d url = %s, want %s", i, f.URL, wantURL)
		}
	}
}

// Days answers without reading whole day directories.
func TestDaysStopsAtTheFirstFrame(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	seedDenseDay(t, s.Dir, "7", "2026-09-26")
	seedDenseDay(t, s.Dir, "7", "2026-09-25")
	touch(t, s.Dir, "7", "2026-09-24", "1200.jpg")
	touch(t, s.Dir, "7", "2026-09-23", ".tmp-123")                        // no frame: a leftover temp file
	touch(t, s.Dir, "7", filepath.Join("2026-09-22", ThumbsDir), "x.jpg") // no frame: thumbs only
	if err := os.MkdirAll(filepath.Join(s.Dir, "7", "2026-09-21"), 0o755); err != nil {
		t.Fatal(err)
	}

	days, err := s.Days(Key{VideoID: 7})
	if want := []string{"2026-09-26", "2026-09-25", "2026-09-24"}; err != nil || !reflect.DeepEqual(days, want) {
		t.Fatalf("Days = %v, %v; want %v", days, err, want)
	}
	for _, day := range []string{"2026-09-26", "2026-09-25"} {
		found, read := hasFrame(filepath.Join(s.Dir, "7", day))
		if !found || read > daysBatch {
			t.Errorf("%s: found = %v after reading %d of 1,441 entries, want at most %d", day, found, read, daysBatch)
		}
	}
	for _, day := range []string{"2026-09-23", "2026-09-22", "2026-09-21", "2026-01-01"} {
		if found, _ := hasFrame(filepath.Join(s.Dir, "7", day)); found {
			t.Errorf("%s has no frame", day)
		}
	}
}
