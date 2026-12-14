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
// What it writes is never a recorded sample: every row has backfilled =
// true and a source under "backfill:" (backfill:open-meteo,
// backfill:nws:{station}), so it can never take the place of a recorded row
// (a different key) and never be primary (Precedence ranks backfill last,
// and Link leaves filled-in readings out of primary). A failed fetch writes
// nothing: no gap row is ever stored under a backfill source.
//
// It runs once after the recorder's first pass and when staff ask for a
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
	// FillCap bounds a whole fill after boot.
	FillCap = 10 * time.Minute
	// StaffFillCap bounds a fill staff asked for, which answers in the same
	// request: inside the server's 90-second write timeout.
	StaffFillCap = 75 * time.Second
	// maxStationRequests caps the NWS history requests for one location in
	// one fill: a day each, over StationHistoryDays, with room for a few
	// separate stretches.
	maxStationRequests = 2 * StationHistoryDays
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
)

// PastModelFetcher reads the model's past 15-minute steps at a point.
// *OpenMeteo is the one in production; it makes no request without a key.
type PastModelFetcher interface {
	Past(ctx context.Context, pt Point, pastDays int) ([]ModelReading, error)
}

// StationHistoryFetcher reads a station's observations in a span of at most
// StationHistoryChunk, oldest first; full says the upstream's cap was
// reached. *NWS is the one in production.
type StationHistoryFetcher interface {
	History(ctx context.Context, stationID string, start, end time.Time) (obs []StationObs, full bool, err error)
}

// FillStore is the two reads the gap fill makes beside Store. PG is the one
// in production.
type FillStore interface {
	// LocationStays is every stay of a camera at the location, open and
	// closed.
	LocationStays(ctx context.Context, locationID int32) ([]Stay, error)
	// FirstRecorded is the time of the first row the recorder stored for the
	// location at the time; false when there is none.
	FirstRecorded(ctx context.Context, locationID int32) (time.Time, bool, error)
}

// Errors of Backfill.
var (
	// ErrNotRecorded: the location is not recorded now (no coordinates, no
	// plan that records the weather, frozen, or no camera).
	ErrNotRecorded = errors.New("siteweather: the location is not recorded now")
	// ErrFillRunning: another fill is running.
	ErrFillRunning = errors.New("siteweather: a gap fill is already running")
	// ErrCannotFill: this recorder has nothing to fill from.
	ErrCannotFill = errors.New("siteweather: no source to fill gaps from")
	// ErrSourcePaused: a source the fill would ask is paused after a rate
	// limit. A fill never starts then: the pause is for the upstream, and
	// the live recorder keeps writing its gap rows ("rate limited") through
	// it.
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
}

// CanFill says whether the recorder has anything to fill from.
func (j *Job) CanFill() bool {
	if j.Fills == nil {
		return false
	}
	return (j.has(SourceOpenMeteo) && j.PastModel != nil) || (j.has(SourceNWS) && j.StationHistory != nil)
}

// Fill fills every recorded location's gaps, as far back as each source
// keeps. It is what runs after the recorder's first pass.
func (j *Job) Fill(ctx context.Context, at time.Time) (FillResult, error) {
	return j.fillSites(ctx, at, 0, time.Time{}, time.Time{}, FillCap, "boot")
}

// Backfill fills one location's gaps in [from, to], within what each source
// keeps: what the staff operation runs.
func (j *Job) Backfill(ctx context.Context, locationID int32, from, to time.Time) (FillResult, error) {
	return j.fillSites(ctx, j.now(), locationID, from, to, StaffFillCap, "staff")
}

func (j *Job) fillSites(ctx context.Context, at time.Time, only int32, from, to time.Time, limit time.Duration, trigger string) (FillResult, error) {
	if !j.CanFill() {
		return FillResult{}, ErrCannotFill
	}
	if !j.filling.TryLock() {
		return FillResult{}, ErrFillRunning
	}
	defer j.filling.Unlock()
	if until, paused := j.fillPaused(); paused {
		slog.Info("weather gap fill: not started, a source is paused after a rate limit", "trigger", trigger, "until", until)
		return FillResult{}, ErrSourcePaused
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
		sites = one
	}

	f := &filler{job: j, parent: parent, at: at, from: from, to: to}
	each(len(sites), func(i int) { f.site(ctx, sites[i]) })

	res := f.result(len(sites))
	missing := 0
	for _, s := range res.Sources {
		missing += s.Missing
	}
	slog.Info("weather gap fill", "trigger", trigger, "sites", res.Sites, "missing", missing, "written", res.Written,
		"requests", res.Requests, "failed", res.Failed, "days", res.Days, "ms", time.Since(started).Milliseconds())
	return res, nil
}

// fillPaused says whether a source the fill would ask is paused now, and
// until when (the latest such pause).
func (j *Job) fillPaused() (time.Time, bool) {
	now := j.now()
	j.mu.Lock()
	defer j.mu.Unlock()
	var until time.Time
	for _, source := range []string{SourceOpenMeteo, SourceNWS} {
		in := (source == SourceOpenMeteo && j.has(SourceOpenMeteo) && j.PastModel != nil) ||
			(source == SourceNWS && j.has(SourceNWS) && j.StationHistory != nil)
		if in && now.Before(j.paused[source]) && j.paused[source].After(until) {
			until = j.paused[source]
		}
	}
	return until, !until.IsZero()
}

// bootFill is the fill after the recorder's first pass: off every request,
// a panic or failure one line, never the recorder's end. When a source is
// paused after a rate limit it waits for the pause to end (at most the
// longest pause) and tries once more.
func (j *Job) bootFill(ctx context.Context) {
	defer recovered("gap fill")
	if !j.CanFill() {
		return
	}
	_, err := j.Fill(ctx, j.now())
	if errors.Is(err, ErrSourcePaused) {
		if until, paused := j.fillPaused(); paused && sleep(ctx, min(time.Until(until), MaxPause)+time.Second) {
			_, err = j.Fill(ctx, j.now())
		}
	}
	if err != nil && !errors.Is(err, ErrFillRunning) {
		slog.Warn("weather gap fill: not run", "error", err)
	}
}

// filler is one fill in progress.
type filler struct {
	job      *Job
	parent   context.Context
	at       time.Time
	from, to time.Time // zero: unbounded

	mu       sync.Mutex
	sources  map[string]*FillSource
	order    []string
	requests int
	failed   int
	days     int
	dbErrors int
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

func (f *filler) result(sites int) FillResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := FillResult{Sites: sites, Requests: f.requests, Failed: f.failed, Days: f.days, Sources: []FillSource{}}
	sort.Strings(f.order)
	for _, src := range f.order {
		s := *f.sources[src]
		out.Written += s.Written
		out.Sources = append(out.Sources, s)
	}
	return out
}

// write stores one filled-in row; true when it was written.
func (f *filler) write(r Reading) bool {
	if f.parent.Err() != nil {
		return false
	}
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

// site fills one location.
func (f *filler) site(ctx context.Context, s Site) {
	j := f.job
	stays, err := j.Fills.LocationStays(ctx, s.LocationID)
	if err != nil {
		slog.Warn("weather gap fill: reading a location's camera stays failed", "location_id", s.LocationID, "error", err)
		return
	}
	first, ok, err := j.Fills.FirstRecorded(ctx, s.LocationID)
	if err != nil {
		slog.Warn("weather gap fill: reading when a location was first recorded failed", "location_id", s.LocationID, "error", err)
		return
	}
	modelOn := j.has(SourceOpenMeteo) && j.PastModel != nil
	stationOn := j.has(SourceNWS) && j.StationHistory != nil
	stationSource := PrefixBackfill + SourceNWS // no station known yet
	if s.StationID != "" {
		stationSource = PrefixBackfillNWS + s.StationID
	}
	if !ok || len(stays) == 0 {
		if modelOn {
			f.note(SourceBackfillModel, 0, 0, FillNoteNotRecorded)
		}
		if stationOn {
			f.note(stationSource, 0, 0, FillNoteNotRecorded)
		}
		return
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
		return
	}
	lo := all[0].from
	for _, w := range all {
		if w.from.Before(lo) {
			lo = w.from
		}
	}
	rctx, cancel := j.writeCtx(f.parent)
	rows, _, err := j.Store.Stored(rctx, s.LocationID, lo.Add(-StepStation), hi)
	cancel()
	if err != nil {
		slog.Warn("weather gap fill: reading a location's samples failed", "location_id", s.LocationID, "error", err)
		return
	}

	var written []time.Time
	switch {
	case !j.has(SourceOpenMeteo):
		f.note(SourceBackfillModel, 0, 0, FillNoteNotInUse)
	case modelOn:
		written = append(written, f.model(ctx, s, missingSteps(modelWindows, StepModel, goodTimes(rows, isModelLane)))...)
	}
	switch {
	case !stationOn:
		if !j.has(SourceNWS) {
			f.note(stationSource, 0, 0, FillNoteNotInUse)
		}
	default:
		missing := missingSteps(stationWindows, StepStation, goodTimes(rows, isStationLane))
		if s.StationID == "" {
			f.note(stationSource, len(missing), 0, FillNoteNoStation)
			break
		}
		written = append(written, f.stations(ctx, s, stationSource, missing)...)
	}
	f.recomputeDays(s, written)
}

// model fills the missing model steps of a location from one past_days
// request; it returns the times written.
func (f *filler) model(ctx context.Context, s Site, missing []time.Time) []time.Time {
	j := f.job
	if len(missing) == 0 {
		f.note(SourceBackfillModel, 0, 0, "")
		return nil
	}
	if j.pausedAt(SourceOpenMeteo, j.now()) {
		f.note(SourceBackfillModel, len(missing), 0, FillNotePaused)
		return nil
	}
	days := int(math.Ceil(f.at.Sub(missing[0].Add(-StepModel)).Hours()/24)) + 1
	days = min(max(days, 1), ModelPastDays)
	got, err := j.PastModel.Past(ctx, Point{Lat: s.Lat, Lng: s.Lng}, days)
	f.request(err != nil)
	if err != nil {
		f.note(SourceBackfillModel, len(missing), 0, j.failedCall(SourceOpenMeteo, j.now(), err))
		return nil
	}
	byTime := make(map[int64]ModelReading, len(got))
	for _, m := range got {
		byTime[m.ObservedAt.Unix()] = m
	}
	var done []time.Time
	unanswered := false
	for _, t := range missing {
		m, ok := byTime[t.Unix()]
		if !ok {
			unanswered = true
			continue
		}
		r := Reading{
			LocationID: s.LocationID, AccountID: s.AccountID, Source: SourceBackfillModel, Kind: KindModel,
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
			done = append(done, t)
		}
	}
	note := ""
	if unanswered {
		note = FillNoteUnanswered
	}
	f.note(SourceBackfillModel, len(missing), len(done), note)
	return done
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

// stations fills the missing station hours of a location from its station's
// history; it returns the times written.
func (f *filler) stations(ctx context.Context, s Site, source string, missing []time.Time) []time.Time {
	j := f.job
	if len(missing) == 0 {
		f.note(source, 0, 0, "")
		return nil
	}
	if j.pausedAt(SourceNWS, j.now()) {
		f.note(source, len(missing), 0, FillNotePaused)
		return nil
	}
	chunks := stationChunks(missing)
	note := ""
	if len(chunks) > maxStationRequests {
		chunks, note = chunks[:maxStationRequests], FillNoteRequestCap
	}
	var done []time.Time
	next := 0 // the first missing hour not yet looked at
	for _, c := range chunks {
		if j.pausedAt(SourceNWS, j.now()) {
			note = FillNotePaused
			break
		}
		obs, full, err := j.StationHistory.History(ctx, s.StationID, c.from, c.to)
		f.request(err != nil)
		if err != nil {
			reason := j.failedCall(SourceNWS, j.now(), err)
			if note == "" {
				note = reason
			}
			continue
		}
		if full && note == "" {
			note = FillNoteHistoryLimit
		}
		for ; next < len(missing) && !missing[next].After(c.to); next++ {
			t := missing[next]
			if !t.After(c.from) {
				continue
			}
			// The latest observation in the hour, (t-1h, t].
			i := sort.Search(len(obs), func(k int) bool { return obs[k].ObservedAt.After(t) }) - 1
			if i < 0 || !obs[i].ObservedAt.After(t.Add(-StepStation)) {
				if note == "" {
					note = FillNoteUnanswered
				}
				continue
			}
			o := obs[i]
			r := Reading{
				LocationID: s.LocationID, AccountID: s.AccountID, Source: source, Kind: KindObserved,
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
				done = append(done, o.ObservedAt)
			}
		}
	}
	if len(done) < len(missing) && note == "" {
		note = FillNoteUnanswered
	}
	f.note(source, len(missing), len(done), note)
	return done
}

// recomputeDays works out again every closed local day a fill wrote into,
// for a location whose timezone is known. WriteDay never makes a stored day
// poorer: a filled-in source is a row of its own beside the recorded ones.
func (f *filler) recomputeDays(s Site, written []time.Time) {
	if len(written) == 0 || s.Timezone == "" {
		return
	}
	tz, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return
	}
	seen := map[string]bool{}
	var days []string
	for _, t := range written {
		// A sample belongs to the day it ends: midnight closes the day before.
		d := t.Add(-time.Nanosecond).In(tz).Format("2006-01-02")
		if !seen[d] {
			seen[d] = true
			days = append(days, d)
		}
	}
	sort.Strings(days)
	for _, day := range days {
		if f.parent.Err() != nil {
			return
		}
		from, to, ok := DayBounds(day, tz)
		// Only a day the recorder would have closed by now.
		if !ok || to.Add(DayCloseHour*time.Hour).After(f.at) {
			continue
		}
		ctx, cancel := f.job.writeCtx(f.parent)
		rows, alerts, err := f.job.Store.Stored(ctx, s.LocationID, from, to)
		cancel()
		if err != nil {
			slog.Warn("weather gap fill: reading a day to work it out again failed", "location_id", s.LocationID, "day", day, "error", err)
			continue
		}
		d := Summarise(rows, alerts, day, tz)
		if d.Empty() {
			continue
		}
		ctx, cancel = f.job.writeCtx(f.parent)
		err = f.job.Store.WriteDay(ctx, s.LocationID, d)
		cancel()
		if err != nil {
			slog.Warn("weather gap fill: storing a day failed", "location_id", s.LocationID, "day", day, "error", err)
			continue
		}
		f.mu.Lock()
		f.days++
		f.mu.Unlock()
	}
}
