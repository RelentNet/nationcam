package siteweather

import (
	"context"
	"log/slog"
	"math"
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
	// writeTimeout bounds storing what a pass found, apart from the pass's
	// own cap: a gap row for a timed-out fetch must still be written.
	writeTimeout = 15 * time.Second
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

	running sync.Mutex // one pass at a time

	mu       sync.Mutex
	stats    stats
	paused   map[string]time.Time // source → when it may be called again
	lastGLM  time.Time            // the last lightning sample taken
	relookup map[int32]bool       // locations whose station is looked up again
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

// Run takes one pass BootDelay after it starts and then one on every
// Interval boundary, until ctx is done.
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
	for {
		tick := NextTick(time.Now(), Interval)
		if !sleep(ctx, time.Until(tick)) {
			return
		}
		j.Tick(ctx, tick)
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
	ctx, cancel := context.WithTimeout(context.WithoutCancel(p.parent), writeTimeout)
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
	run := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	if j.has(SourceOpenMeteo) && j.Model != nil {
		run(func() { j.recordModel(ctx, p, sites) })
	}
	if j.has(SourceNWS) && j.Stations != nil {
		run(func() { j.recordStations(ctx, p, sites) })
	}
	if j.has(SourceNWS) && j.Alerts != nil {
		run(func() { j.recordAlerts(ctx, p, sites) })
	}
	if j.has(SourceGLM) && j.Lightning != nil {
		run(func() { j.recordLightning(p, sites) })
	}
	wg.Wait()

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
				if err := j.Store.SetTimezone(context.WithoutCancel(ctx), s.LocationID, m.Timezone); err != nil {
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

	// Once per location: its station, distance and timezone.
	var lookups []int
	j.mu.Lock()
	for i, s := range sites {
		if s.StationID == "" || j.relookup[s.LocationID] {
			lookups = append(lookups, i)
		}
	}
	j.mu.Unlock()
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
			p.gap(*s, SourceNWS, KindObserved, p.slot, j.failedCall(SourceNWS, p.at, err))
			return
		}
		mi := lightning.DistanceMi(s.Lat, s.Lng, info.Lat, info.Lng)
		s.StationID, s.StationMi = info.ID, &mi
		j.mu.Lock()
		delete(j.relookup, s.LocationID)
		j.mu.Unlock()
		if p.parent.Err() == nil {
			if err := j.Store.SetStation(context.WithoutCancel(ctx), s.LocationID, info.ID, mi, info.Timezone); err != nil {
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
// was seen.
func (j *Job) recordAlerts(ctx context.Context, p *pass, sites []Site) {
	each(len(sites), func(i int) {
		s := sites[i]
		p.add(1, 0)
		actx, cancel := context.WithTimeout(ctx, RequestTimeout)
		alerts, err := j.Alerts(actx, s.Lat, s.Lng)
		cancel()
		if err != nil {
			p.count(SourceAlerts, false, ReasonOf(err))
			return
		}
		p.count(SourceAlerts, true, "")
		if p.parent.Err() != nil {
			return
		}
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
		defer cancel()
		for _, a := range alerts {
			if a.ID == "" {
				continue
			}
			if err := j.Store.UpsertAlert(wctx, s.LocationID, a, p.at); err != nil {
				slog.Warn("weather recorder: storing an alert failed", "location_id", s.LocationID, "error", err)
				return
			}
			p.mu.Lock()
			p.alerts++
			p.mu.Unlock()
		}
	})
}

// recordLightning samples the satellite lightning status of every site from
// the in-memory GLM buffer: no upstream call. A stale feed is a gap row, so
// it can never read as a recorded "clear".
func (j *Job) recordLightning(p *pass, sites []Site) {
	at := p.at.Truncate(time.Minute)
	if j.Lightning.Stale(p.at) {
		for _, s := range sites {
			p.gap(s, SourceGLM, KindObserved, at, ReasonFeedStale)
		}
		return
	}
	// The minutes counted are those since the previous sample, and never
	// from before the Interval boundary a pass off the boundary (the one
	// after boot) follows: the pass on that boundary counted them.
	from := p.slot
	if from.Equal(p.at) {
		from = p.at.Add(-Interval)
	}
	j.mu.Lock()
	if j.lastGLM.After(from) {
		from = j.lastGLM
	}
	j.lastGLM = p.at
	j.mu.Unlock()

	flashes := j.Lightning.Flashes()
	for _, s := range sites {
		st := lightning.Evaluate(flashes, s.Lat, s.Lng, p.at)
		alertMin, cautionMin := lightning.MinutesIn(flashes, s.Lat, s.Lng, from, p.at)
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
// closed. Rows are closed, never removed.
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
	fail := func(err error) {
		if err != nil {
			slog.Warn("weather recorder: storing a camera placement failed", "error", err)
		}
	}
	for cam, loc := range have {
		if want[cam] != loc {
			fail(j.Store.ClosePlacement(ctx, cam, at))
		}
	}
	for cam, loc := range want {
		if have[cam] != loc {
			fail(j.Store.OpenPlacement(ctx, Placement{CameraID: cam, LocationID: loc, From: at}))
		}
	}
}

func i32(v int32) *int32 { return &v }
func i16(v int16) *int16 { return &v }
