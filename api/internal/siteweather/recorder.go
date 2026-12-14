package siteweather

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
)

// How the recorder runs.
const (
	// Interval is how often every source is sampled, on :00/:15/:30/:45: the
	// same minutes the standard capture lane photographs on.
	Interval = 15 * time.Minute
	// BootDelay is how long after the server starts the first pass runs, so a
	// restart leaves the shortest gap it can.
	BootDelay = 60 * time.Second
	// TickCap bounds a whole pass, so two never overlap.
	TickCap = 5 * time.Minute
	// Concurrency is how many requests are in flight per upstream.
	Concurrency = 2
	// WriteTimeout bounds each write of what a pass found. Writes run apart
	// from the pass's own cap (a gap row for a timed-out fetch must still be
	// written), so each needs a bound of its own: a database that hangs
	// cannot hold a pass for ever.
	WriteTimeout = 10 * time.Second
	// LookupRetryAfter is how long a location the NWS does not cover (its
	// /points answered 404) is left before it is looked up again. Kept in
	// memory: a restart asks once more.
	LookupRetryAfter = 24 * time.Hour
	// LookupRetrySoon is the same for a lookup that failed for a reason that
	// passes (a timeout, a 5xx, the network, an answer that made no sense):
	// an NWS outage must not cost a location a day of observations.
	LookupRetrySoon = time.Hour
	// stationMovedMi: when the distance from a location to its stored station
	// differs from the stored distance by more than this, the location's
	// coordinates were changed and its station is looked up again.
	stationMovedMi = 5.0
)

// ModelFetcher reads the weather model at up to OpenMeteoBatch points, in
// order. *OpenMeteo is the one in production.
type ModelFetcher interface {
	Current(ctx context.Context, pts []Point) ([]ModelReading, error)
}

// StationFetcher finds and reads NWS observation stations. *NWS is the one
// in production.
type StationFetcher interface {
	Station(ctx context.Context, lat, lng float64) (StationInfo, error)
	Latest(ctx context.Context, stationID string) (StationObs, error)
}

// LightningSource is the part of the in-memory GLM store the recorder reads.
// *lightning.Store is the one in production.
type LightningSource interface {
	Stale(now time.Time) bool
	Flashes() []lightning.Flash
}

// Job is the recorder. Set the fields, then Run it on the server's root
// context; Tick is one pass, exported for tests.
type Job struct {
	Store Store
	// ListSites is who is recorded right now, and which paying locations
	// cannot be for want of coordinates. An error skips the pass.
	ListSites func(ctx context.Context) ([]Site, []Uncovered, error)
	// Sources is what EffectiveSources answered. A source not in it is never
	// called, whatever fetcher is set.
	Sources []string
	// Model, Stations, Alerts and Lightning are the upstreams; a nil one is
	// left out like a source that is not listed.
	Model     ModelFetcher
	Stations  StationFetcher
	Alerts    func(ctx context.Context, lat, lng float64) ([]Alert, error)
	Lightning LightningSource
	// OpenMeteoKey says a commercial Open-Meteo key is configured (shown to
	// staff; the key itself is never held here).
	OpenMeteoKey bool
	// Now is the clock the health view reads; nil is time.Now. A pass takes
	// its time from Tick's argument.
	Now func() time.Time
	// WriteTimeout bounds each write; zero is the package's WriteTimeout.
	WriteTimeout time.Duration

	// The gap fill (fill.go): the upstreams' past and the reads it makes.
	// With Fills nil, or neither fetcher usable, nothing is filled. PastModel
	// is only asked while open-meteo is among Sources, so never without a
	// commercial key; StationHistory only while nws is.
	PastModel      PastModelFetcher
	StationHistory StationHistoryFetcher
	Fills          FillStore
	// FillCap bounds one fill after boot; zero is the package's FillCap.
	FillCap time.Duration

	running sync.Mutex // one pass at a time

	// The gate between live passes and fill requests (fill.go): passDone is
	// open while a pass runs, fillCalls the fill requests in flight (cancelled
	// when a pass starts), fillSlots one place in flight per upstream.
	gate      sync.Mutex
	passDone  chan struct{}
	fillCalls map[uint64]context.CancelCauseFunc
	fillSeq   uint64
	fillSlots map[string]chan struct{}

	mu           sync.Mutex
	stats        stats
	paused       map[string]time.Time   // source → when it may be called again
	fillPaused   map[string]time.Time   // fill pause key → when the fill may ask again
	fillingLocs  map[int32]bool         // locations a fill is filling now
	bootFilling  bool                   // the fill after boot is running
	fillPending  bool                   // the fill after boot has not finished yet
	relookup     map[int32]bool         // locations whose station is looked up again
	closed       map[dayKey]time.Time   // a day this process closed → the newest row it had then
	lookupFailed map[int32]failedLookup // locations whose station lookup failed
}

// failedLookup is a station lookup that failed: not tried again for the same
// coordinates before until.
type failedLookup struct {
	lat, lng float64
	until    time.Time
	reason   string
}

// recovered is deferred in every goroutine the recorder starts and around a
// pass: a panic is one ERROR line with the stack and that piece of work is
// over, the next pass runs as usual, and the API process is never taken down
// by the recorder.
func recovered(where string) {
	if r := recover(); r != nil {
		slog.Error("weather recorder: panic", "in", where, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
	}
}

// writeCtx is the context of one write: apart from the pass's cap and from
// a cancelled request, bounded by the write timeout.
func (j *Job) writeCtx(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), j.writeTimeout())
}

func (j *Job) writeTimeout() time.Duration {
	if j.WriteTimeout > 0 {
		return j.WriteTimeout
	}
	return WriteTimeout
}

func (j *Job) has(source string) bool {
	for _, s := range j.Sources {
		if s == source {
			return true
		}
	}
	return false
}

func (j *Job) now() time.Time {
	if j.Now != nil {
		return j.Now()
	}
	return time.Now()
}

// Run takes one pass BootDelay after it starts, then starts the gap fill,
// and takes one pass on every Interval boundary, until ctx is done.
func (j *Job) Run(ctx context.Context) {
	j.mu.Lock()
	j.stats.startedAt = j.now()
	j.mu.Unlock()
	slog.Info("weather recorder started", "sources", j.Sources, "interval", Interval.String(), "open_meteo_key", j.OpenMeteoKey)
	defer slog.Info("weather recorder stopped")
	if !sleep(ctx, BootDelay) {
		return
	}
	j.Tick(ctx, time.Now())
	// The gap fill, after the first pass has recorded the present, and after
	// every later pass until one has finished: on its own goroutine, so the
	// next pass is never late for it.
	j.setFillPending(true)
	j.fillAfterPass(ctx)
	for {
		tick := NextTick(time.Now(), Interval)
		if !sleep(ctx, time.Until(tick)) {
			return
		}
		j.Tick(ctx, tick)
		j.fillAfterPass(ctx)
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// pass is what one Tick has done so far.
type pass struct {
	job    *Job
	parent context.Context // the server's context: done means shutting down
	at     time.Time       // the pass's time
	slot   time.Time       // the Interval boundary at or before at

	mu       sync.Mutex
	ok       map[string]int
	failed   map[string]int
	reasons  map[string]map[string]int // source → reason → samples
	calls    int
	units    int // Open-Meteo call units: one per location asked for
	stations int
	alerts   int
	dbErrors int
}

func (p *pass) count(source string, ok bool, reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ok {
		p.ok[source]++
		return
	}
	p.failed[source]++
	if p.reasons[source] == nil {
		p.reasons[source] = map[string]int{}
	}
	p.reasons[source][reason]++
}

func (p *pass) add(calls, units int) {
	p.mu.Lock()
	p.calls += calls
	p.units += units
	p.mu.Unlock()
}

// write stores one row. It uses a context of its own, so a row for a fetch
// that ran into the pass's cap is still written; while the server is
// shutting down nothing is written (no row then says, truthfully, that the
// recorder was not running).
func (p *pass) write(r Reading) {
	if p.parent.Err() != nil {
		return
	}
	source := counterOf(r.Source)
	ctx, cancel := p.job.writeCtx(p.parent)
	defer cancel()
	if _, err := p.job.Store.InsertObservation(ctx, r); err != nil {
		p.mu.Lock()
		p.dbErrors++
		first := p.dbErrors == 1
		p.mu.Unlock()
		if first {
			slog.Error("weather recorder: storing a sample failed", "source", source, "error", err)
		}
		return
	}
	p.count(source, r.Status == StatusOK, r.Error)
}

func (p *pass) gap(s Site, source, kind string, at time.Time, reason string) {
	p.write(Gap(s, source, kind, at, reason))
}

// counterOf is the name a stored source is counted under: every station's
// rows together as "nws".
func counterOf(source string) string {
	if len(source) > len(PrefixNWS) && source[:len(PrefixNWS)] == PrefixNWS {
		return SourceNWS
	}
	return source
}

// Tick is one pass at time at: who is recorded, where each camera stands,
// then every source, each bounded and none able to stop another.
func (j *Job) Tick(ctx context.Context, at time.Time) {
	if !j.running.TryLock() {
		slog.Warn("weather recorder: the previous pass is still running, this one is skipped")
		return
	}
	defer j.running.Unlock()
	// No fill request runs while a pass does (fill.go).
	j.beginPass()
	defer j.endPass()
	defer recovered("pass")
	started := time.Now()
	at = at.UTC()
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, TickCap)
	defer cancel()

	sites, uncovered, err := j.ListSites(ctx)
	if err != nil {
		slog.Error("weather recorder: listing the sites failed, nothing recorded this pass", "error", err)
		return
	}
	p := &pass{job: j, parent: parent, at: at, slot: at.Truncate(Interval),
		ok: map[string]int{}, failed: map[string]int{}, reasons: map[string]map[string]int{}}

	j.syncPlacements(ctx, sites, at)

	var wg sync.WaitGroup
	run := func(what string, fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer recovered(what)
			fn()
		}()
	}
	if j.has(SourceOpenMeteo) && j.Model != nil {
		run(SourceOpenMeteo, func() { j.recordModel(ctx, p, sites) })
	}
	if j.has(SourceNWS) && j.Stations != nil {
		run(SourceNWS, func() { j.recordStations(ctx, p, sites) })
	}
	if j.has(SourceNWS) && j.Alerts != nil {
		run(SourceAlerts, func() { j.recordAlerts(ctx, p, sites) })
	}
	if j.has(SourceGLM) && j.Lightning != nil {
		run(SourceGLM, func() { j.recordLightning(p, sites) })
	}
	wg.Wait()
	j.closeDays(p, sites)

	okN, failedN := 0, 0
	for source, reasons := range p.reasons {
		// One line per failed source per pass, not one per site.
		slog.Warn("weather recorder: source failed", "source", source, "samples", p.failed[source], "reasons", reasons)
	}
	for _, n := range p.ok {
		okN += n
	}
	for _, n := range p.failed {
		failedN += n
	}
	ms := time.Since(started).Milliseconds()
	slog.Info("weather recorder tick", "sites", len(sites), "ok", okN, "failed", failedN,
		"stations", p.stations, "calls", p.calls, "alerts", p.alerts, "ms", ms)
	j.finish(p, sites, uncovered, ms)
}

// each runs fn for every index below n, Concurrency at a time.
func each(n int, fn func(i int)) {
	sem := make(chan struct{}, Concurrency)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			defer recovered("request")
			fn(i)
		}()
	}
	wg.Wait()
}

// pausedAt says whether a source is being left alone at the pass's time
// after a 429.
func (j *Job) pausedAt(source string, at time.Time) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return at.Before(j.paused[source])
}

// failedCall acts on a failed upstream call: a 429 pauses the source for
// what it asked (PauseFor). It returns the reason to store.
func (j *Job) failedCall(source string, at time.Time, err error) string {
	reason := ReasonOf(err)
	if reason == ReasonRateLimited {
		var asked time.Duration
		if up, ok := err.(*UpstreamError); ok {
			asked = up.RetryAfter
		}
		j.mu.Lock()
		if j.paused == nil {
			j.paused = map[string]time.Time{}
		}
		if until := at.Add(PauseFor(asked)); until.After(j.paused[source]) {
			j.paused[source] = until
		}
		j.mu.Unlock()
	}
	return reason
}

// recordModel reads the model for every site, OpenMeteoBatch to a request.
func (j *Job) recordModel(ctx context.Context, p *pass, sites []Site) {
	chunks := (len(sites) + OpenMeteoBatch - 1) / OpenMeteoBatch
	each(chunks, func(c int) {
		chunk := sites[c*OpenMeteoBatch : min(len(sites), (c+1)*OpenMeteoBatch)]
		gaps := func(reason string) {
			for _, s := range chunk {
				p.gap(s, SourceOpenMeteo, KindModel, p.slot, reason)
			}
		}
		if j.pausedAt(SourceOpenMeteo, p.at) {
			gaps(ReasonRateLimited)
			return
		}
		pts := make([]Point, len(chunk))
		for i, s := range chunk {
			pts[i] = Point{Lat: s.Lat, Lng: s.Lng}
		}
		p.add(1, len(chunk))
		got, err := j.Model.Current(ctx, pts)
		if err == nil && len(got) != len(chunk) {
			err = &UpstreamError{Reason: ReasonBadResponse}
		}
		if err != nil {
			gaps(j.failedCall(SourceOpenMeteo, p.at, err))
			return
		}
		for i, s := range chunk {
			m := got[i]
			r := Reading{
				LocationID: s.LocationID, AccountID: s.AccountID, Source: SourceOpenMeteo, Kind: KindModel,
				ObservedAt: m.ObservedAt, Status: StatusOK, Lat: f64(s.Lat), Lng: f64(s.Lng),
				TempF: m.TempF, FeelsF: m.FeelsF, HumidityPct: m.HumidityPct,
				WindMph: m.WindMph, GustMph: m.GustMph, WindDirDeg: m.WindDirDeg,
				PrecipIn: m.PrecipIn, VisibilityMi: m.VisibilityMi, CloudCoverPct: m.CloudCoverPct, WeatherCode: m.WeatherCode,
			}
			if m.PrecipIn != nil && m.IntervalS > 0 {
				interval := m.IntervalS
				r.PrecipIntervalS = &interval
			}
			p.write(r)
			if s.Timezone == "" && m.Timezone != "" && p.parent.Err() == nil {
				wctx, cancel := j.writeCtx(p.parent)
				err := j.Store.SetTimezone(wctx, s.LocationID, m.Timezone)
				cancel()
				if err != nil {
					slog.Warn("weather recorder: storing a timezone failed", "location_id", s.LocationID, "error", err)
				}
			}
		}
	})
}

// recordStations finds the station of every site that has none yet, reads
// each distinct station once, and stores one row per site.
func (j *Job) recordStations(ctx context.Context, p *pass, sites []Site) {
	sites = append([]Site(nil), sites...) // the station ids found are filled in locally
	if j.pausedAt(SourceNWS, p.at) {
		for _, s := range sites {
			source := SourceNWS
			if s.StationID != "" {
				source = PrefixNWS + s.StationID
			}
			p.gap(s, source, KindObserved, p.slot, ReasonRateLimited)
		}
		return
	}

	// Once per location: its station, distance and timezone. A lookup that
	// failed is not made again at once: for LookupRetryAfter when the point
	// is outside the NWS's coverage, for LookupRetrySoon when the NWS could
	// not answer, unless the location's coordinates change. Until then its
	// gap row carries the reason the lookup gave, and the NWS is not asked.
	var lookups []int
	var remembered []Reading
	j.mu.Lock()
	for i := range sites {
		s := &sites[i]
		if s.StationID != "" && !j.relookup[s.LocationID] {
			continue
		}
		if f, ok := j.lookupFailed[s.LocationID]; ok {
			if f.lat == s.Lat && f.lng == s.Lng && p.at.Before(f.until) {
				s.StationID = ""
				remembered = append(remembered, Gap(*s, SourceNWS, KindObserved, p.slot, f.reason))
				continue
			}
			delete(j.lookupFailed, s.LocationID)
		}
		lookups = append(lookups, i)
	}
	j.mu.Unlock()
	for _, r := range remembered {
		p.write(r)
	}
	each(len(lookups), func(n int) {
		s := &sites[lookups[n]]
		if j.pausedAt(SourceNWS, p.at) {
			s.StationID = ""
			p.gap(*s, SourceNWS, KindObserved, p.slot, ReasonRateLimited)
			return
		}
		p.add(2, 0)
		info, err := j.Stations.Station(ctx, s.Lat, s.Lng)
		if err != nil {
			s.StationID = ""
			reason := j.failedCall(SourceNWS, p.at, err)
			// A 429 says nothing about the location (the pause covers it),
			// and neither does a lookup cut off by the server stopping.
			if reason != ReasonRateLimited && p.parent.Err() == nil {
				j.mu.Lock()
				if j.lookupFailed == nil {
					j.lookupFailed = map[int32]failedLookup{}
				}
				wait := LookupRetrySoon
				var up *UpstreamError
				if errors.As(err, &up) && up.OutsideCoverage {
					wait = LookupRetryAfter
				}
				j.lookupFailed[s.LocationID] = failedLookup{lat: s.Lat, lng: s.Lng, until: p.at.Add(wait), reason: reason}
				j.mu.Unlock()
			}
			p.gap(*s, SourceNWS, KindObserved, p.slot, reason)
			return
		}
		mi := lightning.DistanceMi(s.Lat, s.Lng, info.Lat, info.Lng)
		s.StationID, s.StationMi = info.ID, &mi
		j.mu.Lock()
		delete(j.relookup, s.LocationID)
		j.mu.Unlock()
		if p.parent.Err() == nil {
			wctx, cancel := j.writeCtx(p.parent)
			err := j.Store.SetStation(wctx, s.LocationID, info.ID, mi, info.Timezone)
			cancel()
			if err != nil {
				slog.Warn("weather recorder: storing a station failed", "location_id", s.LocationID, "error", err)
			}
		}
	})

	// Once per distinct station per pass.
	type result struct {
		obs StationObs
		err error
	}
	var ids []string
	seen := map[string]bool{}
	for _, s := range sites {
		if s.StationID != "" && !seen[s.StationID] {
			seen[s.StationID] = true
			ids = append(ids, s.StationID)
		}
	}
	sort.Strings(ids)
	results := make([]result, len(ids))
	each(len(ids), func(i int) {
		if j.pausedAt(SourceNWS, p.at) {
			results[i].err = &UpstreamError{Reason: ReasonRateLimited}
			return
		}
		p.add(1, 0)
		results[i].obs, results[i].err = j.Stations.Latest(ctx, ids[i])
		if results[i].err != nil {
			// Pauses the source on a 429; the reason is stored per site below.
			j.failedCall(SourceNWS, p.at, results[i].err)
		}
	})
	byID := make(map[string]result, len(ids))
	for i, id := range ids {
		byID[id] = results[i]
	}
	p.mu.Lock()
	p.stations = len(ids)
	p.mu.Unlock()

	for _, s := range sites {
		if s.StationID == "" {
			continue // its gap row was written above
		}
		res, src := byID[s.StationID], PrefixNWS+s.StationID
		switch {
		case res.err != nil:
			p.gap(s, src, KindObserved, p.slot, ReasonOf(res.err))
			continue
		case p.at.Sub(res.obs.ObservedAt) > StationSilentAfter:
			p.gap(s, src, KindObserved, p.slot, ReasonStationSilent)
			continue
		}
		o := res.obs
		r := Reading{
			LocationID: s.LocationID, AccountID: s.AccountID, Source: src, Kind: KindObserved,
			ObservedAt: o.ObservedAt, Status: StatusOK, DistanceMi: s.StationMi,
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
			// The location's coordinates were changed since its station was
			// found: find it again next pass.
			if s.StationMi != nil && math.Abs(mi-*s.StationMi) > stationMovedMi {
				j.mu.Lock()
				if j.relookup == nil {
					j.relookup = map[int32]bool{}
				}
				j.relookup[s.LocationID] = true
				j.mu.Unlock()
			}
		}
		p.write(r)
	}
}

// recordAlerts stores the NWS products in force at each site. A failed fetch
// is counted (and shown to staff), not stored: site_alerts holds only what
// was seen. A fetch that succeeded is noted for the location even when it
// found nothing (Store.SetAlertsChecked): that time is what lets a reader
// tell "no alerts" from "not known", so it is never set for a failed or
// skipped fetch. Alerts are the NWS like the stations: while the NWS is paused
// after a 429 no request is made, and a 429 here pauses it.
func (j *Job) recordAlerts(ctx context.Context, p *pass, sites []Site) {
	each(len(sites), func(i int) {
		s := sites[i]
		if j.pausedAt(SourceNWS, p.at) {
			p.count(SourceAlerts, false, ReasonRateLimited)
			return
		}
		p.add(1, 0)
		alerts, err := j.Alerts(ctx, s.Lat, s.Lng)
		if err != nil {
			p.count(SourceAlerts, false, j.failedCall(SourceNWS, p.at, err))
			return
		}
		p.count(SourceAlerts, true, "")
		if p.parent.Err() != nil {
			return
		}
		for _, a := range alerts {
			if a.ID == "" {
				continue
			}
			wctx, cancel := j.writeCtx(p.parent)
			err := j.Store.UpsertAlert(wctx, s.LocationID, a, p.at)
			cancel()
			if err != nil {
				slog.Warn("weather recorder: storing an alert failed", "location_id", s.LocationID, "error", err)
				return
			}
			p.mu.Lock()
			p.alerts++
			p.mu.Unlock()
		}
		// The fetch answered and everything it listed is stored: from now the
		// location's alert count is known, a zero included.
		wctx, cancel := j.writeCtx(p.parent)
		err = j.Store.SetAlertsChecked(wctx, s.LocationID, p.at)
		cancel()
		if err != nil {
			slog.Warn("weather recorder: noting an alerts check failed", "location_id", s.LocationID, "error", err)
		}
	})
}

// recordLightning samples the satellite lightning status of every site from
// the in-memory GLM buffer: no upstream call. A stale feed is a gap row, so
// it can never read as a recorded "clear".
//
// Every sample is for a quarter hour: the status as it stood on the
// boundary, and the minutes in alert and in caution in the 15 minutes up to
// it, stored on the boundary. Nothing in it depends on when this process
// started or what it sampled before, so every server that samples a quarter
// hour offers the same key for the same window, the store keeps one, and
// adding the minutes of consecutive rows never counts a minute twice. The
// pass after boot is off the boundary and samples the quarter hour before
// it: the row the pass on that boundary wrote stays, or is written now if
// no server was running then.
//
// Known undercount: a flash reaches the buffer 1 to 2 minutes after it
// happened (GLM files cover 20 seconds, appear about 20 seconds later and are
// fetched once a minute), so a pass on the boundary has not yet seen the
// flashes of the last minute or two. Those minutes can read clear when they
// were not, and are not counted again by the next sample. The status and the
// minutes are informational only.
func (j *Job) recordLightning(p *pass, sites []Site) {
	at := p.slot
	if j.Lightning.Stale(p.at) {
		for _, s := range sites {
			p.gap(s, SourceGLM, KindObserved, at, ReasonFeedStale)
		}
		return
	}
	// Evaluate does not leave out a flash still to come: a pass off the
	// boundary must not count what happened after it.
	var flashes []lightning.Flash
	for _, f := range j.Lightning.Flashes() {
		if !f.Time.After(at) {
			flashes = append(flashes, f)
		}
	}
	from := at.Add(-Interval)
	for _, s := range sites {
		st := lightning.Evaluate(flashes, s.Lat, s.Lng, at)
		alertMin, cautionMin := lightning.MinutesIn(flashes, s.Lat, s.Lng, from, at)
		p.write(Reading{
			LocationID: s.LocationID, AccountID: s.AccountID, Source: SourceGLM, Kind: KindObserved,
			ObservedAt: at, Status: StatusOK, Lat: f64(s.Lat), Lng: f64(s.Lng),
			LightningStatus: st.Status, LightningNearestMi: st.NearestMi,
			Strikes10mi: i32(int32(st.Strikes10mi30min)), Strikes30mi: i32(int32(st.Strikes30mi30min)),
			LightningAlertMin: i16(int16(alertMin)), LightningCautionMin: i16(int16(cautionMin)),
		})
	}
}

// syncPlacements keeps camera_placements saying which recorded location each
// recorded camera stands at: a camera that moved has its row closed and a new
// one opened at the pass's time, and one no longer recorded has its row
// closed. Rows are closed, never removed. Everything a pass changes is one
// transaction (Store.MovePlacements): if it fails nothing changed, and the
// next pass does it all.
func (j *Job) syncPlacements(ctx context.Context, sites []Site, at time.Time) {
	open, err := j.Store.OpenPlacements(ctx)
	if err != nil {
		slog.Warn("weather recorder: reading camera placements failed", "error", err)
		return
	}
	want := map[int32]int32{}
	for _, s := range sites {
		for _, cam := range s.Cameras {
			want[cam] = s.LocationID
		}
	}
	have := make(map[int32]int32, len(open))
	for _, o := range open {
		have[o.CameraID] = o.LocationID
	}
	var closing []int32
	var opening []Placement
	for cam, loc := range have {
		if want[cam] != loc {
			closing = append(closing, cam)
		}
	}
	for cam, loc := range want {
		if have[cam] != loc {
			opening = append(opening, Placement{CameraID: cam, LocationID: loc, From: at})
		}
	}
	if len(closing) == 0 && len(opening) == 0 {
		return
	}
	sort.Slice(closing, func(a, b int) bool { return closing[a] < closing[b] })
	sort.Slice(opening, func(a, b int) bool { return opening[a].CameraID < opening[b].CameraID })
	if err := j.Store.MovePlacements(ctx, closing, opening, at); err != nil {
		slog.Warn("weather recorder: storing camera placements failed, nothing changed", "error", err)
	}
}

// Closing days.
const (
	// DayCloseHour is the hour on a location's own clock from which the day
	// before is closed: late enough that a station's last observations of
	// the day have arrived.
	DayCloseHour = 2
	// DayCloseLookback is how many local days back the day-close pass looks
	// for a day to close, or to close again because something was stored
	// for it after it was closed (a reading filled in later, a late report).
	DayCloseLookback = 7
)

// dayKey is one local day of one location.
type dayKey struct {
	location int32
	day      string
}

// closable says whether a local day may be closed at a time: it is over,
// it is yesterday only from DayCloseHour on the location's clock, and it is
// no more than DayCloseLookback days ago.
func closable(at time.Time, tz *time.Location, day string) bool {
	local := at.In(tz)
	today := local.Format("2006-01-02")
	yesterday := PrevDay(today)
	if day > yesterday || (day == yesterday && local.Hour() < DayCloseHour) {
		return false
	}
	oldest := today
	for i := 0; i < DayCloseLookback; i++ {
		oldest = PrevDay(oldest)
	}
	return day >= oldest
}

// closeDays writes site_days for every closable local day (closable) that
// has a row stored after its summary was worked out, or no summary at all:
// one query for every location (Store.ChangedDays), then one read of the
// samples per location that has such a day. That closes yesterday on the
// first pass after DayCloseHour, a day a restart or an outage left
// unclosed, and a closed day that has since had rows filled in, and leaves
// every other day alone: a restart rewrites nothing that has not changed.
// The stored summary of a closed day is then always what Summarise makes of
// what is stored, which is what the API works out for a day not closed.
//
// It writes nothing but site_days, and that write never makes a stored day
// poorer (Store.WriteDay), so two servers and a second pass leave the same
// rows. A day the write could not change (it would have been poorer) is
// remembered with the newest row it had, and offered again only when a
// newer row arrives. A location whose timezone is not known yet is left
// alone: its days are worked out when they are read, in UTC and labelled
// so, and never stored under a guessed zone. A failure is one WARN and the
// next pass tries again.
func (j *Job) closeDays(p *pass, sites []Site) {
	if p.parent.Err() != nil {
		return
	}
	zones := map[int32]*time.Location{}
	var zoned []ZonedLocation
	for _, s := range sites {
		if s.Timezone == "" {
			continue
		}
		tz, err := time.LoadLocation(s.Timezone)
		if err != nil {
			continue
		}
		if _, dup := zones[s.LocationID]; !dup {
			zones[s.LocationID] = tz
			zoned = append(zoned, ZonedLocation{LocationID: s.LocationID, Timezone: s.Timezone})
		}
	}
	if len(zoned) == 0 {
		return
	}
	// A day starts at most 14 hours before its UTC date: two days more
	// than the lookback covers every zone.
	since := p.at.Add(-(DayCloseLookback + 2) * 24 * time.Hour)
	ctx, cancel := j.writeCtx(p.parent)
	changed, err := j.Store.ChangedDays(ctx, zoned, since)
	cancel()
	if err != nil {
		slog.Warn("weather recorder: finding the days to close failed", "error", err)
		return
	}

	todo := map[int32][]ChangedDay{}
	var order []int32
	j.mu.Lock()
	if j.closed == nil {
		j.closed = map[dayKey]time.Time{}
	}
	horizon := PrevDay(PrevDay(LocalDay(since, time.UTC)))
	for k := range j.closed {
		if k.day < horizon {
			delete(j.closed, k)
		}
	}
	for _, c := range changed {
		tz := zones[c.LocationID]
		if tz == nil || !closable(p.at, tz, c.Day) {
			continue
		}
		if had, ok := j.closed[dayKey{c.LocationID, c.Day}]; ok && !c.Latest.After(had) {
			continue
		}
		if len(todo[c.LocationID]) == 0 {
			order = append(order, c.LocationID)
		}
		todo[c.LocationID] = append(todo[c.LocationID], c)
	}
	j.mu.Unlock()
	sort.Slice(order, func(a, b int) bool { return order[a] < order[b] })

	closedDays, closedSites := 0, 0
	for _, loc := range order {
		if p.parent.Err() != nil {
			return
		}
		days, tz := todo[loc], zones[loc]
		sort.Slice(days, func(a, b int) bool { return days[a].Day < days[b].Day })
		from, _, _ := DayBounds(days[0].Day, tz)
		_, to, _ := DayBounds(days[len(days)-1].Day, tz)
		ctx, cancel := j.writeCtx(p.parent)
		rows, alerts, err := j.Store.Stored(ctx, loc, from, to)
		cancel()
		if err != nil {
			slog.Warn("weather recorder: reading a location's samples to close its days failed", "location_id", loc, "error", err)
			continue
		}
		wrote := false
		for _, c := range days {
			d := Summarise(rows, alerts, c.Day, tz)
			if !d.Empty() {
				ctx, cancel := j.writeCtx(p.parent)
				err := j.Store.WriteDay(ctx, loc, d)
				cancel()
				if err != nil {
					slog.Warn("weather recorder: storing a closed day failed", "location_id", loc, "day", c.Day, "error", err)
					break
				}
				closedDays++
				wrote = true
			}
			j.mu.Lock()
			j.closed[dayKey{loc, c.Day}] = c.Latest
			j.mu.Unlock()
		}
		if wrote {
			closedSites++
		}
	}
	if closedSites > 0 {
		slog.Info("weather recorder: days closed", "sites", closedSites, "days", closedDays)
	}
}

func i32(v int32) *int32 { return &v }
func i16(v int16) *int16 { return &v }
