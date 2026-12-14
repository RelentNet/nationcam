package siteweather

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync/atomic"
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
	// RainIn is the rain total. For a station that reports "the last hour"
	// (an NWS station), one report per clock hour is summed: the one nearest
	// the top of the hour (stationRain). Other sources sum their steps.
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
	// RainSamples is how many of the span's rain steps (clock hours for a
	// station, the source's step otherwise) have a rain figure; RainExpected
	// how many rain steps the span has. A sample whose precipitation is null
	// is a sample but not a rain sample: the rain rule is judged on these.
	RainSamples  int
	RainExpected int
}

// RainCoverage is the share of the rain steps with a rain figure, 0 to 1.
func (s DaySource) RainCoverage() float64 { return coverage(s.RainSamples, s.RainExpected) }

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

// Primary is the source whose figures stand for the day: the best-ranked
// one (Precedence, a source filled in later after those recorded) that has
// at least MinCoverage of its samples. nil when none has: the day then has no
// figures to show as its own. Evaluate does not judge by it alone: it judges
// every source on its own.
func (d Day) Primary() *DaySource {
	for i := range d.Sources {
		if d.Sources[i].Coverage() >= MinCoverage {
			return &d.Sources[i]
		}
	}
	return nil
}

// observedOn says whether the recorder took a good sample of its own (not
// one filled in later) in (from, to]: the recorder was running then.
func observedOn(rows []Reading, from, to time.Time) bool {
	for _, r := range rows {
		if r.Status == StatusOK && !FilledLater(r) && r.ObservedAt.After(from) && !r.ObservedAt.After(to) {
			return true
		}
	}
	return false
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

// RainKeySlack is how far from the top of a clock hour a station's report
// may be and still be that hour's rain report (stationRain). Rows this far
// either side of a span are read for it: Stored reads them.
const RainKeySlack = 10 * time.Minute

// SummariseSpan is Summarise for a part of a day: (from, to]. rows may hold
// more than the span; the rain of a station also reads its reports up to
// RainKeySlack either side.
//
// An alert counts from its onset only when the recorder took a sample of its
// own on the local day being summarised (it was running, so the alert was
// looked for); otherwise from the later of its onset and when the recorder
// first saw it, so an alert first seen today never marks an earlier day the
// recorder did not observe.
func SummariseSpan(rows []Reading, alerts []AlertSpan, day string, tz *time.Location, from, to time.Time) Day {
	if tz == nil {
		tz = time.UTC
	}
	out := Day{Day: day, Timezone: tz.String(), From: from, To: to}
	if !to.After(from) {
		return out
	}

	lanes := map[string][]Reading{}
	inSpan := map[string]bool{}
	for _, r := range rows {
		if !r.ObservedAt.After(from.Add(-RainKeySlack)) || r.ObservedAt.After(to.Add(RainKeySlack)) {
			continue
		}
		lane := laneOf(r.Source)
		lanes[lane] = append(lanes[lane], r)
		if r.ObservedAt.After(from) && !r.ObservedAt.After(to) {
			inSpan[lane] = true
		}
	}
	for lane, rs := range lanes {
		if !inSpan[lane] {
			continue // only the slack either side: not a source of this span
		}
		if lane == SourceGLM {
			out.LightningExpected = steps(from, to, StepModel)
			seen := map[int]bool{}
			alertMin, cautionMin := 0, 0
			for _, r := range rs {
				if r.Status != StatusOK || !r.ObservedAt.After(from) || r.ObservedAt.After(to) {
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

	// Was the recorder running on the local day? (Not the working hours: the
	// alerts are looked for all day.)
	dayFrom, dayTo, ok := DayBounds(day, tz)
	if !ok {
		dayFrom, dayTo = from, to
	}
	observed := observedOn(rows, dayFrom, dayTo)

	// One line for each event and severity: the NWS reissues a product under
	// a new id and the two overlap.
	type key struct{ event, severity string }
	merged := map[key]*DayAlert{}
	for _, a := range alerts {
		begins, until := a.FirstSeen, a.LastSeen.Add(AlertSeenGrace)
		if a.Onset != nil && (observed || a.Onset.After(begins)) {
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
	in := func(r Reading) bool { return r.ObservedAt.After(from) && !r.ObservedAt.After(to) }
	// The lane's source id: the one with the most good samples (an NWS lane
	// can hold two stations when the nearest one changed), the first by name
	// on a tie. A lane of gap rows only keeps its own id.
	count := map[string]int{}
	for _, r := range rows {
		if !in(r) {
			continue
		}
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
	for _, r := range rows {
		if r.Status != StatusOK || !in(r) {
			continue
		}
		seen[bucket(from, r.ObservedAt, step)] = true
		out.MaxWindMph = maxOf(out.MaxWindMph, r.WindMph)
		out.MaxGustMph = maxOf(out.MaxGustMph, r.GustMph)
		out.MaxTempF = maxOf(out.MaxTempF, r.TempF)
		out.MinTempF = minOf(out.MinTempF, r.TempF)
	}
	out.Samples = len(seen)
	if step == StepStation {
		stationRain(rows, from, to, &out)
	} else {
		stepRain(rows, from, to, step, &out)
	}
	return out
}

// stationRain sums a station's rain: one report per clock hour.
//
// An NWS station's precipitation is "the last hour", a rolling hour ending
// at the report. Summing every report counts the same rain again whenever a
// station reports more often than hourly. So each clock hour of the span,
// (H-1h, H], is represented by the single report nearest its end H, and only
// one within RainKeySlack (10 minutes) of it; the earlier report wins a tie.
// That is right for both kinds of station:
//   - an hourly METAR station files its routine report at :51 to :59, so
//     its report is the hour's, and the SPECIs between are left out;
//   - a station reporting every 20 minutes (:15/:35/:55, :00/:20/:40, …)
//     always has exactly one report in the 20 minutes around the hour (two
//     only exactly at -10 and +10, and the tie takes the earlier).
//
// Either way the counted reports are 60 minutes apart, so their rolling
// hours follow each other with no overlap and no gap: nothing is counted
// twice. A report whose precipitation is null is not a rain report: the hour
// then has no rain figure and does not count towards RainSamples, so a
// station that reports rain in 3 hours of 24 has 3 of 24, not a dry day.
func stationRain(rows []Reading, from, to time.Time, out *DaySource) {
	type pick struct {
		off time.Duration
		in  float64
	}
	picks := map[int64]pick{}
	for _, r := range rows {
		if r.Status != StatusOK || r.PrecipIn == nil {
			continue
		}
		top := r.ObservedAt.Add(30 * time.Minute).Truncate(time.Hour)
		off := r.ObservedAt.Sub(top)
		if off.Abs() > RainKeySlack || !top.After(from) || top.After(to) {
			continue
		}
		have, ok := picks[top.Unix()]
		if !ok || off.Abs() < have.off.Abs() || (off.Abs() == have.off.Abs() && off < have.off) {
			picks[top.Unix()] = pick{off, *r.PrecipIn}
		}
	}
	for t := from.Truncate(time.Hour).Add(time.Hour); !t.After(to); t = t.Add(time.Hour) {
		out.RainExpected++
	}
	out.RainSamples = len(picks)
	if len(picks) == 0 {
		return
	}
	total, wet := 0.0, 0
	for _, p := range picks {
		total += p.in
		if p.in > 0 {
			wet++
		}
	}
	total, hours := round4(total), float64(wet)
	out.RainIn, out.RainHours = &total, &hours
}

// stepRain sums the rain of a source whose samples each cover their own
// step (the model's 15 minutes): each step once, with the largest amount
// offered for it. The step is the lane's own (StepOf), fixed before anything
// is summed: what a single sample says about its interval never moves the
// buckets under the others.
func stepRain(rows []Reading, from, to time.Time, step time.Duration, out *DaySource) {
	out.RainExpected = steps(from, to, step)
	rain := map[int]float64{}
	for _, r := range rows {
		if r.Status != StatusOK || r.PrecipIn == nil || !r.ObservedAt.After(from) || r.ObservedAt.After(to) {
			continue
		}
		b := bucket(from, r.ObservedAt, step)
		if v, ok := rain[b]; !ok || *r.PrecipIn > v {
			rain[b] = *r.PrecipIn
		}
	}
	out.RainSamples = len(rain)
	if len(rain) == 0 {
		return
	}
	total, wet := 0.0, 0
	for _, v := range rain {
		total += v
		if v > 0 {
			wet++
		}
	}
	total = round4(total)
	hours := round4(float64(wet) * step.Hours())
	out.RainIn, out.RainHours = &total, &hours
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
	Rule     string   `json:"rule" enum:"rain,gust,min_temp,max_temp,lightning,nws_alert,coverage,in_progress" doc:"The rule that was met; or coverage (too little was recorded to judge a rule, or the day) or in_progress (the day is not over)"`
	Source   string   `json:"source,omitempty" doc:"The source the figure came from"`
	Kind     string   `json:"kind,omitempty" enum:"observed,model,reanalysis" doc:"What that source's readings are: observed (measured), model (a weather model's value, not a measurement) or reanalysis"`
	Coverage *float64 `json:"coverage,omitempty" minimum:"0" maximum:"1" doc:"For a met weather or lightning rule, the share of the steps that source has a figure for, so a rule met on thin evidence shows as such"`
	Detail   string   `json:"detail" doc:"In words" example:"0.42 in of rain from open-meteo (model; rain for 96 of 96 steps, 100%) (rule: 0.10 in or more)"`
}

// Verdict is whether a day is a weather day under some rules. It is worked
// out when it is asked for and never stored.
type Verdict struct {
	Flag    string   `json:"flag" enum:"weather_day,none,unknown" doc:"weather_day: a rule was met by a source that has the figure. none: no rule was met by any source, and enough was recorded to say so. unknown: no rule was met, but too little was recorded, or the day is not over, to say that none would have been"`
	Reasons []Reason `json:"reasons" doc:"For weather_day, each rule that was met, by each source that met it. For unknown, what is missing. Empty for none"`
}

// kindWord is a kind as the reasons say it.
func kindWord(kind string) string {
	switch kind {
	case KindObserved:
		return "measured"
	case KindModel:
		return "model"
	}
	return kind
}

// Evaluate judges a day by a set of rules. complete false says the day (or
// its working hours) is not over.
//
// Every source is judged on its own. A rule met by any source's figure makes
// a weather day, however few samples that source has (more samples could
// only add to a total, raise a maximum or lower a minimum); the reason names
// the source, what kind of reading it is and its coverage. A rule counts as
// not met only when some source has the figure for at least MinCoverage of
// its steps (for rain: of the steps with a rain figure) and none met it.
//
// "none" also needs at least one source (weather or lightning) with
// MinCoverage of its samples: a day with nothing recorded, or too little, is
// unknown whatever the rules are, an alert-only rule included (the recorder
// does not store when it looked for alerts and found none, so a day it was
// not running cannot be told from a quiet one).
func Evaluate(d Day, r Rules, complete bool) Verdict {
	met, missing := []Reason{}, []Reason{}

	weather := func(rule string, limit *float64, atLeast bool, figure func(DaySource) *float64,
		cover func(DaySource) (int, int), unit, noun string, say func(have, limit float64) string) {
		if limit == nil {
			return
		}
		judged, hit := false, false
		var thin []string
		for _, s := range d.Sources {
			have := figure(s)
			n, e := cover(s)
			c := coverage(n, e)
			if have != nil && ((atLeast && *have >= *limit) || (!atLeast && *have <= *limit)) {
				hit = true
				cv := round2(c)
				met = append(met, Reason{Rule: rule, Source: s.Source, Kind: s.Kind, Coverage: &cv,
					Detail: fmt.Sprintf("%s from %s (%s; %s for %d of %d %s, %d%%)", say(*have, *limit), s.Source, kindWord(s.Kind), noun, n, e, unit, pct(c))})
				continue
			}
			if have != nil && c >= MinCoverage {
				judged = true
				continue
			}
			thin = append(thin, fmt.Sprintf("%s %d of %d", s.Source, n, e))
		}
		switch {
		case hit || judged:
		case len(d.Sources) == 0:
			missing = append(missing, Reason{Rule: "coverage", Detail: rule + ": no weather reading was recorded"})
		default:
			missing = append(missing, Reason{Rule: "coverage", Detail: fmt.Sprintf("%s: no source had %s for %d%% of its %s (%s)",
				rule, noun, pct(MinCoverage), unit, strings.Join(thin, ", "))})
		}
	}
	samples := func(s DaySource) (int, int) { return s.Samples, s.ExpectedSamples }
	rains := func(s DaySource) (int, int) { return s.RainSamples, s.RainExpected }
	weather("rain", r.RainIn, true, func(s DaySource) *float64 { return s.RainIn }, rains, "steps", "rain",
		func(h, l float64) string { return fmt.Sprintf("%.2f in of rain (rule: %.2f in or more)", h, l) })
	weather("gust", r.GustMph, true, func(s DaySource) *float64 { return s.MaxGustMph }, samples, "samples", "a reading",
		func(h, l float64) string { return fmt.Sprintf("gust of %.0f mph (rule: %.0f mph or more)", h, l) })
	weather("min_temp", r.MinTempF, false, func(s DaySource) *float64 { return s.MinTempF }, samples, "samples", "a reading",
		func(h, l float64) string { return fmt.Sprintf("low of %.0f°F (rule: %.0f°F or lower)", h, l) })
	weather("max_temp", r.MaxTempF, true, func(s DaySource) *float64 { return s.MaxTempF }, samples, "samples", "a reading",
		func(h, l float64) string { return fmt.Sprintf("high of %.0f°F (rule: %.0f°F or higher)", h, l) })

	lightningCov := coverage(d.LightningSamples, d.LightningExpected)
	if r.LightningAlertMinutes != nil {
		switch {
		case d.LightningAlertMin != nil && *d.LightningAlertMin >= *r.LightningAlertMinutes:
			cv := round2(lightningCov)
			met = append(met, Reason{Rule: "lightning", Source: SourceGLM, Kind: KindObserved, Coverage: &cv,
				Detail: fmt.Sprintf("%d min of lightning within 10 miles (rule: %d min or more) from %s (satellite; %d of %d samples, %d%%)",
					*d.LightningAlertMin, *r.LightningAlertMinutes, SourceGLM, d.LightningSamples, d.LightningExpected, pct(lightningCov))})
		case d.LightningSamples == 0:
			missing = append(missing, Reason{Rule: "coverage", Source: SourceGLM, Detail: "no lightning status was recorded"})
		case lightningCov < MinCoverage:
			missing = append(missing, Reason{Rule: "coverage", Source: SourceGLM,
				Detail: fmt.Sprintf("%d of %d lightning samples (%d%%, below %d%%)", d.LightningSamples, d.LightningExpected, pct(lightningCov), pct(MinCoverage))})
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

	// Was enough recorded at all to call the day quiet?
	covered := d.LightningExpected > 0 && lightningCov >= MinCoverage
	var thin []string
	for _, s := range d.Sources {
		if s.Coverage() >= MinCoverage {
			covered = true
		}
		thin = append(thin, fmt.Sprintf("%s %d of %d (%d%%)", s.Source, s.Samples, s.ExpectedSamples, pct(s.Coverage())))
	}
	if !covered {
		if d.LightningExpected > 0 {
			thin = append(thin, fmt.Sprintf("%s %d of %d (%d%%)", SourceGLM, d.LightningSamples, d.LightningExpected, pct(lightningCov)))
		}
		why := Reason{Rule: "coverage", Detail: "nothing was recorded"}
		if len(thin) > 0 {
			why.Detail = fmt.Sprintf("no source has %d%% of its samples: %s", pct(MinCoverage), strings.Join(thin, ", "))
		}
		missing = append([]Reason{why}, missing...)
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

func round2(v float64) float64 { return math.Round(v*100) / 100 }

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
	RainSamples         int
	RainExpected        int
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
			Samples: s.Samples, ExpectedSamples: s.ExpectedSamples, RainSamples: s.RainSamples, RainExpected: s.RainExpected,
			Alerts: alerts})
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
			MinTempF: r.MinTempF, MaxTempF: r.MaxTempF, Samples: r.Samples, ExpectedSamples: r.ExpectedSamples,
			RainSamples: r.RainSamples, RainExpected: r.RainExpected})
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

// ── Many days from one read ──────────────────────────────────────────

// DaySlices cuts rows sorted by ObservedAt into the rows each span needs:
// (from - RainKeySlack, to + RainKeySlack], what SummariseSpan reads. The
// spans must be in order and not go backwards; neighbouring ones may share
// the slack. It is one pass over rows whatever the number of spans (two
// indexes that only move forward), and each slice shares rows' memory.
func DaySlices(rows []Reading, spans [][2]time.Time) [][]Reading {
	out := make([][]Reading, len(spans))
	lo, hi, moves := 0, 0, int64(0)
	for i, sp := range spans {
		from, to := sp[0].Add(-RainKeySlack), sp[1].Add(RainKeySlack)
		for lo < len(rows) && !rows[lo].ObservedAt.After(from) {
			lo++
			moves++
		}
		if hi < lo {
			hi = lo
		}
		for hi < len(rows) && !rows[hi].ObservedAt.After(to) {
			hi++
			moves++
		}
		out[i] = rows[lo:hi:hi]
	}
	daySliceSteps.Add(moves)
	return out
}

// daySliceSteps counts the index moves DaySlices makes: what the test reads
// to see it is one pass. Not used for anything else.
var daySliceSteps atomic.Int64
