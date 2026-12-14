package siteweather

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
)

// Gap fill (DAN-577 step 5): fetching after the fact what the recorder
// missed (it was down, a source failed) from the two upstreams that keep
// a past: the NWS station history (about 7 days) and the Open-Meteo
// forecast API's past days (up to 92, paid host only). Lightning has no
// such past here and is never filled.
//
// Live recording is irreplaceable evidence; a fill only ever produces rows
// labelled backfilled, and a fill must never cost a live reading:
//   - What it writes is never a recorded sample: every row has backfilled =
//     true and a source under "backfill:" (backfill:open-meteo,
//     backfill:nws:{station}), so it can never take the place of a recorded
//     row (a different key) and never be primary (Precedence ranks backfill
//     last, and Link leaves filled-in readings out of primary). A failed
//     fetch writes nothing: no gap row is ever stored under a backfill
//     source.
//   - It has its own pause per upstream (FillPauseNWS, FillPauseModel): a
//     429 to a fill pauses only further fill requests to that upstream,
//     never the live recorder. The other way round, no fill starts or goes
//     on asking an upstream while the live recorder has it paused.
//   - It runs at a lower priority: at most one request in flight per
//     upstream (whatever number of fills run), never one started while a
//     live pass runs, and one in flight when a pass starts is cancelled and
//     asked again once the pass is over.
//
// It runs after the recorder's first pass, and again after every later pass
// until a fill has finished (Run, bootFill), and when staff ask for a
// location (Job.Backfill). It only fills:
//   - locations recorded now (the recorder's own ListSites: coordinates, a
//     plan that records the weather, not frozen);
//   - the times the location was recorded: while one of its cameras stood
//     there (camera_placements, which the recorder closes when an account
//     stops being recorded), never before the first such stay or the first
//     row the recorder stored for the location;
//   - steps with no good sample in that source's lane, recorded or filled
//     in (a gap row is not a good sample), so a second run asks for and
//     writes nothing.

// Bounds of the gap fill.
const (
	// StationHistoryDays is how far back the NWS keeps a station's
	// observations.
	StationHistoryDays = 7
	// FillSettle is how close to now nothing is filled: the recorder's own
	// next pass still covers it.
	FillSettle = 30 * time.Minute
	// FillCap bounds one fill after boot; what it did not reach is done by
	// the fill after the next recorder pass.
	FillCap = 10 * time.Minute
	// StaffFillCap bounds a fill staff asked for, which answers in the same
	// request: inside the server's 90-second write timeout.
	StaffFillCap = 75 * time.Second
	// FillFinishTimeout bounds working out again the closed days of a fill,
	// which runs apart from the caller's context: a staff request that went
	// away or a deploy must not leave rows written and their days stale.
	FillFinishTimeout = 2 * time.Minute
	// maxStationRequests caps the NWS history requests for one station in
	// one fill: a day each, over StationHistoryDays, with room for a few
	// separate stretches.
	maxStationRequests = 2 * StationHistoryDays
	// PastBatchLocationDays bounds one Open-Meteo past request: locations ×
	// days answered (past_days and the one forecast day). A location-day of
	// the nine 15-minute series is about 6 KB of JSON (96 steps × ten
	// columns), so 400 is about 2.5 MB, under the 4 MB the client reads of
	// an answer (maxBody). A short gap after an outage takes OpenMeteoBatch
	// locations to a request; the 92-day record takes four.
	PastBatchLocationDays = 400
)

// The fill's own pause keys, apart from the live recorder's sources.
const (
	FillPauseModel = "fill:" + SourceOpenMeteo
	FillPauseNWS   = "fill:" + SourceNWS
)

// The sources the gap fill writes.
const (
	SourceBackfillModel = PrefixBackfill + SourceOpenMeteo
	PrefixBackfillNWS   = PrefixBackfill + PrefixNWS
)

// Why a source filled nothing, or not everything. Fixed words, as for gap
// rows: never an upstream's text.
const (
	FillNoteNotInUse     = "not in use on this server"
	FillNotePaused       = "paused after a rate limit"
	FillNoteNoStation    = "no NWS station known for the location yet"
	FillNoteNotRecorded  = "nothing recorded for the location yet"
	FillNoteUnanswered   = "the upstream had no value for some steps"
	FillNoteRequestCap   = "more stretches missing than one fill asks for"
	FillNoteHistoryLimit = "the NWS gave its most observations for a day; some may be missing"
	FillNoteCut          = "the fill ran out of time; the rest is filled later"
)

// PastModelFetcher reads the model's past 15-minute steps at up to
// OpenMeteoBatch points in one request, answering one series per point in
// order. *OpenMeteo is the one in production; it makes no request without a
// key.
type PastModelFetcher interface {
	Past(ctx context.Context, pts []Point, pastDays int) ([][]ModelReading, error)
}

// StationHistoryFetcher reads a station's observations in a span of at most
// StationHistoryChunk, oldest first; full says the upstream's cap was
// reached. *NWS is the one in production.
type StationHistoryFetcher interface {
	History(ctx context.Context, stationID string, start, end time.Time) (obs []StationObs, full bool, err error)
}

// FillStore is the reads the gap fill makes beside Store, and the lock that
// keeps two servers from filling at once. PG is the one in production.
type FillStore interface {
	// LocationStays is every stay of a camera at the location, open and
	// closed.
	LocationStays(ctx context.Context, locationID int32) ([]Stay, error)
	// FirstRecorded is the time of the first row the recorder stored for the
	// location at the time; false when there is none.
	FirstRecorded(ctx context.Context, locationID int32) (time.Time, bool, error)
	// TryFillLock takes the database-wide lock of the fill after boot
	// without waiting: false when another server holds it. release gives it
	// back; it is nil when ok is false.
	TryFillLock(ctx context.Context) (release func(), ok bool, err error)
}

// Errors of Backfill.
var (
	// ErrNotRecorded: the location is not recorded now (no coordinates, no
	// plan that records the weather, frozen, or no camera).
	ErrNotRecorded = errors.New("siteweather: the location is not recorded now")
	// ErrFillRunning: a fill of the same location is running (in this
	// process, or the fill after boot on another server).
	ErrFillRunning = errors.New("siteweather: a gap fill of the location is already running")
	// ErrCannotFill: this recorder has nothing to fill from.
	ErrCannotFill = errors.New("siteweather: no source to fill gaps from")
	// ErrSourcePaused: the live recorder has a source the fill would ask
	// paused after a rate limit. A fill never starts then: the pause is for
	// the upstream, and the live recorder keeps writing its gap rows ("rate
	// limited") through it.
	ErrSourcePaused = errors.New("siteweather: a weather source is paused after a rate limit")
)

// FillSource is what one source did in a fill.
type FillSource struct {
	// Source is the source written: backfill:open-meteo,
	// backfill:nws:{station}, or backfill:nws while no station is known.
	Source string
	// Missing is the steps that had no good sample; Written the rows
	// written for them.
	Missing int
	Written int
	// Note says why nothing, or not everything, was filled: one of the
	// FillNote words or a gap reason (ReasonOf). "" when nothing was left.
	Note string
}

// FillResult is what a fill did.
type FillResult struct {
	Sites    int
	Written  int
	Requests int
	Failed   int
	// Days is the closed local days worked out again.
	Days    int
	Sources []FillSource
	// Remaining is the requests the fill did not make because it ran out
	// of time or an upstream was paused; Done is false then, and the fill
	// after the next recorder pass goes on with them.
	Remaining int
	Done      bool
}

// CanFill says whether the recorder has anything to fill from.
func (j *Job) CanFill() bool {
	if j.Fills == nil {
		return false
	}
	return j.modelFillOn() || j.stationFillOn()
}

func (j *Job) modelFillOn() bool   { return j.has(SourceOpenMeteo) && j.PastModel != nil }
func (j *Job) stationFillOn() bool { return j.has(SourceNWS) && j.StationHistory != nil }

// Fill fills every recorded location's gaps, as far back as each source
// keeps. It is what runs after the recorder's passes until it is done. Only
// one server does it at a time (FillStore.TryFillLock): on the others it
// answers ErrFillRunning.
func (j *Job) Fill(ctx context.Context, at time.Time) (FillResult, error) {
	return j.fillSites(ctx, at, 0, time.Time{}, time.Time{}, j.fillCap(), "boot")
}

// Backfill fills one location's gaps in [from, to], within what each source
// keeps: what the staff operation runs. ErrFillRunning only while a fill of
// the same location runs in this process.
func (j *Job) Backfill(ctx context.Context, locationID int32, from, to time.Time) (FillResult, error) {
	return j.fillSites(ctx, j.now(), locationID, from, to, StaffFillCap, "staff")
}

func (j *Job) fillCap() time.Duration {
	if j.FillCap > 0 {
		return j.FillCap
	}
	return FillCap
}

// claim marks locations as being filled; it answers those it took. With
// all false it takes only when every one is free.
func (j *Job) claim(locs []int32, all bool) []int32 {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.fillingLocs == nil {
		j.fillingLocs = map[int32]bool{}
	}
	if all {
		for _, l := range locs {
			if j.fillingLocs[l] {
				return nil
			}
		}
	}
	var took []int32
	for _, l := range locs {
		if !j.fillingLocs[l] {
			j.fillingLocs[l] = true
			took = append(took, l)
		}
	}
	return took
}

func (j *Job) unclaim(locs []int32) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, l := range locs {
		delete(j.fillingLocs, l)
	}
}

func (j *Job) fillSites(ctx context.Context, at time.Time, only int32, from, to time.Time, limit time.Duration, trigger string) (FillResult, error) {
	if !j.CanFill() {
		return FillResult{}, ErrCannotFill
	}
	if until, paused := j.livePaused(); paused {
		slog.Info("weather gap fill: not started, the live recorder has a source paused after a rate limit", "trigger", trigger, "until", until)
		return FillResult{}, ErrSourcePaused
	}
	if only == 0 {
		// The fill after boot: one per process, and one across servers.
		j.mu.Lock()
		busy := j.bootFilling
		j.bootFilling = true
		j.mu.Unlock()
		if busy {
			return FillResult{}, ErrFillRunning
		}
		defer func() {
			j.mu.Lock()
			j.bootFilling = false
			j.mu.Unlock()
		}()
		release, ok, err := j.Fills.TryFillLock(ctx)
		if err != nil {
			return FillResult{}, err
		}
		if !ok {
			slog.Info("weather gap fill: another server is filling, not started here", "trigger", trigger)
			return FillResult{}, ErrFillRunning
		}
		defer release()
	}
	started := time.Now()
	at = at.UTC()
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	sites, _, err := j.ListSites(ctx)
	if err != nil {
		return FillResult{}, err
	}
	f := &filler{job: j, parent: parent, at: at, from: from, to: to}
	if only != 0 {
		var one []Site
		for _, s := range sites {
			if s.LocationID == only {
				one = append(one, s)
			}
		}
		if len(one) == 0 {
			return FillResult{}, ErrNotRecorded
		}
		if j.claim([]int32{only}, true) == nil {
			return FillResult{}, ErrFillRunning
		}
		defer j.unclaim([]int32{only})
		sites = one
	} else {
		ids := make([]int32, len(sites))
		for i, s := range sites {
			ids[i] = s.LocationID
		}
		took := j.claim(ids, false)
		defer j.unclaim(took)
		if len(took) < len(ids) {
			// A staff fill is on some of them: they wait for the next fill.
			mine := map[int32]bool{}
			for _, l := range took {
				mine[l] = true
			}
			kept := sites[:0:0]
			for _, s := range sites {
				if mine[s.LocationID] {
					kept = append(kept, s)
				}
			}
			f.cut(len(sites) - len(kept))
			sites = kept
		}
	}

	plans := make([]*plan, len(sites))
	each(len(sites), func(i int) { plans[i] = f.plan(ctx, sites[i]) })

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer recovered("gap fill: model")
		f.models(ctx, plans)
	}()
	go func() {
		defer wg.Done()
		defer recovered("gap fill: stations")
		f.stations(ctx, plans)
	}()
	wg.Wait()
	f.recomputeDays(plans)

	res := f.result(len(sites))
	missing := 0
	for _, s := range res.Sources {
		missing += s.Missing
	}
	slog.Info("weather gap fill", "trigger", trigger, "sites", res.Sites, "missing", missing, "written", res.Written,
		"requests", res.Requests, "failed", res.Failed, "days", res.Days, "remaining", res.Remaining, "done", res.Done,
		"ms", time.Since(started).Milliseconds())
	return res, nil
}

// livePaused says whether the live recorder has a source the fill would ask
// paused now, and until when (the latest such pause).
func (j *Job) livePaused() (time.Time, bool) {
	now := j.now()
	j.mu.Lock()
	defer j.mu.Unlock()
	var until time.Time
	for _, source := range []string{SourceOpenMeteo, SourceNWS} {
		in := (source == SourceOpenMeteo && j.modelFillOn()) || (source == SourceNWS && j.stationFillOn())
		if in && now.Before(j.paused[source]) && j.paused[source].After(until) {
			until = j.paused[source]
		}
	}
	return until, !until.IsZero()
}

// fillPausedAt says whether the fill has left an upstream alone since a 429
// to one of its own requests (key FillPauseModel or FillPauseNWS).
func (j *Job) fillPausedAt(key string, at time.Time) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return at.Before(j.fillPaused[key])
}

// fillFailed is failedCall for a fill's own request: a 429 pauses only the
// fill's further requests to that upstream (what Retry-After asked, never
// over MaxPause), never the live recorder. It returns the reason.
func (j *Job) fillFailed(key string, at time.Time, err error) string {
	reason := ReasonOf(err)
	if reason == ReasonRateLimited {
		var asked time.Duration
		var up *UpstreamError
		if errors.As(err, &up) {
			asked = up.RetryAfter
		}
		j.mu.Lock()
		if j.fillPaused == nil {
			j.fillPaused = map[string]time.Time{}
		}
		if until := at.Add(PauseFor(asked)); until.After(j.fillPaused[key]) {
			j.fillPaused[key] = until
		}
		j.mu.Unlock()
	}
	return reason
}

// errYield is the cause a fill request is cancelled with when a live pass
// starts: it is asked again once the pass is over.
var errYield = errors.New("siteweather: a live pass started")

// beginPass and endPass bracket a live pass for the fill: while one runs no
// fill request starts, and those in flight are cancelled (and asked again
// after it).
func (j *Job) beginPass() {
	j.gate.Lock()
	defer j.gate.Unlock()
	j.passDone = make(chan struct{})
	for _, cancel := range j.fillCalls {
		cancel(errYield)
	}
}

func (j *Job) endPass() {
	j.gate.Lock()
	defer j.gate.Unlock()
	if j.passDone != nil {
		close(j.passDone)
		j.passDone = nil
	}
}

// fillSlot is the one place in flight a fill has at an upstream.
func (j *Job) fillSlot(key string) chan struct{} {
	j.gate.Lock()
	defer j.gate.Unlock()
	if j.fillSlots == nil {
		j.fillSlots = map[string]chan struct{}{}
	}
	if j.fillSlots[key] == nil {
		j.fillSlots[key] = make(chan struct{}, 1)
	}
	return j.fillSlots[key]
}

// fillCall makes one fill request to an upstream: once the fill's slot at
// it is free and no live pass runs. A request a pass cancelled is asked
// again after the pass. It answers ctx's error, without asking, when the
// fill ran out of time first.
func (j *Job) fillCall(ctx context.Context, key string, call func(ctx context.Context) error) error {
	slot := j.fillSlot(key)
	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-slot }()
	for {
		j.gate.Lock()
		if wait := j.passDone; wait != nil {
			j.gate.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if ctx.Err() != nil {
			j.gate.Unlock()
			return ctx.Err()
		}
		rctx, cancel := context.WithCancelCause(ctx)
		if j.fillCalls == nil {
			j.fillCalls = map[uint64]context.CancelCauseFunc{}
		}
		j.fillSeq++
		id := j.fillSeq
		j.fillCalls[id] = cancel
		j.gate.Unlock()

		err := call(rctx)

		j.gate.Lock()
		delete(j.fillCalls, id)
		j.gate.Unlock()
		yielded := err != nil && errors.Is(context.Cause(rctx), errYield) && ctx.Err() == nil
		cancel(nil)
		if !yielded {
			return err
		}
	}
}

// bootFill is the fill after a recorder pass: off every request, a panic or
// failure one line, never the recorder's end. Until a fill has finished
// (every location, nothing left for want of time or a pause) the next pass
// starts it again; it then picks up where this one stopped, since only what
// is still missing is asked for.
func (j *Job) bootFill(ctx context.Context) {
	defer recovered("gap fill")
	if !j.CanFill() {
		j.setFillPending(false)
		return
	}
	res, err := j.Fill(ctx, j.now())
	switch {
	case errors.Is(err, ErrSourcePaused), errors.Is(err, ErrFillRunning):
		// Tried again after the next pass.
	case err != nil:
		slog.Warn("weather gap fill: not run", "error", err)
	case !res.Done:
		slog.Info("weather gap fill: not finished, going on after the next recorder pass", "remaining_requests", res.Remaining)
	default:
		j.setFillPending(false)
	}
}

func (j *Job) setFillPending(v bool) {
	j.mu.Lock()
	j.fillPending = v
	j.mu.Unlock()
}

// fillAfterPass starts the fill after a pass while one is still owed.
func (j *Job) fillAfterPass(ctx context.Context) {
	j.mu.Lock()
	start := j.fillPending && !j.bootFilling
	j.mu.Unlock()
	if start {
		go j.bootFill(ctx)
	}
}

// filler is one fill in progress.
type filler struct {
	job      *Job
	parent   context.Context
	at       time.Time
	from, to time.Time // zero: unbounded

	mu        sync.Mutex
	sources   map[string]*FillSource
	order     []string
	requests  int
	failed    int
	days      int
	dbErrors  int
	remaining int
	cutShort  bool
	insane    map[string]bool // upstreams already warned about in this fill
}

func (f *filler) note(source string, missing, written int, note string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sources == nil {
		f.sources = map[string]*FillSource{}
	}
	s := f.sources[source]
	if s == nil {
		s = &FillSource{Source: source}
		f.sources[source] = s
		f.order = append(f.order, source)
	}
	s.Missing += missing
	s.Written += written
	if s.Note == "" {
		s.Note = note
	}
}

func (f *filler) request(failed bool) {
	f.mu.Lock()
	f.requests++
	if failed {
		f.failed++
	}
	f.mu.Unlock()
}

// cut notes that n requests (or locations) were left for a later fill.
func (f *filler) cut(n int) {
	f.mu.Lock()
	f.remaining += n
	f.cutShort = true
	f.mu.Unlock()
}

func (f *filler) result(sites int) FillResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := FillResult{Sites: sites, Requests: f.requests, Failed: f.failed, Days: f.days, Sources: []FillSource{},
		Remaining: f.remaining, Done: !f.cutShort}
	sort.Strings(f.order)
	for _, src := range f.order {
		s := *f.sources[src]
		out.Written += s.Written
		out.Sources = append(out.Sources, s)
	}
	return out
}

// write stores one filled-in row; true when it was written. It runs apart
// from the fill's and the caller's context (each write bounded by the write
// timeout): what was fetched is stored even when the caller went away.
func (f *filler) write(r Reading) bool {
	ctx, cancel := f.job.writeCtx(f.parent)
	defer cancel()
	written, err := f.job.Store.InsertObservation(ctx, r)
	if err != nil {
		f.mu.Lock()
		f.dbErrors++
		first := f.dbErrors == 1
		f.mu.Unlock()
		if first {
			slog.Error("weather gap fill: storing a sample failed", "source", counterOf(strings.TrimPrefix(r.Source, PrefixBackfill)), "error", err)
		}
		return false
	}
	return written
}

// discard says once per fill and upstream that an answer failed the sanity
// check and was dropped.
func (f *filler) discard(upstream, why string) {
	f.mu.Lock()
	if f.insane == nil {
		f.insane = map[string]bool{}
	}
	first := !f.insane[upstream]
	f.insane[upstream] = true
	f.mu.Unlock()
	if first {
		slog.Warn("weather gap fill: an answer failed the sanity check and was discarded", "upstream", upstream, "why", why)
	}
}

// span is a stretch of time, (from, to].
type span struct{ from, to time.Time }

// recordedWindows is when a location was recorded, from the stays of the
// cameras at it, clipped to [lo, hi]: never before the first stay nor the
// first row the recorder stored. Overlapping stays are merged. Pure.
func recordedWindows(stays []Stay, first, lo, hi, now time.Time) []span {
	if len(stays) == 0 {
		return nil
	}
	floor := stays[0].From
	for _, s := range stays {
		if s.From.Before(floor) {
			floor = s.From
		}
	}
	if first.After(floor) {
		floor = first
	}
	if lo.Before(floor) {
		lo = floor
	}
	var out []span
	for _, s := range stays {
		end := now
		if s.To != nil {
			end = *s.To
		}
		a, b := s.From, end
		if a.Before(lo) {
			a = lo
		}
		if b.After(hi) {
			b = hi
		}
		if b.After(a) {
			out = append(out, span{a, b})
		}
	}
	sort.Slice(out, func(i, k int) bool { return out[i].from.Before(out[k].from) })
	merged := out[:0]
	for _, w := range out {
		if n := len(merged); n > 0 && !w.from.After(merged[n-1].to) {
			if w.to.After(merged[n-1].to) {
				merged[n-1].to = w.to
			}
			continue
		}
		merged = append(merged, w)
	}
	return merged
}

// missingSteps is every step of the given length that lies whole inside a
// window, (t-step, t], and holds none of the good sample times (sorted).
// Pure.
func missingSteps(windows []span, step time.Duration, good []time.Time) []time.Time {
	var out []time.Time
	for _, w := range windows {
		t := w.from.Truncate(step)
		if t.Before(w.from) {
			t = t.Add(step)
		}
		for t = t.Add(step); !t.After(w.to); t = t.Add(step) {
			// The first good time after t-step; missing unless it is at or before t.
			i := sort.Search(len(good), func(k int) bool { return good[k].After(t.Add(-step)) })
			if i == len(good) || good[i].After(t) {
				out = append(out, t)
			}
		}
	}
	return out
}

// goodTimes is the times of the good samples of the sources that match,
// sorted.
func goodTimes(rows []Reading, match func(source string) bool) []time.Time {
	var out []time.Time
	for _, r := range rows {
		if r.Status == StatusOK && match(r.Source) {
			out = append(out, r.ObservedAt)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Before(out[b]) })
	return out
}

func isModelLane(source string) bool {
	return source == SourceOpenMeteo || source == SourceBackfillModel
}

func isStationLane(source string) bool {
	return strings.HasPrefix(source, PrefixNWS) || strings.HasPrefix(source, PrefixBackfillNWS)
}

// plan is what a fill does at one location: the steps missing per source,
// and the recorded rows around them (whose account a filled-in row takes).
type plan struct {
	site          Site
	lo            time.Time // the earliest time any window starts; zero: nothing to fill
	model         []time.Time
	station       []time.Time
	stationSource string
	recorded      []Reading // the recorder's own rows, oldest first
}

// accountAt is the account a filled-in row at t is stored under: that of the
// recorded row nearest it at the location (the owner then), else the
// location's owner now when nothing recorded is near enough to read.
func (p *plan) accountAt(t time.Time) *int32 {
	rs := p.recorded
	if len(rs) == 0 {
		return p.site.AccountID
	}
	i := sort.Search(len(rs), func(k int) bool { return !rs[k].ObservedAt.Before(t) })
	switch {
	case i == len(rs):
		return rs[i-1].AccountID
	case i == 0:
		return rs[0].AccountID
	}
	if t.Sub(rs[i-1].ObservedAt) <= rs[i].ObservedAt.Sub(t) {
		return rs[i-1].AccountID
	}
	return rs[i].AccountID
}

// plan reads what is stored at a location and works out what is missing;
// nil when nothing can be filled there.
func (f *filler) plan(ctx context.Context, s Site) *plan {
	j := f.job
	stays, err := j.Fills.LocationStays(ctx, s.LocationID)
	if err != nil {
		slog.Warn("weather gap fill: reading a location's camera stays failed", "location_id", s.LocationID, "error", err)
		return nil
	}
	first, ok, err := j.Fills.FirstRecorded(ctx, s.LocationID)
	if err != nil {
		slog.Warn("weather gap fill: reading when a location was first recorded failed", "location_id", s.LocationID, "error", err)
		return nil
	}
	p := &plan{site: s, stationSource: PrefixBackfill + SourceNWS} // no station known yet
	if s.StationID != "" {
		p.stationSource = PrefixBackfillNWS + s.StationID
	}
	if !ok || len(stays) == 0 {
		if j.modelFillOn() {
			f.note(SourceBackfillModel, 0, 0, FillNoteNotRecorded)
		}
		if j.stationFillOn() {
			f.note(p.stationSource, 0, 0, FillNoteNotRecorded)
		}
		return nil
	}

	hi := f.at.Add(-FillSettle)
	if !f.to.IsZero() && f.to.Before(hi) {
		hi = f.to
	}
	clip := func(lo time.Time) []span {
		if !f.from.IsZero() && f.from.After(lo) {
			lo = f.from
		}
		return recordedWindows(stays, first, lo, hi, f.at)
	}
	modelWindows := clip(f.at.Add(-ModelPastDays * 24 * time.Hour))
	stationWindows := clip(f.at.Add(-StationHistoryDays * 24 * time.Hour))
	all := append(append([]span{}, modelWindows...), stationWindows...)
	if len(all) == 0 {
		return nil
	}
	p.lo = all[0].from
	for _, w := range all {
		if w.from.Before(p.lo) {
			p.lo = w.from
		}
	}
	// A day before the windows too: the nearest recorded row of a gap at
	// their start is often just before it.
	rctx, cancel := j.writeCtx(f.parent)
	rows, _, err := j.Store.Stored(rctx, s.LocationID, p.lo.Add(-24*time.Hour), hi)
	cancel()
	if err != nil {
		slog.Warn("weather gap fill: reading a location's samples failed", "location_id", s.LocationID, "error", err)
		return nil
	}
	for _, r := range rows {
		if !FilledLater(r) {
			p.recorded = append(p.recorded, r)
		}
	}
	sort.SliceStable(p.recorded, func(a, b int) bool { return p.recorded[a].ObservedAt.Before(p.recorded[b].ObservedAt) })

	switch {
	case !j.has(SourceOpenMeteo):
		f.note(SourceBackfillModel, 0, 0, FillNoteNotInUse)
	case j.modelFillOn():
		p.model = missingSteps(modelWindows, StepModel, goodTimes(rows, isModelLane))
		if len(p.model) == 0 {
			f.note(SourceBackfillModel, 0, 0, "")
		}
	}
	switch {
	case !j.stationFillOn():
		if !j.has(SourceNWS) {
			f.note(p.stationSource, 0, 0, FillNoteNotInUse)
		}
	default:
		p.station = missingSteps(stationWindows, StepStation, goodTimes(rows, isStationLane))
		switch {
		case len(p.station) == 0:
			f.note(p.stationSource, 0, 0, "")
		case s.StationID == "":
			f.note(p.stationSource, len(p.station), 0, FillNoteNoStation)
			p.station = nil
		}
	}
	return p
}

// pastDaysFor is the past_days a request needs to reach back to the first
// missing step.
func (f *filler) pastDaysFor(missing []time.Time) int {
	days := int(math.Ceil(f.at.Sub(missing[0].Add(-StepModel)).Hours()/24)) + 1
	return min(max(days, 1), ModelPastDays)
}

// modelBatches groups the locations into past requests: those needing the
// fewest days first, as many to a request as PastBatchLocationDays and
// OpenMeteoBatch allow. Pure.
func modelBatches(days []int) [][]int {
	idx := make([]int, len(days))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return days[idx[a]] < days[idx[b]] })
	var out [][]int
	for _, i := range idx {
		if n := len(out); n > 0 {
			b := out[n-1]
			// Sorted: this one needs the most days of the batch.
			if len(b) < OpenMeteoBatch && (len(b)+1)*(days[i]+1) <= PastBatchLocationDays {
				out[n-1] = append(b, i)
				continue
			}
		}
		out = append(out, []int{i})
	}
	return out
}

// modelSane says whether a past answer keeps to what was asked: every time
// on the 15-minute grid, from past_days days before today to the end of
// tomorrow at the latest (the forecast day; a day either side for the
// location's own clock).
func modelSane(series []ModelReading, at time.Time, pastDays int) bool {
	lo := at.Add(-time.Duration(pastDays+1) * 24 * time.Hour)
	hi := at.Add(2 * 24 * time.Hour)
	for _, m := range series {
		t := m.ObservedAt
		if t.Unix()%int64(StepModel/time.Second) != 0 || t.Before(lo) || t.After(hi) {
			return false
		}
	}
	return true
}

// historySane says whether a station history answer keeps to the span
// asked for.
func historySane(obs []StationObs, start, end time.Time) bool {
	for _, o := range obs {
		if o.ObservedAt.Before(start) || o.ObservedAt.After(end) {
			return false
		}
	}
	return true
}

// models fills the missing model steps of every location, a batch of
// locations to a request.
func (f *filler) models(ctx context.Context, plans []*plan) {
	j := f.job
	var todo []*plan
	var days []int
	for _, p := range plans {
		if p != nil && len(p.model) > 0 {
			todo = append(todo, p)
			days = append(days, f.pastDaysFor(p.model))
		}
	}
	batches := modelBatches(days)
	for n, b := range batches {
		left := func(note string) {
			for _, rest := range batches[n:] {
				for _, i := range rest {
					f.note(SourceBackfillModel, len(todo[i].model), 0, note)
				}
			}
			f.cut(len(batches) - n)
		}
		now := j.now()
		switch {
		case ctx.Err() != nil:
			left(FillNoteCut)
			return
		case j.pausedAt(SourceOpenMeteo, now) || j.fillPausedAt(FillPauseModel, now):
			left(FillNotePaused)
			return
		}
		maxDays := 0
		pts := make([]Point, len(b))
		for k, i := range b {
			pts[k] = Point{Lat: todo[i].site.Lat, Lng: todo[i].site.Lng}
			maxDays = max(maxDays, days[i])
		}
		var got [][]ModelReading
		err := j.fillCall(ctx, FillPauseModel, func(rctx context.Context) error {
			var err error
			got, err = j.PastModel.Past(rctx, pts, maxDays)
			return err
		})
		if err != nil && ctx.Err() != nil {
			// Out of time (or the caller went away) before an answer.
			left(FillNoteCut)
			return
		}
		f.request(err != nil)
		if err == nil && len(got) != len(b) {
			err = &UpstreamError{Reason: ReasonBadResponse}
		}
		if err != nil {
			reason := j.fillFailed(FillPauseModel, j.now(), err)
			for _, i := range b {
				f.note(SourceBackfillModel, len(todo[i].model), 0, reason)
			}
			continue
		}
		sane := true
		for _, series := range got {
			sane = sane && modelSane(series, f.at, maxDays)
		}
		if !sane {
			f.discard(SourceOpenMeteo, "a time off the 15-minute grid or outside the days asked for")
			for _, i := range b {
				f.note(SourceBackfillModel, len(todo[i].model), 0, ReasonBadResponse)
			}
			continue
		}
		for k, i := range b {
			f.writeModel(todo[i], got[k])
		}
	}
}

// writeModel stores the steps of one location's answer that were missing
// and have a value.
func (f *filler) writeModel(p *plan, got []ModelReading) {
	s := p.site
	byTime := make(map[int64]ModelReading, len(got))
	for _, m := range got {
		if m.hasValue() {
			byTime[m.ObservedAt.Unix()] = m
		}
	}
	written, unanswered := 0, false
	for _, t := range p.model {
		m, ok := byTime[t.Unix()]
		if !ok {
			unanswered = true
			continue
		}
		r := Reading{
			LocationID: s.LocationID, AccountID: p.accountAt(t), Source: SourceBackfillModel, Kind: KindModel,
			ObservedAt: t, Status: StatusOK, Backfilled: true, Lat: f64(s.Lat), Lng: f64(s.Lng),
			TempF: m.TempF, FeelsF: m.FeelsF, HumidityPct: m.HumidityPct,
			WindMph: m.WindMph, GustMph: m.GustMph, WindDirDeg: m.WindDirDeg,
			PrecipIn: m.PrecipIn, VisibilityMi: m.VisibilityMi, WeatherCode: m.WeatherCode,
		}
		if m.PrecipIn != nil && m.IntervalS > 0 {
			interval := m.IntervalS
			r.PrecipIntervalS = &interval
		}
		if f.write(r) {
			written++
		}
	}
	note := ""
	if unanswered {
		note = FillNoteUnanswered
	}
	f.note(SourceBackfillModel, len(p.model), written, note)
}

// stationChunks groups the missing hours into request spans of at most
// StationHistoryChunk: each is (first hour's start, last hour's end].
func stationChunks(missing []time.Time) []span {
	var out []span
	for _, t := range missing {
		if n := len(out); n > 0 && !t.After(out[n-1].from.Add(StationHistoryChunk)) {
			out[n-1].to = t
			continue
		}
		out = append(out, span{t.Add(-StepStation), t})
	}
	return out
}

// stations fills the missing station hours of every location, reading each
// station's history once for all the locations it serves.
func (f *filler) stations(ctx context.Context, plans []*plan) {
	byStation := map[string][]*plan{}
	var ids []string
	for _, p := range plans {
		if p == nil || len(p.station) == 0 {
			continue
		}
		id := p.site.StationID
		if byStation[id] == nil {
			ids = append(ids, id)
		}
		byStation[id] = append(byStation[id], p)
	}
	sort.Strings(ids)
	// One station after another: the fill has one request in flight at the
	// NWS anyway. Out of time or paused, each one left notes so itself.
	for _, id := range ids {
		f.station(ctx, id, byStation[id])
	}
}

// union is the missing hours of the locations, sorted, each once.
func union(ps []*plan) []time.Time {
	seen := map[int64]bool{}
	var out []time.Time
	for _, p := range ps {
		for _, t := range p.station {
			if !seen[t.Unix()] {
				seen[t.Unix()] = true
				out = append(out, t)
			}
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Before(out[b]) })
	return out
}

// station fills one station's locations. Stopped for want of time or for a
// pause, the rest waits for a later fill.
func (f *filler) station(ctx context.Context, id string, ps []*plan) {
	j := f.job
	chunks := stationChunks(union(ps))
	note := ""
	if len(chunks) > maxStationRequests {
		chunks, note = chunks[:maxStationRequests], FillNoteRequestCap
	}
	written := make([]int, len(ps))
	for n, c := range chunks {
		now := j.now()
		stop := ""
		switch {
		case ctx.Err() != nil:
			stop = FillNoteCut
		case j.pausedAt(SourceNWS, now) || j.fillPausedAt(FillPauseNWS, now):
			stop = FillNotePaused
		}
		if stop != "" {
			if note == "" {
				note = stop
			}
			f.cut(len(chunks) - n)
			break
		}
		var obs []StationObs
		var full bool
		err := j.fillCall(ctx, FillPauseNWS, func(rctx context.Context) error {
			var err error
			obs, full, err = j.StationHistory.History(rctx, id, c.from, c.to)
			return err
		})
		if err != nil && ctx.Err() != nil {
			if note == "" {
				note = FillNoteCut
			}
			f.cut(len(chunks) - n)
			break
		}
		f.request(err != nil)
		if err != nil {
			if reason := j.fillFailed(FillPauseNWS, j.now(), err); note == "" {
				note = reason
			}
			continue
		}
		if !historySane(obs, c.from, c.to) {
			f.discard(SourceNWS, "an observation outside the span asked for")
			if note == "" {
				note = ReasonBadResponse
			}
			continue
		}
		if full && note == "" {
			note = FillNoteHistoryLimit
		}
		usable := obs[:0:0]
		for _, o := range obs {
			if o.hasValue() {
				usable = append(usable, o)
			}
		}
		for k, p := range ps {
			written[k] += f.writeStation(p, c, usable)
		}
	}
	for k, p := range ps {
		pn := note
		if written[k] < len(p.station) && pn == "" {
			pn = FillNoteUnanswered
		}
		f.note(p.stationSource, len(p.station), written[k], pn)
	}
}

// writeStation stores a location's missing hours in one chunk from the
// station's observations (oldest first); it returns the rows written.
func (f *filler) writeStation(p *plan, c span, obs []StationObs) int {
	s := p.site
	written := 0
	for _, t := range p.station {
		if !t.After(c.from) || t.After(c.to) {
			continue
		}
		// The latest observation in the hour, (t-1h, t].
		i := sort.Search(len(obs), func(k int) bool { return obs[k].ObservedAt.After(t) }) - 1
		if i < 0 || !obs[i].ObservedAt.After(t.Add(-StepStation)) {
			continue
		}
		o := obs[i]
		r := Reading{
			LocationID: s.LocationID, AccountID: p.accountAt(o.ObservedAt), Source: p.stationSource, Kind: KindObserved,
			ObservedAt: o.ObservedAt, Status: StatusOK, Backfilled: true, DistanceMi: s.StationMi,
			TempF: o.TempF, FeelsF: o.FeelsF, HumidityPct: o.HumidityPct,
			WindMph: o.WindMph, GustMph: o.GustMph, WindDirDeg: o.WindDirDeg,
			PrecipIn: o.PrecipIn, VisibilityMi: o.VisibilityMi,
		}
		if o.PrecipIn != nil {
			r.PrecipIntervalS = i32(3600)
		}
		if o.HasCoords {
			mi := lightning.DistanceMi(s.Lat, s.Lng, o.Lat, o.Lng)
			r.Lat, r.Lng, r.DistanceMi = f64(o.Lat), f64(o.Lng), &mi
		}
		if f.write(r) {
			written++
		}
	}
	return written
}

// recomputeDays works out again every closed local day of the fill's
// locations (timezone known) that has a row stored after its summary was
// worked out, or no summary, since the fill's earliest window: the days
// this fill wrote into, and those an earlier fill wrote into and could not
// finish (cut off, the server stopped), whatever their age. It runs apart
// from the caller's context, bounded by FillFinishTimeout. WriteDay never
// makes a stored day poorer: a filled-in source is a row of its own beside
// the recorded ones.
func (f *filler) recomputeDays(plans []*plan) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(f.parent), FillFinishTimeout)
	defer cancel()
	for _, p := range plans {
		if p == nil || p.lo.IsZero() || p.site.Timezone == "" {
			continue
		}
		if ctx.Err() != nil {
			slog.Warn("weather gap fill: working out days again ran out of time; the next fill goes on with them")
			return
		}
		tz, err := time.LoadLocation(p.site.Timezone)
		if err != nil {
			continue
		}
		loc := p.site.LocationID
		// A day starts at most 14 hours before its UTC date.
		since := p.lo.Add(-24 * time.Hour)
		wctx, wcancel := context.WithTimeout(ctx, f.job.writeTimeout())
		changed, err := f.job.Store.ChangedDays(wctx, []ZonedLocation{{LocationID: loc, Timezone: p.site.Timezone}}, since)
		wcancel()
		if err != nil {
			slog.Warn("weather gap fill: finding the days to work out again failed", "location_id", loc, "error", err)
			continue
		}
		for _, c := range changed {
			from, to, ok := DayBounds(c.Day, tz)
			// Only a day the recorder would have closed by now.
			if !ok || to.Add(DayCloseHour*time.Hour).After(f.at) {
				continue
			}
			wctx, wcancel := context.WithTimeout(ctx, f.job.writeTimeout())
			rows, alerts, err := f.job.Store.Stored(wctx, loc, from, to)
			wcancel()
			if err != nil {
				slog.Warn("weather gap fill: reading a day to work it out again failed", "location_id", loc, "day", c.Day, "error", err)
				continue
			}
			d := Summarise(rows, alerts, c.Day, tz)
			if d.Empty() {
				continue
			}
			wctx, wcancel = context.WithTimeout(ctx, f.job.writeTimeout())
			err = f.job.Store.WriteDay(wctx, loc, d)
			wcancel()
			if err != nil {
				slog.Warn("weather gap fill: storing a day failed", "location_id", loc, "day", c.Day, "error", err)
				continue
			}
			f.mu.Lock()
			f.days++
			f.mu.Unlock()
		}
	}
}
