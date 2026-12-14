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
	// AccountID is the account the camera belongs to, 0 for none: which area
	// of the archive its frames are written to (DAN-585). It is read with the
	// sources on every tick, so a camera that changes account is filed under
	// the new one from the next tick.
	AccountID int32
	Src       string
	// StillSrc is where the still of a camera that is not on the streaming
	// server is read from, "" for none. The job only carries it to Capture.
	StillSrc string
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

// Job captures one still per active camera on a fixed cadence, prunes the
// archive hourly (moving frames that are in the wrong area first) and
// measures its disk use daily. Zero values fall back to the production defaults.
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

	// Policies returns every account's retention rule and every
	// account-owned camera's account and project end date (DAN-586,
	// DAN-585): Policies.Cameras and Policies.Accounts. It is read before
	// each reconcile and retention pass and before each usage measurement.
	// nil means no camera belongs to an account: everything is in the public
	// area and gets RuleStandard.
	Policies func(ctx context.Context) (Policies, error)

	// Usage receives the daily disk-use measurement. nil: the job keeps its
	// own.
	Usage *UsageTracker
	// UsageMirror is where the measurement is saved after each walk; may be
	// nil (no persistence).
	UsageMirror Mirror
	// UsageDelay is how long after the job starts the first measurement is
	// taken. Default 5m. After that it is taken daily at UsageHour o'clock
	// on the archive's clock (03:00).
	UsageDelay time.Duration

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
	if j.Usage == nil {
		j.Usage = NewUsageTracker()
	}
	if j.UsageDelay <= 0 {
		j.UsageDelay = 5 * time.Minute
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

	// Before anything is captured or pruned: frames of account cameras that
	// are still in the public area (from before the areas existed, or written
	// by a rolled-back build) go to their account's area.
	j.ReconcileOnce(ctx)

	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		j.usageLoop(ctx)
	}()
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

// readPolicies reads the policies, or reports that there are none to read
// (ok false with a nil error: no Policies func).
func (j *Job) readPolicies(ctx context.Context) (p Policies, ok bool, err error) {
	if j.Policies == nil {
		return Policies{}, false, nil
	}
	p, err = j.Policies(ctx)
	return p, err == nil, err
}

// ReconcileOnce reads who owns each camera and moves frames that are in the
// wrong area (Store.Reconcile). If the read fails it does nothing: without
// the owners there is nothing safe to move.
//
// The owners are read while the archive is held (Store.Exclusive), so a staff
// move cannot land between the read and the reconcile and be undone by it.
func (j *Job) ReconcileOnce(ctx context.Context) (res MoveResult) {
	j.Store.Exclusive(func(x Exclusive) {
		rctx, cancel := context.WithTimeout(ctx, policyReadTimeout)
		p, ok, err := j.readPolicies(rctx)
		cancel()
		if err != nil {
			slog.Warn("snapshot archive: camera owners could not be read; no frames are moved between areas in this pass", "error", err)
		}
		if ok {
			res = j.reconcile(x, p)
		}
	})
	return res
}

// policyReadTimeout bounds the read of the policies, which is made while the
// archive is held: a database that does not answer must not keep a staff
// move's rename waiting for long.
const policyReadTimeout = 30 * time.Second

// reconcile runs the reconcile for policies that were read while x was held,
// and logs one line for it.
func (j *Job) reconcile(x Exclusive, p Policies) MoveResult {
	res := x.Reconcile(p.Owners())
	slog.Info("snapshot archive reconciled",
		"cameras_moved", res.Cameras, "days_moved", res.DaysMoved, "days_merged", res.DaysMerged,
		"frames_moved", res.FramesMoved, "collisions", res.Collisions, "failed", res.Failed)
	if res.Collisions > 0 {
		slog.Warn("snapshot archive: frames exist in both the old and the new place; the new place's are served, the old ones were left where they are and need a look by hand",
			"collisions", res.Collisions)
	}
	return res
}

// PruneOnce runs one reconcile and one retention pass as of now and logs one
// line for each.
//
// The policies are read first. If that read fails, nothing is deleted on
// missing data and nothing is moved: everything under accounts/ is left
// untouched, as are the frames in the public area of cameras that belonged to
// an account at the last read that worked; the rest of the public area is
// pruned under RuleStandard as always. If no read has worked since this
// process started, it is not known which cameras belong to an account and the
// whole pass is skipped.
//
// The read, the reconcile and the retention pass are one Store.Exclusive
// call. A staff move's Relocate therefore runs wholly before the read (and
// the read sees the camera's new account) or wholly after the pass: the
// reconcile never moves frames back to where an older read says they belong,
// and retention never applies a rule read before the frames changed area.
func (j *Job) PruneOnce(ctx context.Context, now time.Time) (res PruneResult) {
	j.Store.Exclusive(func(x Exclusive) { res = j.pruneOnce(ctx, x, now) })
	return res
}

func (j *Job) pruneOnce(ctx context.Context, x Exclusive, now time.Time) PruneResult {
	var p Policies
	if j.Policies != nil {
		rctx, cancel := context.WithTimeout(ctx, policyReadTimeout)
		read, err := j.Policies(rctx)
		cancel()
		switch {
		case err == nil:
			p = read
			p.Hold, p.HoldAccounts, p.HoldAll = nil, false, false
			j.owned = make(map[int32]bool, len(p.Cameras))
			for id := range p.Cameras {
				j.owned[id] = true
			}
			j.reconcile(x, p)
		case j.owned == nil:
			p.HoldAll = true
			slog.Warn("snapshot archive: retention policies could not be read and none were read before; nothing is pruned in this pass", "error", err)
		default:
			p.Hold, p.HoldAccounts = j.owned, true
			slog.Warn("snapshot archive: retention policies could not be read; nothing that belongs to an account is pruned in this pass",
				"error", err, "cameras_held", len(j.owned))
		}
	}
	res := x.Prune(now, p)
	if res.UnknownRules > 0 {
		slog.Warn("snapshot archive: accounts with a retention rule this build does not know; all their frames are kept", "accounts", res.UnknownRules)
	}
	if res.OrphanAccounts > 0 {
		slog.Warn("snapshot archive: directories under accounts/ whose account does not exist; they are kept whole", "directories", res.OrphanAccounts)
	}
	slog.Info("snapshot archive pruned",
		"days_kept", res.DaysKept, "days_thinned", res.DaysThinned, "days_deleted", res.DaysDeleted,
		"frames_deleted", res.FramesDeleted, "cameras_skipped", res.CamerasSkipped, "orphan_accounts", res.OrphanAccounts)
	return res
}

// UsageHour is the hour, on the archive's clock, of the daily measurement.
const UsageHour = 3

// NextUsageRun is the first UsageHour o'clock (archive time) strictly after
// now.
func NextUsageRun(now time.Time) time.Time {
	local := now.In(Location)
	next := time.Date(local.Year(), local.Month(), local.Day(), UsageHour, 0, 0, 0, Location)
	if !next.After(now) {
		next = time.Date(local.Year(), local.Month(), local.Day()+1, UsageHour, 0, 0, 0, Location)
	}
	return next
}

// usageLoop measures disk use UsageDelay after the job starts and then daily.
// It is a goroutine of its own: a walk of a big archive takes a while and
// must hold up neither capture nor retention.
func (j *Job) usageLoop(ctx context.Context) {
	next := time.Now().Add(j.UsageDelay)
	for {
		if !sleepUntil(ctx, next) {
			return
		}
		j.MeasureOnce(ctx, time.Now())
		next = NextUsageRun(time.Now())
	}
}

// MeasureOnce takes one disk-use measurement, hands it to Usage, mirrors it
// and logs the totals.
func (j *Job) MeasureOnce(ctx context.Context, now time.Time) Usage {
	j.defaults()
	var known *Policies
	p, ok, err := j.readPolicies(ctx)
	if err != nil {
		slog.Warn("snapshot archive: accounts could not be read; disk use is measured without the list of orphan directories", "error", err)
	}
	if ok {
		known = &p
	}
	u := j.Store.Measure(now, known)
	j.Usage.Set(u)
	if j.UsageMirror != nil {
		if err := j.Usage.Save(ctx, j.UsageMirror); err != nil {
			slog.Warn("snapshot archive: usage mirror save failed", "error", err)
		}
	}
	var total AreaUsage
	for _, a := range u.Accounts {
		total.add(a.AreaUsage)
	}
	slog.Info("snapshot archive measured",
		"accounts", len(u.Accounts), "account_bytes", total.Bytes, "account_frames", total.Frames, "account_thumb_bytes", total.ThumbBytes,
		"public_bytes", u.Public.Bytes, "public_frames", u.Public.Frames, "public_thumb_bytes", u.Public.ThumbBytes,
		"orphans", len(u.Orphans), "took_ms", u.TookMs)
	return u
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
	if _, err := j.Store.Write(Key{VideoID: s.VideoID, AccountID: s.AccountID}, at, jpeg); err != nil {
		return nil, err
	}
	return jpeg, nil
}
