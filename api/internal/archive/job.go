package archive

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// Source is one camera the job captures.
type Source struct {
	VideoID int32
	Src     string
	// Projection is the camera's raw videos.projection JSON (DAN-567), nil
	// when it has none. The job only carries it to Capture.
	Projection []byte
	// IntervalMinutes is how often the camera is captured: the effective
	// interval (what is stored, or the plan's fastest when that is slower;
	// DAN-208). 1 and 5 go to the fast lane; 15, 0 and anything else are
	// captured by the standard lane exactly as before intervals existed.
	IntervalMinutes int
}

// fast reports whether the source belongs to the fast lane.
func (s Source) fast() bool { return s.IntervalMinutes == 1 || s.IntervalMinutes == 5 }

// ErrSkip is returned by a Capture func for cameras that have no still to
// archive (e.g. a source that is not a Restreamer HLS stream). It is counted
// but not logged as a failure.
var ErrSkip = errors.New("archive: no snapshot for this source")

// Job captures one still per active camera on a fixed cadence and prunes the
// archive hourly. Zero values fall back to the production defaults.
//
// Capture runs in two lanes (DAN-208) so that faster cameras change nothing
// for the rest. The standard lane is the loop there always was: every
// Interval (15 minutes), every source that is not fast, Concurrency at once.
// The fast lane ticks every minute for the 1- and 5-minute sources that are
// due, with its own pool, so it can never hold up or starve the standard
// lane. A fast capture that cannot start within LateAfter of its tick is
// dropped and counted, never queued: a late frame would be filed under the
// wrong minute, and a queue would grow without bound when the streaming
// server is slow.
type Job struct {
	Store *Store

	// ListSources returns the cameras to capture (active videos).
	ListSources func(ctx context.Context) ([]Source, error)
	// Capture returns the watermarked JPEG for one camera (dewarped first
	// when the source has a projection).
	Capture func(ctx context.Context, s Source) ([]byte, error)

	// Interval between captures; ticks are aligned to multiples of it
	// (15 minutes → :00/:15/:30/:45). Default 15m.
	Interval time.Duration
	// Concurrency bounds in-flight captures of the standard lane. Default 4.
	Concurrency int
	// FastConcurrency bounds in-flight captures of the fast lane
	// (ARCHIVE_FAST_CONCURRENCY). Default 4.
	FastConcurrency int
	// LateAfter is how long after its tick a fast capture may still start.
	// Default 30s; with Timeout 20s a fast tick is over within 50s, so ticks
	// never overlap.
	LateAfter time.Duration
	// Stats receives the per-camera counters. nil: the job keeps its own.
	Stats *Stats
	// Now is the clock the late check and the timings read. nil: time.Now.
	Now func() time.Time
	// Timeout bounds one camera's capture. Default 20s.
	Timeout time.Duration
	// PruneInterval is how often retention runs. Default 1h.
	PruneInterval time.Duration

	// Policies returns the retention policy of every camera that belongs to
	// an account, by video id (DAN-586). It is read before each retention
	// pass. nil means no camera has one: everything gets RuleStandard.
	Policies func(ctx context.Context) (map[int32]Policy, error)

	once sync.Once

	// owned is the set of account-owned cameras as of the last Policies read
	// that worked; nil until one has. Only the prune loop touches it.
	owned map[int32]bool
}

// fastListTimeout bounds the fast lane's read of the source list, so a slow
// database costs that minute's captures and not the next minute's too.
const fastListTimeout = 5 * time.Second

func (j *Job) defaults() { j.once.Do(j.setDefaults) }

func (j *Job) setDefaults() {
	if j.FastConcurrency <= 0 {
		j.FastConcurrency = 4
	}
	if j.LateAfter <= 0 {
		j.LateAfter = 30 * time.Second
	}
	if j.Stats == nil {
		j.Stats = NewStats()
	}
	if j.Now == nil {
		j.Now = time.Now
	}
	if j.Interval <= 0 {
		j.Interval = 15 * time.Minute
	}
	if j.Concurrency <= 0 {
		j.Concurrency = 4
	}
	if j.Timeout <= 0 {
		j.Timeout = 20 * time.Second
	}
	if j.PruneInterval <= 0 {
		j.PruneInterval = time.Hour
	}
}

// Run blocks until ctx is cancelled, capturing on every aligned tick and
// pruning on every PruneInterval. Returning means every in-flight capture has
// finished, so the caller can wait on it for a clean shutdown.
func (j *Job) Run(ctx context.Context) {
	j.defaults()
	slog.Info("snapshot archive started",
		"dir", j.Store.Dir, "interval", j.Interval.String(), "concurrency", j.Concurrency,
		"fast_concurrency", j.FastConcurrency)

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		j.captureLoop(ctx)
	}()
	go func() {
		defer wg.Done()
		j.fastLoop(ctx)
	}()
	go func() {
		defer wg.Done()
		j.pruneLoop(ctx)
	}()
	wg.Wait()
	slog.Info("snapshot archive stopped")
}

func (j *Job) captureLoop(ctx context.Context) {
	for {
		tick := NextTick(time.Now(), j.Interval)
		if !sleepUntil(ctx, tick) {
			return
		}
		j.CaptureAll(ctx, tick)
	}
}

// fastLoop is the fast lane: one pass a minute, on the minute. The pass is
// synchronous and bounded (see CaptureFast), so a pass that overruns simply
// misses the ticks it ran through; they are not made up.
func (j *Job) fastLoop(ctx context.Context) {
	for {
		tick := NextTick(time.Now(), time.Minute)
		if !sleepUntil(ctx, tick) {
			return
		}
		j.CaptureFast(ctx, tick)
	}
}

func (j *Job) pruneLoop(ctx context.Context) {
	// Prune once shortly after boot so a long-stopped instance catches up, then
	// on the hourly cadence.
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		j.PruneOnce(ctx, time.Now())
		timer.Reset(j.PruneInterval)
	}
}

// PruneOnce runs one retention pass as of now and logs one line for it.
//
// The policies are read first. If that read fails, nothing is deleted on
// missing data: the cameras that belonged to an account at the last read that
// worked are left untouched and the rest are pruned under RuleStandard as
// always; if no read has worked since this process started, it is not known
// which cameras belong to an account and the whole pass is skipped.
func (j *Job) PruneOnce(ctx context.Context, now time.Time) PruneResult {
	var p Policies
	if j.Policies != nil {
		cams, err := j.Policies(ctx)
		switch {
		case err == nil:
			p.Cameras = cams
			j.owned = make(map[int32]bool, len(cams))
			for id := range cams {
				j.owned[id] = true
			}
		case j.owned == nil:
			p.HoldAll = true
			slog.Warn("snapshot archive: retention policies could not be read and none were read before; nothing is pruned in this pass", "error", err)
		default:
			p.Hold = j.owned
			slog.Warn("snapshot archive: retention policies could not be read; cameras that belong to an account are not pruned in this pass",
				"error", err, "cameras_held", len(j.owned))
		}
	}
	res := j.Store.Prune(now, p)
	if res.UnknownRules > 0 {
		slog.Warn("snapshot archive: cameras with a retention rule this build does not know; all their frames are kept", "cameras", res.UnknownRules)
	}
	slog.Info("snapshot archive pruned",
		"days_kept", res.DaysKept, "days_thinned", res.DaysThinned, "days_deleted", res.DaysDeleted,
		"frames_deleted", res.FramesDeleted, "cameras_skipped", res.CamerasSkipped)
	return res
}

// NextTick is the first multiple of interval strictly after now. Because
// Chicago's UTC offset is a whole number of hours, aligning on absolute time
// aligns on the local quarter-hour too.
func NextTick(now time.Time, interval time.Duration) time.Time {
	return now.Truncate(interval).Add(interval)
}

// sleepUntil waits for t; false if ctx ended first.
func sleepUntil(ctx context.Context, t time.Time) bool {
	timer := time.NewTimer(time.Until(t))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// Due reports whether a camera captured every intervalMinutes is due at tick
// (a whole minute). Counting minutes from the epoch puts 5-minute cameras on
// :00/:05/... and 15-minute ones on the quarter hour, in any whole-hour or
// half-hour zone.
func Due(tick time.Time, intervalMinutes int) bool {
	return intervalMinutes > 0 && (tick.Unix()/60)%int64(intervalMinutes) == 0
}

// tickResult is what one pass of a lane did.
type tickResult struct {
	ok, failed, skipped, late, unchanged int
	bytes, msTotal, msMax                int64
}

func (r tickResult) msAvg() int64 {
	if r.ok == 0 {
		return 0
	}
	return r.msTotal / int64(r.ok)
}

func (j *Job) logTick(lane string, at time.Time, r tickResult) {
	slog.Info("snapshot archive tick",
		"at", at.In(Location).Format("2006-01-02 15:04"), "ok", r.ok, "failed", r.failed, "skipped", r.skipped,
		"lane", lane, "bytes", r.bytes, "ms_avg", r.msAvg(), "ms_max", r.msMax, "late", r.late, "unchanged", r.unchanged)
}

// CaptureAll is one pass of the standard lane: one still per source that is
// not in the fast lane, each filed under `at`. One camera failing is logged
// and never stops the rest; at most Concurrency captures run at once and each
// is bounded by Timeout. Nothing is ever dropped as late here.
func (j *Job) CaptureAll(ctx context.Context, at time.Time) {
	j.defaults()
	all, err := j.ListSources(ctx)
	if err != nil {
		slog.Warn("snapshot archive: list sources", "error", err)
		return
	}
	sources := make([]Source, 0, len(all))
	for _, s := range all {
		if !s.fast() {
			sources = append(sources, s)
		}
	}
	j.logTick("standard", at, j.runLane(ctx, sources, at, j.Concurrency, 0))
}

// CaptureFast is one pass of the fast lane for the minute `tick`: the
// 1-minute sources, then the 5-minute ones that are due, FastConcurrency at
// once. A capture that has not started within LateAfter of tick is dropped
// and counted as late. A minute with no source due does nothing and logs
// nothing.
func (j *Job) CaptureFast(ctx context.Context, tick time.Time) {
	j.defaults()
	lctx, cancel := context.WithTimeout(ctx, fastListTimeout)
	all, err := j.ListSources(lctx)
	cancel()
	if err != nil {
		slog.Warn("snapshot archive: list sources", "lane", "fast", "error", err)
		return
	}
	var due []Source
	for _, interval := range []int{1, 5} {
		if !Due(tick, interval) {
			continue
		}
		var group []Source
		for _, s := range all {
			if s.IntervalMinutes == interval {
				group = append(group, s)
			}
		}
		// Start each minute one camera further along, so that when the lane
		// cannot keep up it is not always the same cameras that are dropped.
		if n := len(group); n > 1 {
			k := int((tick.Unix() / 60 / int64(interval)) % int64(n))
			group = append(group[k:], group[:k]...)
		}
		due = append(due, group...)
	}
	if len(due) == 0 {
		return
	}
	j.logTick("fast", tick, j.runLane(ctx, due, tick, j.FastConcurrency, j.LateAfter))
}

// runLane captures sources in order, `concurrency` at once, filing each under
// `at`. With lateAfter > 0, a source whose turn comes more than lateAfter
// after `at` is dropped instead. It returns when every capture has finished.
func (j *Job) runLane(ctx context.Context, sources []Source, at time.Time, concurrency int, lateAfter time.Duration) tickResult {
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		res  tickResult
		next = make(chan Source)
	)
	for range min(concurrency, len(sources)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for s := range next {
				if lateAfter > 0 && j.Now().Sub(at) > lateAfter {
					j.Stats.late(s.VideoID, s.IntervalMinutes)
					mu.Lock()
					res.late++
					mu.Unlock()
					continue
				}
				start := j.Now()
				jpeg, err := j.captureOne(ctx, s, at)
				took := j.Now().Sub(start)
				unchanged := err == nil && j.Stats.captured(s.VideoID, s.IntervalMinutes, at, jpeg, took)

				mu.Lock()
				switch {
				case err == nil:
					res.ok++
					res.bytes += int64(len(jpeg))
					res.msTotal += took.Milliseconds()
					res.msMax = max(res.msMax, took.Milliseconds())
					if unchanged {
						res.unchanged++
					}
				case errors.Is(err, ErrSkip):
					res.skipped++
				default:
					res.failed++
					j.Stats.failed(s.VideoID, s.IntervalMinutes)
					slog.Warn("snapshot archive: capture failed", "video_id", s.VideoID, "error", err)
				}
				mu.Unlock()
			}
		}()
	}
	for _, s := range sources {
		if ctx.Err() != nil {
			break
		}
		next <- s
	}
	close(next)
	wg.Wait()
	return res
}

// captureOne takes and files one still, and returns the JPEG it wrote.
func (j *Job) captureOne(ctx context.Context, s Source, at time.Time) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, j.Timeout)
	defer cancel()
	jpeg, err := j.Capture(ctx, s)
	if err != nil {
		return nil, err
	}
	if _, err := j.Store.Write(s.VideoID, at, jpeg); err != nil {
		return nil, err
	}
	return jpeg, nil
}
