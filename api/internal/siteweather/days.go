package siteweather

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// Day summaries (DAN-577 step 4): what the weather was over one day at a
// location, per source, worked out from the stored samples and nothing else.
//
// A day is the location's own local day, midnight to midnight in its IANA
// timezone, so it is 23 hours long on the day the clocks go forward and 25
// on the day they go back, and the number of samples a full day has follows.
// A sample belongs to the time it ends at: the quarter hour up to 14:15 is
// the 14:15 sample, and the sample taken at midnight closes the day before.
// So a span is open at its start and closed at its end.
//
// Summarise is pure. The recorder calls it to close a day (site_days) and the
// API calls it for today, for any day not closed yet, and for every day when
// an account's rules name working hours.

// How far apart the samples of a source are meant to be: what a full day's
// expected_samples is counted in.
const (
	StepModel   = 15 * time.Minute // the model and the lightning status
	StepStation = time.Hour        // an NWS station reports about hourly
)

// MinCoverage is the share of a span's expected samples a source must have
// for "nothing happened" to be said of it. Below it a day that set off no
// rule is flagged unknown, never "no weather".
const MinCoverage = 0.75

// StepOf is how far apart a source's samples are meant to be.
func StepOf(source string) time.Duration {
	lane := laneOf(source)
	if lane == SourceNWS || lane == PrefixBackfill+SourceNWS || strings.HasPrefix(source, PrefixBackfill+"open-meteo-era5") {
		return StepStation
	}
	return StepModel
}

// KindOfSource is what a source's readings may be called, from its id alone
// (site_days does not store the kind).
func KindOfSource(source string) string {
	switch s := strings.TrimPrefix(source, PrefixBackfill); {
	case strings.HasPrefix(s, "open-meteo-era5"):
		return KindReanalysis
	case s == SourceOpenMeteo:
		return KindModel
	}
	return KindObserved
}

// DaySource is one source's figures over a span. A figure is nil when the
// source gave no value for it in the span: unknown, never zero.
type DaySource struct {
	Source string // the lane's source id (for the NWS, the station with the most samples)
	Kind   string
	// RainIn is the rain total. For a source that reports "the last hour"
	// more often than hourly (an NWS station), each clock hour of the span
	// counts once, with the largest amount reported in it: an approximation.
	RainIn *float64
	// RainHours is how long it rained: the steps with any rain, as hours.
	RainHours  *float64
	MaxWindMph *float64
	MaxGustMph *float64
	MinTempF   *float64
	MaxTempF   *float64
	// Samples is how many of the span's steps have a good sample;
	// ExpectedSamples how many steps the span has. Gap rows are not samples.
	Samples         int
	ExpectedSamples int
}

// Coverage is the share of the expected samples that are there, 0 to 1.
func (s DaySource) Coverage() float64 { return coverage(s.Samples, s.ExpectedSamples) }

func coverage(samples, expected int) float64 {
	if expected <= 0 {
		return 0
	}
	return math.Min(1, float64(samples)/float64(expected))
}

// DayAlert is an alert that was in force during a span, with when it was in
// force as far as the recorder saw (not cut to the span).
type DayAlert struct {
	Event    string    `json:"event"`
	Severity string    `json:"severity"`
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
}

// Day is one location's summary of a span: a whole local day, or the part
// of one the rules' working hours name.
type Day struct {
	Day      string // YYYY-MM-DD
	Timezone string // the IANA zone the day was cut in
	From, To time.Time
	// Sources is every weather source with a row in the span, best first
	// (Precedence), a source filled in later after those recorded at the time.
	Sources []DaySource
	// Lightning minutes come from the satellite samples. nil when there was
	// no good sample in the span: unknown, never zero.
	LightningAlertMin   *int
	LightningCautionMin *int
	LightningSamples    int
	LightningExpected   int
	// Alerts in force during the span, most severe first.
	Alerts []DayAlert
}

// Primary is the weather source the day is judged by: the best-ranked one
// that has any sample. nil when none has.
func (d Day) Primary() *DaySource {
	for i := range d.Sources {
		if d.Sources[i].Samples > 0 {
			return &d.Sources[i]
		}
	}
	return nil
}

// Empty says nothing at all was stored for the span: no sample, no gap
// row, no alert.
func (d Day) Empty() bool {
	return len(d.Sources) == 0 && d.LightningExpected == 0 && len(d.Alerts) == 0
}

// ParseDay reads a YYYY-MM-DD day.
func ParseDay(day string) (y int, m time.Month, d int, ok bool) {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return 0, 0, 0, false
	}
	return t.Year(), t.Month(), t.Day(), true
}

// DayBounds is the start and end of a local day in a timezone: midnight to
// the next midnight, 23 or 25 hours apart on the days the clocks change. In
// a zone whose clocks change at midnight the day starts at the first moment
// that is on it.
func DayBounds(day string, tz *time.Location) (from, to time.Time, ok bool) {
	y, m, d, ok := ParseDay(day)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	if tz == nil {
		tz = time.UTC
	}
	return time.Date(y, m, d, 0, 0, 0, 0, tz), time.Date(y, m, d+1, 0, 0, 0, 0, tz), true
}

// NextDay and PrevDay step a YYYY-MM-DD day; "" for one that does not parse.
func NextDay(day string) string { return shiftDay(day, 1) }
func PrevDay(day string) string { return shiftDay(day, -1) }

func shiftDay(day string, by int) string {
	y, m, d, ok := ParseDay(day)
	if !ok {
		return ""
	}
	return time.Date(y, m, d+by, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
}

// LocalDay is the day it is at t in a timezone.
func LocalDay(t time.Time, tz *time.Location) string {
	if tz == nil {
		tz = time.UTC
	}
	return t.In(tz).Format("2006-01-02")
}

// Summarise works out one local day at a location from its stored samples
// and alerts. rows and alerts may hold more than the day (and other
// locations' rows are the caller's to leave out); only what falls in the day
// counts. tz nil is UTC: the caller says so to whoever reads the answer.
func Summarise(rows []Reading, alerts []AlertSpan, day string, tz *time.Location) Day {
	from, to, ok := DayBounds(day, tz)
	if !ok {
		return Day{Day: day}
	}
	return SummariseSpan(rows, alerts, day, tz, from, to)
}

// SummariseSpan is Summarise for a part of a day: (from, to].
func SummariseSpan(rows []Reading, alerts []AlertSpan, day string, tz *time.Location, from, to time.Time) Day {
	if tz == nil {
		tz = time.UTC
	}
	out := Day{Day: day, Timezone: tz.String(), From: from, To: to}
	if !to.After(from) {
		return out
	}

	lanes := map[string][]Reading{}
	for _, r := range rows {
		if !r.ObservedAt.After(from) || r.ObservedAt.After(to) {
			continue
		}
		lanes[laneOf(r.Source)] = append(lanes[laneOf(r.Source)], r)
	}
	for lane, rs := range lanes {
		if lane == SourceGLM {
			out.LightningExpected = steps(from, to, StepModel)
			seen := map[int]bool{}
			alertMin, cautionMin := 0, 0
			for _, r := range rs {
				if r.Status != StatusOK {
					continue
				}
				b := bucket(from, r.ObservedAt, StepModel)
				if seen[b] {
					continue
				}
				seen[b] = true
				if r.LightningAlertMin != nil {
					alertMin += int(*r.LightningAlertMin)
				}
				if r.LightningCautionMin != nil {
					cautionMin += int(*r.LightningCautionMin)
				}
			}
			if out.LightningSamples = len(seen); out.LightningSamples > 0 {
				out.LightningAlertMin, out.LightningCautionMin = &alertMin, &cautionMin
			}
			continue
		}
		out.Sources = append(out.Sources, summariseLane(rs, from, to))
	}
	sort.Slice(out.Sources, func(a, b int) bool {
		sa, sb := out.Sources[a], out.Sources[b]
		if ra, rb := Rank(sa.Source), Rank(sb.Source); ra != rb {
			return ra < rb
		}
		return sa.Source < sb.Source
	})

	// One line for each event and severity: the NWS reissues a product under
	// a new id and the two overlap.
	type key struct{ event, severity string }
	merged := map[key]*DayAlert{}
	for _, a := range alerts {
		begins, until := a.FirstSeen, a.LastSeen.Add(AlertSeenGrace)
		if a.Onset != nil {
			begins = *a.Onset
		}
		if a.Ends != nil && a.Ends.Before(until) {
			until = *a.Ends
		}
		if !begins.Before(to) || !until.After(from) {
			continue
		}
		k := key{a.Event, a.Severity}
		if m := merged[k]; m == nil {
			merged[k] = &DayAlert{Event: a.Event, Severity: a.Severity, From: begins.UTC(), To: until.UTC()}
		} else {
			if begins.Before(m.From) {
				m.From = begins.UTC()
			}
			if until.After(m.To) {
				m.To = until.UTC()
			}
		}
	}
	for _, m := range merged {
		out.Alerts = append(out.Alerts, *m)
	}
	sort.Slice(out.Alerts, func(a, b int) bool {
		if ra, rb := rankSeverity(out.Alerts[a].Severity), rankSeverity(out.Alerts[b].Severity); ra != rb {
			return ra < rb
		}
		return out.Alerts[a].Event < out.Alerts[b].Event
	})
	return out
}

// steps is how many whole or part steps a span has.
func steps(from, to time.Time, step time.Duration) int {
	return int((to.Sub(from) + step - 1) / step)
}

// bucket is which step of a span a sample that ends at t falls in, from 0:
// (from, from+step] is 0.
func bucket(from, t time.Time, step time.Duration) int {
	return int((t.Sub(from) - 1) / step)
}

func summariseLane(rows []Reading, from, to time.Time) DaySource {
	// The lane's source id: the one with the most good samples (an NWS lane
	// can hold two stations when the nearest one changed), the first by name
	// on a tie. A lane of gap rows only keeps its own id.
	count := map[string]int{}
	for _, r := range rows {
		if r.Status == StatusOK {
			count[r.Source]++
		} else if _, ok := count[r.Source]; !ok {
			count[r.Source] = 0
		}
	}
	source := ""
	for s, n := range count {
		if source == "" || n > count[source] || (n == count[source] && s < source) {
			source = s
		}
	}
	step := StepOf(source)
	out := DaySource{Source: source, Kind: KindOfSource(source), ExpectedSamples: steps(from, to, step)}

	seen := map[int]bool{}
	rain := map[int]float64{} // rain step -> the largest amount reported in it
	rainStep := step
	for _, r := range rows {
		if r.Status != StatusOK {
			continue
		}
		seen[bucket(from, r.ObservedAt, step)] = true
		out.MaxWindMph = maxOf(out.MaxWindMph, r.WindMph)
		out.MaxGustMph = maxOf(out.MaxGustMph, r.GustMph)
		out.MaxTempF = maxOf(out.MaxTempF, r.TempF)
		out.MinTempF = minOf(out.MinTempF, r.TempF)
		if r.PrecipIn != nil {
			if r.PrecipIntervalS != nil && *r.PrecipIntervalS > 0 {
				rainStep = time.Duration(*r.PrecipIntervalS) * time.Second
			}
			b := bucket(from, r.ObservedAt, rainStep)
			if v, ok := rain[b]; !ok || *r.PrecipIn > v {
				rain[b] = *r.PrecipIn
			}
		}
	}
	out.Samples = len(seen)
	if len(rain) > 0 {
		total, wet := 0.0, 0
		for _, v := range rain {
			total += v
			if v > 0 {
				wet++
			}
		}
		total = round4(total)
		hours := round4(float64(wet) * rainStep.Hours())
		out.RainIn, out.RainHours = &total, &hours
	}
	return out
}

func round4(v float64) float64 { return math.Round(v*1e4) / 1e4 }

func maxOf(have, v *float64) *float64 {
	if v == nil || (have != nil && *have >= *v) {
		return have
	}
	c := *v
	return &c
}

func minOf(have, v *float64) *float64 {
	if v == nil || (have != nil && *have <= *v) {
		return have
	}
	c := *v
	return &c
}

// ── Rules ────────────────────────────────────────────────────────────

// Hours is the part of the day an account works: wall-clock times on the
// location's own clock, "07:00" to "17:00". To may be "24:00".
type Hours struct {
	From string `json:"from" pattern:"^([01][0-9]|2[0-3]):[0-5][0-9]$" doc:"When work starts, HH:MM on the location's own clock" example:"07:00"`
	To   string `json:"to" pattern:"^(([01][0-9]|2[0-3]):[0-5][0-9]|24:00)$" doc:"When work ends, HH:MM on the location's own clock, after from; 24:00 for midnight" example:"17:00"`
}

// Rules is what an account counts as a weather day. A rule left out is not
// applied. DefaultRules is used by an account that has set none.
type Rules struct {
	RainIn                *float64 `json:"rain_in,omitempty" minimum:"0.01" maximum:"20" doc:"A day with this much rain or more, in inches"`
	GustMph               *float64 `json:"gust_mph,omitempty" minimum:"5" maximum:"200" doc:"A day with a wind gust this strong or stronger, in miles an hour"`
	MinTempF              *float64 `json:"min_temp_f,omitempty" minimum:"-80" maximum:"130" doc:"A day whose lowest temperature was this or lower, in Fahrenheit"`
	MaxTempF              *float64 `json:"max_temp_f,omitempty" minimum:"-80" maximum:"150" doc:"A day whose highest temperature was this or higher, in Fahrenheit"`
	LightningAlertMinutes *int     `json:"lightning_alert_minutes,omitempty" minimum:"1" maximum:"1440" doc:"A day with this many minutes or more of satellite-detected lightning within 10 miles"`
	NWSSeverity           *string  `json:"nws_severity,omitempty" enum:"Minor,Moderate,Severe,Extreme" doc:"A day with a National Weather Service alert of this severity or worse in force"`
	Hours                 *Hours   `json:"hours,omitempty" doc:"Judge only this part of each day. Left out: the whole day"`
}

// DefaultRules is the rules of an account that has set none: 0.10 in of
// rain, a 30 mph gust, 30 minutes of lightning alert, an NWS alert that is
// Severe or worse; no temperature rule, the whole day.
func DefaultRules() Rules {
	rain, gust, mins, sev := 0.10, 30.0, 30, "Severe"
	return Rules{RainIn: &rain, GustMph: &gust, LightningAlertMinutes: &mins, NWSSeverity: &sev}
}

// Validate says what is wrong with a set of rules, "" for nothing: the
// field and the reason. The ranges are the ones the field tags state.
func (r Rules) Validate() (field, problem string) {
	in := func(v *float64, lo, hi float64) bool {
		return v == nil || (!math.IsNaN(*v) && *v >= lo && *v <= hi)
	}
	switch {
	case !in(r.RainIn, 0.01, 20):
		return "rain_in", "must be from 0.01 to 20 inches"
	case !in(r.GustMph, 5, 200):
		return "gust_mph", "must be from 5 to 200 miles an hour"
	case !in(r.MinTempF, -80, 130):
		return "min_temp_f", "must be from -80 to 130 degrees"
	case !in(r.MaxTempF, -80, 150):
		return "max_temp_f", "must be from -80 to 150 degrees"
	case r.MinTempF != nil && r.MaxTempF != nil && *r.MinTempF >= *r.MaxTempF:
		return "min_temp_f", "must be below max_temp_f"
	case r.LightningAlertMinutes != nil && (*r.LightningAlertMinutes < 1 || *r.LightningAlertMinutes > 1440):
		return "lightning_alert_minutes", "must be from 1 to 1440 minutes"
	}
	if r.NWSSeverity != nil {
		if _, ok := severityRank[*r.NWSSeverity]; !ok {
			return "nws_severity", "must be Minor, Moderate, Severe or Extreme"
		}
	}
	if r.Hours != nil {
		from, okFrom := clockMinutes(r.Hours.From, false)
		to, okTo := clockMinutes(r.Hours.To, true)
		switch {
		case !okFrom:
			return "hours.from", "must be a time of day, HH:MM"
		case !okTo:
			return "hours.to", "must be a time of day, HH:MM, or 24:00"
		case to <= from:
			return "hours.to", "must be after hours.from"
		}
	}
	if r.RainIn == nil && r.GustMph == nil && r.MinTempF == nil && r.MaxTempF == nil && r.LightningAlertMinutes == nil && r.NWSSeverity == nil {
		return "rules", "set at least one rule, or send null to go back to the defaults"
	}
	return "", ""
}

// clockMinutes reads HH:MM as minutes into the day.
func clockMinutes(s string, allow24 bool) (int, bool) {
	if allow24 && s == "24:00" {
		return 24 * 60, true
	}
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// Window is the span of a local day the rules judge: the whole day, or the
// working hours on that day's own clock (LocalInstant, so the hour that
// happens twice or not at all when the clocks change is handled once, here).
// ok false for a day that does not parse or hours that make no span.
func (r Rules) Window(day string, tz *time.Location) (from, to time.Time, ok bool) {
	if tz == nil {
		tz = time.UTC
	}
	from, to, ok = DayBounds(day, tz)
	if !ok || r.Hours == nil {
		return from, to, ok
	}
	dayEnd := to
	if from, ok = LocalInstant(day, r.Hours.From, tz); !ok {
		return from, to, false
	}
	if r.Hours.To != "24:00" {
		if to, ok = LocalInstant(day, r.Hours.To, tz); !ok {
			return from, to, false
		}
	}
	if to.After(dayEnd) {
		to = dayEnd
	}
	return from, to, to.After(from)
}

// Flags of a day (Verdict.Flag).
const (
	// FlagWeatherDay: at least one rule was met.
	FlagWeatherDay = "weather_day"
	// FlagNone: no rule was met, and enough was recorded to say so.
	FlagNone = "none"
	// FlagUnknown: no rule was met, but too little was recorded (or the day
	// is not over) to say none would have been.
	FlagUnknown = "unknown"
)

// Reason is one line of why a day has its flag.
type Reason struct {
	Rule   string `json:"rule" enum:"rain,gust,min_temp,max_temp,lightning,nws_alert,coverage,in_progress" doc:"The rule that was met; or coverage (too little was recorded to judge a rule) or in_progress (the day is not over)"`
	Source string `json:"source,omitempty" doc:"The source the figure came from"`
	Detail string `json:"detail" doc:"In words" example:"0.42 in of rain (rule: 0.10 in or more)"`
}

// Verdict is whether a day is a weather day under some rules. It is worked
// out when it is asked for and never stored.
type Verdict struct {
	Flag    string   `json:"flag" enum:"weather_day,none,unknown" doc:"weather_day: a rule was met. none: no rule was met and enough was recorded to say so. unknown: no rule was met, but too little was recorded, or the day is not over, to say that none would have been"`
	Reasons []Reason `json:"reasons" doc:"For weather_day, each rule that was met. For unknown, what is missing. Empty for none"`
}

// Evaluate judges a day by a set of rules. complete false says the day (or
// its working hours) is not over.
//
// A rule that was met makes a weather day, however little else was recorded:
// more samples could only add to it. A rule that was not met counts as "not
// met" only when the source it reads has MinCoverage of its samples (and gave
// the figure at all); otherwise the day is unknown, with the reason. The NWS
// rule reads the alerts the recorder saw; the recorder does not store when
// it looked and found none, so an alert it missed in an outage cannot be
// told from none and does not, by itself, make a day unknown.
func Evaluate(d Day, r Rules, complete bool) Verdict {
	met, missing := []Reason{}, []Reason{}
	p := d.Primary()
	weather := r.RainIn != nil || r.GustMph != nil || r.MinTempF != nil || r.MaxTempF != nil

	check := func(rule string, limit *float64, have *float64, atLeast bool, format string, noFigure string) {
		if limit == nil {
			return
		}
		switch {
		case p == nil:
		case have == nil:
			missing = append(missing, Reason{Rule: "coverage", Source: p.Source, Detail: p.Source + " gave no " + noFigure})
		case (atLeast && *have >= *limit) || (!atLeast && *have <= *limit):
			met = append(met, Reason{Rule: rule, Source: p.Source, Detail: fmt.Sprintf(format, *have, *limit)})
		}
	}
	if weather {
		if p == nil {
			missing = append(missing, Reason{Rule: "coverage", Detail: "no weather reading was recorded"})
		} else if p.Coverage() < MinCoverage {
			missing = append(missing, Reason{Rule: "coverage", Source: p.Source,
				Detail: fmt.Sprintf("%d of %d samples from %s (%d%%, below %d%%)", p.Samples, p.ExpectedSamples, p.Source, pct(p.Coverage()), pct(MinCoverage))})
		}
		var rain, gust, lo, hi *float64
		if p != nil {
			rain, gust, lo, hi = p.RainIn, p.MaxGustMph, p.MinTempF, p.MaxTempF
		}
		check("rain", r.RainIn, rain, true, "%.2f in of rain (rule: %.2f in or more)", "rain figure")
		check("gust", r.GustMph, gust, true, "gust of %.0f mph (rule: %.0f mph or more)", "gust figure")
		check("min_temp", r.MinTempF, lo, false, "low of %.0f°F (rule: %.0f°F or lower)", "temperature")
		check("max_temp", r.MaxTempF, hi, true, "high of %.0f°F (rule: %.0f°F or higher)", "temperature")
	}
	if r.LightningAlertMinutes != nil {
		switch cov := coverage(d.LightningSamples, d.LightningExpected); {
		case d.LightningAlertMin != nil && *d.LightningAlertMin >= *r.LightningAlertMinutes:
			met = append(met, Reason{Rule: "lightning", Source: SourceGLM,
				Detail: fmt.Sprintf("%d min of lightning within 10 miles (rule: %d min or more)", *d.LightningAlertMin, *r.LightningAlertMinutes)})
		case d.LightningSamples == 0:
			missing = append(missing, Reason{Rule: "coverage", Source: SourceGLM, Detail: "no lightning status was recorded"})
		case cov < MinCoverage:
			missing = append(missing, Reason{Rule: "coverage", Source: SourceGLM,
				Detail: fmt.Sprintf("%d of %d lightning samples (%d%%, below %d%%)", d.LightningSamples, d.LightningExpected, pct(cov), pct(MinCoverage))})
		}
	}
	if r.NWSSeverity != nil {
		for _, a := range d.Alerts {
			if rankSeverity(a.Severity) <= rankSeverity(*r.NWSSeverity) {
				met = append(met, Reason{Rule: "nws_alert", Source: SourceNWS,
					Detail: fmt.Sprintf("%s in force (%s; rule: %s or worse)", a.Event, a.Severity, *r.NWSSeverity)})
			}
		}
	}
	switch {
	case len(met) > 0:
		return Verdict{Flag: FlagWeatherDay, Reasons: met}
	case !complete:
		return Verdict{Flag: FlagUnknown, Reasons: append([]Reason{{Rule: "in_progress", Detail: "the day is not over"}}, missing...)}
	case len(missing) > 0:
		return Verdict{Flag: FlagUnknown, Reasons: missing}
	}
	return Verdict{Flag: FlagNone, Reasons: []Reason{}}
}

func pct(v float64) int { return int(math.Round(v * 100)) }

// ── A day as its stored rows ─────────────────────────────────────────

// DayRow is one row of site_days: one source's figures for a closed day.
// The satellite lightning is a row of its own (source goes-glm) that holds
// the minutes; the alerts are repeated on every row of the day.
type DayRow struct {
	Source              string
	Timezone            string
	RainIn, RainHours   *float64
	MaxWindMph          *float64
	MaxGustMph          *float64
	MinTempF, MaxTempF  *float64
	LightningAlertMin   *int
	LightningCautionMin *int
	Samples             int
	ExpectedSamples     int
	Alerts              []DayAlert
}

// Rows is a day as the rows it is stored as.
func (d Day) Rows() []DayRow {
	alerts := d.Alerts
	if alerts == nil {
		alerts = []DayAlert{}
	}
	var out []DayRow
	for _, s := range d.Sources {
		out = append(out, DayRow{Source: s.Source, Timezone: d.Timezone, RainIn: s.RainIn, RainHours: s.RainHours,
			MaxWindMph: s.MaxWindMph, MaxGustMph: s.MaxGustMph, MinTempF: s.MinTempF, MaxTempF: s.MaxTempF,
			Samples: s.Samples, ExpectedSamples: s.ExpectedSamples, Alerts: alerts})
	}
	if d.LightningExpected > 0 {
		out = append(out, DayRow{Source: SourceGLM, Timezone: d.Timezone,
			LightningAlertMin: d.LightningAlertMin, LightningCautionMin: d.LightningCautionMin,
			Samples: d.LightningSamples, ExpectedSamples: d.LightningExpected, Alerts: alerts})
	}
	return out
}

// DayOfRows is the day its stored rows describe: what Summarise answered
// when the day was closed. rows are one day's, all of one timezone.
func DayOfRows(day string, tz *time.Location, rows []DayRow) Day {
	if tz == nil {
		tz = time.UTC
	}
	out := Day{Day: day, Timezone: tz.String()}
	out.From, out.To, _ = DayBounds(day, tz)
	for _, r := range rows {
		if len(r.Alerts) > len(out.Alerts) {
			out.Alerts = r.Alerts
		}
		if r.Source == SourceGLM {
			out.LightningAlertMin, out.LightningCautionMin = r.LightningAlertMin, r.LightningCautionMin
			out.LightningSamples, out.LightningExpected = r.Samples, r.ExpectedSamples
			continue
		}
		out.Sources = append(out.Sources, DaySource{Source: r.Source, Kind: KindOfSource(r.Source),
			RainIn: r.RainIn, RainHours: r.RainHours, MaxWindMph: r.MaxWindMph, MaxGustMph: r.MaxGustMph,
			MinTempF: r.MinTempF, MaxTempF: r.MaxTempF, Samples: r.Samples, ExpectedSamples: r.ExpectedSamples})
	}
	sort.Slice(out.Sources, func(a, b int) bool {
		sa, sb := out.Sources[a], out.Sources[b]
		if ra, rb := Rank(sa.Source), Rank(sb.Source); ra != rb {
			return ra < rb
		}
		return sa.Source < sb.Source
	})
	return out
}
