package siteweather

import (
	"context"
	"sort"
	"time"
)

// SourceHealth is how one source has done since the server started.
type SourceHealth struct {
	Source string
	// LastOKAt is the last pass in which the source gave at least one
	// sample; nil if it never has.
	LastOKAt *time.Time
	// OK and Failed count samples (one per location per pass).
	OK, Failed int64
	// PausedUntil is set while the source is left alone after a 429.
	PausedUntil *time.Time
}

// SiteGaps is how many samples failed at a location over the last 24 hours.
type SiteGaps struct {
	LocationID int32
	Gaps       int
}

// Health is what staff see of the recorder.
type Health struct {
	// Enabled is false when WEATHER_RECORDER_ENABLED turned the recorder
	// off; everything else is then empty.
	Enabled   bool
	StartedAt time.Time
	// Sources is what the recorder really uses (EffectiveSources).
	Sources      []string
	OpenMeteoKey bool
	// LastTickAt is the time of the last finished pass; nil before the first.
	LastTickAt *time.Time
	LastTickMs int64
	// Sites and Cameras are what the last pass recorded.
	Sites, Cameras int
	PerSource      []SourceHealth
	// CallUnitsToday is Open-Meteo call units (one per location asked for)
	// since 00:00 UTC, as far as this process has run.
	CallUnitsToday int64
	// Gaps is every location with a failed sample in the last 24 hours.
	Gaps []SiteGaps
	// NoCoordinates is the paying locations that cannot be recorded.
	NoCoordinates []Uncovered
}

type stats struct {
	startedAt  time.Time
	lastTickAt time.Time
	lastTickMs int64
	sites      int
	cameras    int
	uncovered  []Uncovered
	sources    map[string]*SourceHealth
	unitsDay   string
	units      int64
}

// finish folds a pass into what the health view shows.
func (j *Job) finish(p *pass, sites []Site, uncovered []Uncovered, ms int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := &j.stats
	st.lastTickAt, st.lastTickMs, st.sites, st.uncovered = p.at, ms, len(sites), uncovered
	st.cameras = 0
	for _, s := range sites {
		st.cameras += len(s.Cameras)
	}
	if st.sources == nil {
		st.sources = map[string]*SourceHealth{}
	}
	of := func(source string) *SourceHealth {
		if st.sources[source] == nil {
			st.sources[source] = &SourceHealth{Source: source}
		}
		return st.sources[source]
	}
	for source, n := range p.ok {
		h := of(source)
		h.OK += int64(n)
		at := p.at
		h.LastOKAt = &at
	}
	for source, n := range p.failed {
		of(source).Failed += int64(n)
	}
	if day := p.at.Format(time.DateOnly); day != st.unitsDay {
		st.unitsDay, st.units = day, 0
	}
	st.units += int64(p.units)
}

// Health is the recorder as it stands. The gap counts are read from the
// store; if that fails the rest is still answered, with the error.
func (j *Job) Health(ctx context.Context) (Health, error) {
	now := j.now()
	j.mu.Lock()
	st := j.stats
	h := Health{
		Enabled: true, StartedAt: st.startedAt, Sources: append([]string{}, j.Sources...), OpenMeteoKey: j.OpenMeteoKey,
		LastTickMs: st.lastTickMs, Sites: st.sites, Cameras: st.cameras,
		NoCoordinates: append([]Uncovered{}, st.uncovered...), Gaps: []SiteGaps{}, PerSource: []SourceHealth{},
	}
	if !st.lastTickAt.IsZero() {
		at := st.lastTickAt
		h.LastTickAt = &at
	}
	if st.unitsDay == now.UTC().Format(time.DateOnly) {
		h.CallUnitsToday = st.units
	}
	names := append([]string{}, j.Sources...)
	for name := range st.sources {
		known := false
		for _, n := range names {
			known = known || n == name
		}
		if !known {
			names = append(names, name)
		}
	}
	for _, name := range names {
		sh := SourceHealth{Source: name}
		if s := st.sources[name]; s != nil {
			sh = *s
		}
		if until := j.paused[name]; now.Before(until) {
			sh.PausedUntil = &until
		}
		h.PerSource = append(h.PerSource, sh)
	}
	j.mu.Unlock()

	gaps, err := j.Store.GapCounts(ctx, now.Add(-24*time.Hour))
	if err != nil {
		return h, err
	}
	for id, n := range gaps {
		h.Gaps = append(h.Gaps, SiteGaps{LocationID: id, Gaps: n})
	}
	sort.Slice(h.Gaps, func(a, b int) bool { return h.Gaps[a].LocationID < h.Gaps[b].LocationID })
	return h, nil
}
