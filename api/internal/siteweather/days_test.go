package siteweather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// ── The store's half of closing a day ────────────────────────────────

func (s *fakeStore) Stored(_ context.Context, loc int32, from, to time.Time) ([]Reading, []AlertSpan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var rows []Reading
	for _, r := range s.rows {
		if r.LocationID == loc && r.ObservedAt.After(from) && !r.ObservedAt.After(to) {
			rows = append(rows, r)
		}
	}
	sort.Slice(rows, func(a, b int) bool { return rows[a].ObservedAt.Before(rows[b].ObservedAt) })
	var spans []AlertSpan
	for _, a := range s.spans {
		if a.LocationID == loc {
			spans = append(spans, a)
		}
	}
	return rows, spans, nil
}

// WriteDay applies the upsert's rule: a stored row is replaced only by one
// with at least as many samples.
func (s *fakeStore) WriteDay(_ context.Context, loc int32, d Day) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failDay {
		return errors.New("database is down")
	}
	s.dayWrites++
	if s.days == nil {
		s.days = map[string]DayRow{}
	}
	for _, r := range d.Rows() {
		key := fmt.Sprintf("%d|%s|%s", loc, d.Day, r.Source)
		if have, ok := s.days[key]; ok && r.Samples < have.Samples {
			continue
		}
		s.days[key] = r
	}
	return nil
}

func (s *fakeStore) day(loc int32, day, source string) (DayRow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.days[fmt.Sprintf("%d|%s|%s", loc, day, source)]
	return r, ok
}

// ── Helpers ──────────────────────────────────────────────────────────

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	tz, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("zone %s: %v", name, err)
	}
	return tz
}

// model is one good model sample ending at at.
func model(at time.Time, mut ...func(*Reading)) Reading {
	r := Reading{LocationID: 7, Source: SourceOpenMeteo, Kind: KindModel, ObservedAt: at, Status: StatusOK,
		TempF: fp(60), WindMph: fp(5), GustMph: fp(9), PrecipIn: fp(0), PrecipIntervalS: i32(900)}
	for _, m := range mut {
		m(&r)
	}
	return r
}

// every is a sample of a source at each step in (from, to].
func every(from, to time.Time, step time.Duration, make func(time.Time) Reading) []Reading {
	var out []Reading
	for at := from.Add(step); !at.After(to); at = at.Add(step) {
		out = append(out, make(at))
	}
	return out
}

func glm(at time.Time, alertMin, cautionMin int16) Reading {
	return Reading{LocationID: 7, Source: SourceGLM, Kind: KindObserved, ObservedAt: at, Status: StatusOK,
		LightningStatus: "clear", LightningAlertMin: &alertMin, LightningCautionMin: &cautionMin}
}

// ── The local day ────────────────────────────────────────────────────

// A day is midnight to midnight on the location's own clock: 23 hours on
// the day the clocks go forward, 25 on the day they go back, and the number
// of samples a full day has follows.
func TestADayIsTheLocationsOwnDay(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	for day, want := range map[string]struct {
		hours          float64
		model, station int
	}{
		"2026-07-01": {24, 96, 24},
		"2026-03-08": {23, 92, 23},  // clocks forward
		"2026-11-01": {25, 100, 25}, // clocks back
	} {
		from, to, ok := DayBounds(day, chicago)
		if !ok || to.Sub(from).Hours() != want.hours {
			t.Errorf("%s is %v hours long, want %v", day, to.Sub(from).Hours(), want.hours)
		}
		// A sample every quarter hour for three days around it, and a station
		// every hour: the day takes exactly its own.
		rows := every(from.Add(-24*time.Hour), to.Add(24*time.Hour), 15*time.Minute, func(at time.Time) Reading { return model(at) })
		rows = append(rows, every(from.Add(-24*time.Hour), to.Add(24*time.Hour), time.Hour, func(at time.Time) Reading {
			r := model(at)
			r.Source, r.Kind, r.PrecipIntervalS = "nws:KMSY", KindObserved, i32(3600)
			return r
		})...)
		d := Summarise(rows, nil, day, chicago)
		if d.Timezone != "America/Chicago" || len(d.Sources) != 2 {
			t.Fatalf("%s: %+v", day, d)
		}
		m, s := d.Sources[0], d.Sources[1]
		if m.Source != SourceOpenMeteo || m.Samples != want.model || m.ExpectedSamples != want.model {
			t.Errorf("%s model: %d of %d samples, want %d of %d", day, m.Samples, m.ExpectedSamples, want.model, want.model)
		}
		if s.Source != "nws:KMSY" || s.Kind != KindObserved || s.Samples != want.station || s.ExpectedSamples != want.station {
			t.Errorf("%s station: %d of %d samples, want %d of %d", day, s.Samples, s.ExpectedSamples, want.station, want.station)
		}
	}
	if _, _, ok := DayBounds("2026-02-30", chicago); ok {
		t.Error("30 February is a day")
	}
}

// A sample belongs to the time it ends at: the one taken at midnight closes
// the day before, the next one opens the day. Nothing is counted twice and
// nothing from the neighbouring days leaks in.
func TestSummariseCutsTheDayAtLocalMidnight(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	from, to, _ := DayBounds("2026-07-01", chicago) // 05:00Z to 05:00Z
	rain := func(in float64) func(*Reading) { return func(r *Reading) { r.PrecipIn = fp(in) } }
	rows := []Reading{
		model(from, rain(9), func(r *Reading) { r.TempF, r.GustMph = fp(-40), fp(99) }),    // 00:00: yesterday's
		model(from.Add(15*time.Minute), rain(0.03), func(r *Reading) { r.TempF = fp(51) }), // today's first
		model(from.Add(12*time.Hour), rain(0.07), func(r *Reading) { r.TempF, r.GustMph = fp(88), fp(31) }),
		model(to, rain(0.25), func(r *Reading) { r.WindMph = fp(22) }),                                    // midnight: today's last
		model(to.Add(15*time.Minute), rain(9), func(r *Reading) { r.TempF, r.GustMph = fp(140), fp(99) }), // tomorrow's
		{LocationID: 7, Source: SourceOpenMeteo, Kind: KindModel, ObservedAt: from.Add(time.Hour), Status: StatusFailed, Error: ReasonTimeout},
	}
	d := Summarise(rows, nil, "2026-07-01", chicago)
	if len(d.Sources) != 1 {
		t.Fatalf("sources = %+v", d.Sources)
	}
	s := d.Sources[0]
	if s.Samples != 3 || s.ExpectedSamples != 96 {
		t.Errorf("samples = %d of %d, want 3 of 96 (a gap row is not a sample)", s.Samples, s.ExpectedSamples)
	}
	// 0.03 + 0.07 + 0.25: exactly 0.35, not a hair under.
	if s.RainIn == nil || *s.RainIn != 0.35 || s.RainHours == nil || *s.RainHours != 0.75 {
		t.Errorf("rain = %v in over %v h, want 0.35 over 0.75", deref(s.RainIn), deref(s.RainHours))
	}
	if *s.MinTempF != 51 || *s.MaxTempF != 88 || *s.MaxGustMph != 31 || *s.MaxWindMph != 22 {
		t.Errorf("min %v max %v gust %v wind %v", *s.MinTempF, *s.MaxTempF, *s.MaxGustMph, *s.MaxWindMph)
	}
	if got := s.Coverage(); got != 3.0/96 {
		t.Errorf("coverage = %v", got)
	}

	// The same rows in another zone are another day: nothing is assumed
	// about the server's or the archive's clock.
	utc := Summarise(rows, nil, "2026-07-01", nil)
	if utc.Timezone != "UTC" || utc.Sources[0].Samples != 3 || *utc.Sources[0].MinTempF != -40 {
		t.Errorf("UTC day = %+v", utc.Sources[0])
	}
}

func deref(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

// A source that gave no figure leaves it unknown, never zero; two samples in
// one step are one sample; an NWS station that reports "the last hour" every
// 20 minutes counts each hour once; a lane of two stations is one source.
func TestSummariseFiguresPerSource(t *testing.T) {
	from, to, _ := DayBounds("2026-07-01", nil)
	station := func(id string, at time.Time, rain *float64) Reading {
		return Reading{LocationID: 7, Source: PrefixNWS + id, Kind: KindObserved, ObservedAt: at, Status: StatusOK,
			TempF: fp(70), PrecipIn: rain, PrecipIntervalS: i32(3600)}
	}
	rows := []Reading{
		// Hour 1: three reports of the last hour's rain; the hour counts once.
		station("KMSY", from.Add(20*time.Minute), fp(0.10)),
		station("KMSY", from.Add(40*time.Minute), fp(0.30)),
		station("KMSY", from.Add(60*time.Minute), fp(0.20)),
		// Hour 3, from the station the location had before.
		station("KNEW", from.Add(150*time.Minute), fp(0.05)),
		// A model that never says anything about rain or wind.
		{LocationID: 7, Source: SourceOpenMeteo, Kind: KindModel, ObservedAt: from.Add(15 * time.Minute), Status: StatusOK, TempF: fp(64)},
		{LocationID: 7, Source: SourceOpenMeteo, Kind: KindModel, ObservedAt: from.Add(16 * time.Minute), Status: StatusOK, TempF: fp(65)},
		// Filled in later: its own source, after the ones recorded at the time.
		{LocationID: 7, Source: PrefixBackfill + SourceOpenMeteo, Kind: KindModel, ObservedAt: from.Add(30 * time.Minute), Status: StatusOK, Backfilled: true, TempF: fp(1)},
	}
	d := Summarise(rows, nil, "2026-07-01", nil)
	var names []string
	for _, s := range d.Sources {
		names = append(names, s.Source)
	}
	if !reflect.DeepEqual(names, []string{SourceOpenMeteo, "nws:KMSY", PrefixBackfill + SourceOpenMeteo}) {
		t.Fatalf("sources = %v", names)
	}
	m, n := d.Sources[0], d.Sources[1]
	if m.Samples != 2 || m.RainIn != nil || m.RainHours != nil || m.MaxGustMph != nil || m.MaxWindMph != nil {
		t.Errorf("model = %+v, want 2 samples (15 and 16 minutes are two steps) and no rain or wind figure", m)
	}
	if n.Samples != 2 || n.ExpectedSamples != 24 || *n.RainIn != 0.35 || *n.RainHours != 2 {
		t.Errorf("station = %d of %d samples, %v in over %v h; want 2 of 24, 0.35 in over 2 h", n.Samples, n.ExpectedSamples, deref(n.RainIn), deref(n.RainHours))
	}
	if p := d.Primary(); p == nil || p.Source != SourceOpenMeteo {
		t.Errorf("primary = %+v", p)
	}
	if d.LightningAlertMin != nil || d.LightningSamples != 0 || d.LightningExpected != 0 {
		t.Errorf("lightning with no satellite row = %+v", d)
	}
	_ = to
}

func TestSummariseLightningAndAlerts(t *testing.T) {
	from, to, _ := DayBounds("2026-07-01", nil)
	rows := []Reading{
		glm(from, 15, 15), // yesterday's last quarter hour
		glm(from.Add(15*time.Minute), 4, 15),
		glm(from.Add(30*time.Minute), 15, 15),
		glm(from.Add(30*time.Minute), 15, 15), // the same sample offered twice
		Gap(Site{LocationID: 7}, SourceGLM, KindObserved, from.Add(45*time.Minute), ReasonFeedStale),
		glm(to, 2, 3),
	}
	at := func(h int) *time.Time { t := from.Add(time.Duration(h) * time.Hour); return &t }
	alerts := []AlertSpan{
		{ID: "a", Event: "Flood Watch", Severity: "Moderate", Onset: at(-30), Ends: at(-20), FirstSeen: *at(-30), LastSeen: *at(-21)}, // over before the day
		{ID: "b", Event: "Tornado Warning", Severity: "Extreme", FirstSeen: *at(10), LastSeen: *at(11)},
		{ID: "c", Event: "Heat Advisory", Severity: "Minor", Onset: at(-2), Ends: at(5), FirstSeen: *at(-3), LastSeen: *at(4)}, // began yesterday
		{ID: "d", Event: "Heat Advisory", Severity: "Minor", Onset: at(4), Ends: at(9), FirstSeen: *at(4), LastSeen: *at(9)},   // reissued
		{ID: "e", Event: "Gale Warning", Severity: "Severe", Onset: at(24), FirstSeen: *at(23), LastSeen: *at(26)},             // begins at midnight: tomorrow's
	}
	d := Summarise(rows, alerts, "2026-07-01", nil)
	if d.LightningAlertMin == nil || *d.LightningAlertMin != 21 || *d.LightningCautionMin != 33 || d.LightningSamples != 3 || d.LightningExpected != 96 {
		t.Errorf("lightning = %v alert min, %v caution min, %d of %d samples; want 21, 33, 3 of 96",
			*d.LightningAlertMin, *d.LightningCautionMin, d.LightningSamples, d.LightningExpected)
	}
	if len(d.Alerts) != 2 || d.Alerts[0].Event != "Tornado Warning" || d.Alerts[1].Event != "Heat Advisory" {
		t.Fatalf("alerts = %+v", d.Alerts)
	}
	if h := d.Alerts[1]; !h.From.Equal(*at(-2)) || !h.To.Equal(*at(9)) {
		t.Errorf("the reissued advisory runs %v to %v", h.From, h.To)
	}
	// Gap rows only: the lane was sampled, nothing is known.
	g := Summarise([]Reading{Gap(Site{LocationID: 7}, SourceGLM, KindObserved, from.Add(time.Hour), ReasonFeedStale)}, nil, "2026-07-01", nil)
	if g.LightningAlertMin != nil || g.LightningSamples != 0 || g.LightningExpected != 96 || g.Empty() {
		t.Errorf("gap rows only = %+v", g)
	}
	if !Summarise(nil, nil, "2026-07-01", nil).Empty() {
		t.Error("a day with nothing stored is not empty")
	}
}

// ── Rules ────────────────────────────────────────────────────────────

func TestDefaultRulesAndValidation(t *testing.T) {
	def := DefaultRules()
	if *def.RainIn != 0.10 || *def.GustMph != 30 || *def.LightningAlertMinutes != 30 || *def.NWSSeverity != "Severe" ||
		def.MinTempF != nil || def.MaxTempF != nil || def.Hours != nil {
		t.Errorf("defaults = %+v", def)
	}
	if f, p := def.Validate(); f != "" {
		t.Errorf("the defaults do not pass their own check: %s %s", f, p)
	}
	ip, sp := func(v int) *int { return &v }, func(v string) *string { return &v }
	for field, r := range map[string]Rules{
		"rain_in":                 {RainIn: fp(0)},
		"gust_mph":                {GustMph: fp(201)},
		"min_temp_f":              {MinTempF: fp(-81)},
		"max_temp_f":              {MaxTempF: fp(151)},
		"lightning_alert_minutes": {LightningAlertMinutes: ip(1441)},
		"nws_severity":            {NWSSeverity: sp("Bad")},
		"hours.from":              {RainIn: fp(1), Hours: &Hours{From: "7am", To: "17:00"}},
		"hours.to":                {RainIn: fp(1), Hours: &Hours{From: "17:00", To: "07:00"}},
		"rules":                   {Hours: &Hours{From: "07:00", To: "17:00"}},
	} {
		if got, _ := r.Validate(); got != field {
			t.Errorf("%+v: refused for %q, want %q", r, got, field)
		}
	}
	if f, _ := (Rules{MinTempF: fp(90), MaxTempF: fp(40)}).Validate(); f != "min_temp_f" {
		t.Errorf("a low above the high is accepted (%q)", f)
	}
	if f, p := (Rules{MinTempF: fp(20), MaxTempF: fp(100), Hours: &Hours{From: "00:00", To: "24:00"}}).Validate(); f != "" {
		t.Errorf("good rules refused: %s %s", f, p)
	}
}

// full is a day in which every source has all its samples.
func fullDay(mut ...func(*Reading)) Day {
	from, to, _ := DayBounds("2026-07-01", nil)
	rows := every(from, to, 15*time.Minute, func(at time.Time) Reading { return model(at, mut...) })
	rows = append(rows, every(from, to, 15*time.Minute, func(at time.Time) Reading { return glm(at, 0, 0) })...)
	return Summarise(rows, nil, "2026-07-01", nil)
}

func rules(v Verdict) []string {
	out := []string{}
	for _, r := range v.Reasons {
		out = append(out, r.Rule)
	}
	return out
}

func TestEvaluateFlagsADay(t *testing.T) {
	def := DefaultRules()

	quiet := Evaluate(fullDay(), def, true)
	if quiet.Flag != FlagNone || len(quiet.Reasons) != 0 {
		t.Errorf("a fully recorded quiet day = %+v", quiet)
	}

	wet := fullDay(func(r *Reading) { r.PrecipIn = fp(0.01) }) // 96 x 0.01
	v := Evaluate(wet, def, true)
	if v.Flag != FlagWeatherDay || !reflect.DeepEqual(rules(v), []string{"rain"}) || v.Reasons[0].Source != SourceOpenMeteo ||
		v.Reasons[0].Detail != "0.96 in of rain (rule: 0.10 in or more)" {
		t.Errorf("wet day = %+v", v)
	}

	// Exactly on the line counts.
	from, to, _ := DayBounds("2026-07-01", nil)
	line := every(from, to, 15*time.Minute, func(at time.Time) Reading { return model(at) })
	line[3].PrecipIn, line[40].PrecipIn, line[5].GustMph = fp(0.03), fp(0.07), fp(30)
	if v := Evaluate(Summarise(line, nil, "2026-07-01", nil), Rules{RainIn: fp(0.10), GustMph: fp(30)}, true); !reflect.DeepEqual(rules(v), []string{"rain", "gust"}) {
		t.Errorf("0.03 + 0.07 in against 0.10, and a 30 mph gust against 30: %+v", v)
	}

	// Temperature rules, both ways.
	if v := Evaluate(fullDay(), Rules{MinTempF: fp(60), MaxTempF: fp(95)}, true); !reflect.DeepEqual(rules(v), []string{"min_temp"}) {
		t.Errorf("a 60 degree day against a 60 degree low rule = %+v", v)
	}
	if v := Evaluate(fullDay(), Rules{MinTempF: fp(32), MaxTempF: fp(60)}, true); !reflect.DeepEqual(rules(v), []string{"max_temp"}) {
		t.Errorf("a 60 degree day against a 60 degree high rule = %+v", v)
	}

	// Lightning and alerts.
	storm := fullDay()
	n := 45
	storm.LightningAlertMin = &n
	storm.Alerts = []DayAlert{{Event: "Flood Advisory", Severity: "Minor"}, {Event: "Severe Thunderstorm Warning", Severity: "Severe"}}
	if v := Evaluate(storm, def, true); v.Flag != FlagWeatherDay || !reflect.DeepEqual(rules(v), []string{"lightning", "nws_alert"}) ||
		!strings.Contains(v.Reasons[1].Detail, "Severe Thunderstorm Warning") {
		t.Errorf("storm day = %+v", v)
	}
}

// A day with too few samples is never said to have had no weather: it is
// unknown, with what is missing. A rule that was met still makes a weather
// day, however little else was recorded.
func TestEvaluateNeverSaysNoneOnThinEvidence(t *testing.T) {
	def := DefaultRules()
	from, to, _ := DayBounds("2026-07-01", nil)
	sparse := func(n int, mut ...func(*Reading)) Day {
		rows := every(from, from.Add(time.Duration(n)*15*time.Minute), 15*time.Minute, func(at time.Time) Reading { return model(at, mut...) })
		rows = append(rows, every(from, to, 15*time.Minute, func(at time.Time) Reading { return glm(at, 0, 0) })...)
		return Summarise(rows, nil, "2026-07-01", nil)
	}

	thin := Evaluate(sparse(71), def, true) // 71 of 96 = 74%
	if thin.Flag != FlagUnknown || !reflect.DeepEqual(rules(thin), []string{"coverage"}) ||
		thin.Reasons[0].Detail != "71 of 96 samples from open-meteo (74%, below 75%)" {
		t.Errorf("74%% coverage = %+v", thin)
	}
	if enough := Evaluate(sparse(72), def, true); enough.Flag != FlagNone { // 72 of 96 = 75%
		t.Errorf("75%% coverage = %+v", enough)
	}
	if met := Evaluate(sparse(10, func(r *Reading) { r.GustMph = fp(44) }), def, true); met.Flag != FlagWeatherDay || !reflect.DeepEqual(rules(met), []string{"gust"}) {
		t.Errorf("a 44 mph gust in a thinly recorded day = %+v", met)
	}

	// Nothing recorded at all.
	if v := Evaluate(Summarise(nil, nil, "2026-07-01", nil), def, true); v.Flag != FlagUnknown || len(v.Reasons) != 2 {
		t.Errorf("an unrecorded day = %+v", v)
	}
	// The source has its samples but never gave the figure the rule reads.
	if v := Evaluate(fullDay(func(r *Reading) { r.PrecipIn = nil }), def, true); v.Flag != FlagUnknown || !strings.Contains(v.Reasons[0].Detail, "no rain figure") {
		t.Errorf("no rain figure = %+v", v)
	}
	// The lightning feed was down most of the day.
	rows := every(from, to, 15*time.Minute, func(at time.Time) Reading { return model(at) })
	rows = append(rows, glm(from.Add(time.Hour), 0, 0))
	if v := Evaluate(Summarise(rows, nil, "2026-07-01", nil), def, true); v.Flag != FlagUnknown || v.Reasons[0].Source != SourceGLM {
		t.Errorf("lightning thin = %+v", v)
	}
	// ... which does not matter to an account with no lightning rule.
	if v := Evaluate(Summarise(rows, nil, "2026-07-01", nil), Rules{RainIn: fp(0.1)}, true); v.Flag != FlagNone {
		t.Errorf("no lightning rule = %+v", v)
	}
	// A day that is not over is unknown until a rule is met.
	if v := Evaluate(fullDay(), def, false); v.Flag != FlagUnknown || v.Reasons[0].Rule != "in_progress" {
		t.Errorf("a day in progress = %+v", v)
	}
	if v := Evaluate(fullDay(func(r *Reading) { r.GustMph = fp(50) }), def, false); v.Flag != FlagWeatherDay {
		t.Errorf("a day in progress with a 50 mph gust = %+v", v)
	}
}

// Working hours: only that part of the day is judged, on the location's own
// clock, also on the days the clocks change.
func TestRulesWorkingHours(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	r := Rules{RainIn: fp(0.10), Hours: &Hours{From: "07:00", To: "17:00"}}
	for day, wantFrom := range map[string]string{
		"2026-07-01": "2026-07-01T12:00:00Z", // CDT
		"2026-03-08": "2026-03-08T12:00:00Z", // the clocks went forward at 02:00: 07:00 is CDT
		"2026-11-01": "2026-11-01T13:00:00Z", // the clocks went back at 02:00: 07:00 is CST
		"2026-12-01": "2026-12-01T13:00:00Z",
	} {
		from, to, ok := r.Window(day, chicago)
		if !ok || from.UTC().Format(time.RFC3339) != wantFrom || to.Sub(from) != 10*time.Hour {
			t.Errorf("%s: %v to %v (%v)", day, from.UTC(), to.UTC(), to.Sub(from))
		}
	}
	// Whole day, and to midnight.
	if from, to, _ := (Rules{}).Window("2026-03-08", chicago); to.Sub(from) != 23*time.Hour {
		t.Errorf("no hours on the short day: %v", to.Sub(from))
	}
	if from, to, _ := (Rules{Hours: &Hours{From: "22:00", To: "24:00"}}).Window("2026-07-01", chicago); to.Sub(from) != 2*time.Hour {
		t.Errorf("22:00 to 24:00: %v", to.Sub(from))
	}

	// Rain before work does not make a weather day; rain during it does.
	dayFrom, dayTo, _ := DayBounds("2026-07-01", chicago)
	rows := every(dayFrom, dayTo, 15*time.Minute, func(at time.Time) Reading { return model(at) })
	rows[10].PrecipIn = fp(2) // 02:45 local
	from, to, _ := r.Window("2026-07-01", chicago)
	night := SummariseSpan(rows, nil, "2026-07-01", chicago, from, to)
	if s := night.Sources[0]; s.Samples != 40 || s.ExpectedSamples != 40 || *s.RainIn != 0 {
		t.Errorf("working hours = %d of %d samples, %v in", s.Samples, s.ExpectedSamples, *s.RainIn)
	}
	if v := Evaluate(night, r, true); v.Flag != FlagNone {
		t.Errorf("rain at 02:45, work from 07:00: %+v", v)
	}
	if v := Evaluate(Summarise(rows, nil, "2026-07-01", chicago), Rules{RainIn: fp(0.10)}, true); v.Flag != FlagWeatherDay {
		t.Errorf("the same day with no hours: %+v", v)
	}
	rows[40].PrecipIn = fp(0.5) // 10:15 local
	if v := Evaluate(SummariseSpan(rows, nil, "2026-07-01", chicago, from, to), r, true); v.Flag != FlagWeatherDay {
		t.Errorf("rain at 10:15, work from 07:00: %+v", v)
	}
}

func TestADayRoundTripsThroughItsRows(t *testing.T) {
	d := fullDay(func(r *Reading) { r.PrecipIn = fp(0.01) })
	d.Alerts = []DayAlert{{Event: "Heat Advisory", Severity: "Minor", From: d.From, To: d.To}}
	back := DayOfRows(d.Day, nil, d.Rows())
	if !reflect.DeepEqual(back, d) {
		t.Errorf("round trip:\n got  %+v\n want %+v", back, d)
	}
	if rows := d.Rows(); len(rows) != 2 || rows[1].Source != SourceGLM || rows[1].Samples != 96 || len(rows[0].Alerts) != 1 {
		t.Errorf("rows = %+v", rows)
	}
}

// ── Closing a day, on a fake clock ───────────────────────────────────

func TestDaysToClose(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, chicago)
		if err != nil {
			t.Fatal(err)
		}
		return v.UTC()
	}
	for _, c := range []struct {
		now, last string
		want      []string
	}{
		{"2026-07-02 01:45", "2026-06-30", nil},                    // before 02:00 local
		{"2026-07-02 02:00", "2026-06-30", []string{"2026-07-01"}}, // the first pass after 02:00
		{"2026-07-02 02:15", "2026-07-01", nil},                    // already closed
		{"2026-07-02 23:45", "2026-07-01", nil},
		{"2026-07-05 09:00", "2026-07-01", []string{"2026-07-02", "2026-07-03", "2026-07-04"}}, // the server was down for days
		{"2026-07-02 02:00", "", []string{"2026-06-25", "2026-06-26", "2026-06-27", "2026-06-28", "2026-06-29", "2026-06-30", "2026-07-01"}},
		{"2026-03-08 03:00", "2026-03-06", []string{"2026-03-07"}}, // 02:00 does not exist this night
		{"2026-11-01 01:30", "2026-10-30", nil},                    // 01:30 happens twice; neither is 02:00
		{"2026-11-01 02:00", "2026-10-30", []string{"2026-10-31"}},
	} {
		if got := daysToClose(at(c.now), chicago, c.last); !reflect.DeepEqual(got, c.want) {
			t.Errorf("at %s, last closed %q: %v, want %v", c.now, c.last, got, c.want)
		}
	}
}

// closer is a recorder with no upstream at all: a pass only closes days.
func closer(store *fakeStore, sites ...Site) *Job {
	return &Job{Store: store, ListSites: func(context.Context) ([]Site, []Uncovered, error) { return sites, nil, nil }}
}

func TestTheRecorderClosesYesterdayAfterTwoLocal(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	store := newFakeStore()
	site := Site{LocationID: 7, Lat: 29.95, Lng: -90.07, Timezone: "America/Chicago"}
	unknownZone := Site{LocationID: 8, Lat: 29.95, Lng: -90.07}
	from, to, _ := DayBounds("2026-07-01", chicago)
	seed := func(loc int32, n int) {
		for _, r := range every(from, from.Add(time.Duration(n)*15*time.Minute), 15*time.Minute, func(at time.Time) Reading { return model(at) }) {
			r.LocationID = loc
			if _, err := store.InsertObservation(context.Background(), r); err != nil {
				t.Fatal(err)
			}
		}
	}
	seed(7, 96)
	seed(8, 96)
	lightningRow := glm(from.Add(time.Hour), 7, 9)
	if _, err := store.InsertObservation(context.Background(), lightningRow); err != nil {
		t.Fatal(err)
	}
	store.spans = []AlertSpan{{LocationID: 7, ID: "x", Event: "Heat Advisory", Severity: "Minor", FirstSeen: from.Add(time.Hour), LastSeen: from.Add(2 * time.Hour)}}
	rowsBefore := len(store.rows)

	j := closer(store, site, unknownZone)
	ctx := context.Background()

	// 01:45 on the 2nd, local: too early.
	j.Tick(ctx, to.Add(105*time.Minute))
	if store.dayWrites != 0 {
		t.Fatalf("a day was closed before 02:00 local")
	}
	// 02:00: the day before is closed, once.
	j.Tick(ctx, to.Add(2*time.Hour))
	m, ok := store.day(7, "2026-07-01", SourceOpenMeteo)
	if !ok || m.Samples != 96 || m.ExpectedSamples != 96 || m.Timezone != "America/Chicago" || *m.MaxTempF != 60 || len(m.Alerts) != 1 {
		t.Fatalf("closed day = %+v (%v)", m, ok)
	}
	if g, ok := store.day(7, "2026-07-01", SourceGLM); !ok || *g.LightningAlertMin != 7 || g.Samples != 1 || g.ExpectedSamples != 96 {
		t.Errorf("closed lightning row = %+v (%v)", g, ok)
	}
	if _, ok := store.day(8, "2026-07-01", SourceOpenMeteo); ok {
		t.Errorf("a location with no known timezone had a day closed under a guessed zone")
	}
	if _, ok := store.day(7, "2026-07-02", SourceOpenMeteo); ok {
		t.Errorf("today was closed")
	}
	wrote := store.dayWrites
	if wrote != 1 {
		t.Errorf("%d days written, want 1 (the six days before hold nothing)", wrote)
	}
	// Later passes the same day write nothing more.
	j.Tick(ctx, to.Add(2*time.Hour+15*time.Minute))
	j.Tick(ctx, to.Add(20*time.Hour))
	if store.dayWrites != wrote {
		t.Errorf("the day was written again by a later pass (%d writes)", store.dayWrites)
	}
	// Closing a day writes site_days and nothing else.
	if len(store.rows) != rowsBefore {
		t.Errorf("closing a day changed the samples: %d rows, were %d", len(store.rows), rowsBefore)
	}

	// A restart (a second server): the same day is offered again and the
	// stored rows are the same.
	snapshot := func() string {
		b, _ := json.Marshal(store.days)
		return string(b)
	}
	before := snapshot()
	closer(store, site).Tick(ctx, to.Add(3*time.Hour))
	if store.dayWrites != wrote+1 || snapshot() != before {
		t.Errorf("a second closing changed the stored day")
	}

	// A server that sees fewer samples never makes a closed day poorer.
	store.mu.Lock()
	n := 0
	for k, r := range store.rows {
		if r.LocationID == 7 && r.Source == SourceOpenMeteo && n < 50 {
			delete(store.rows, k)
			n++
		}
	}
	store.mu.Unlock()
	closer(store, site).Tick(ctx, to.Add(4*time.Hour))
	if m, _ := store.day(7, "2026-07-01", SourceOpenMeteo); m.Samples != 96 {
		t.Errorf("a closed day of 96 samples was overwritten with %d", m.Samples)
	}
}

func TestAFailedCloseIsTriedAgain(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	store := newFakeStore()
	from, to, _ := DayBounds("2026-07-01", chicago)
	if _, err := store.InsertObservation(context.Background(), model(from.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	j := closer(store, Site{LocationID: 7, Timezone: "America/Chicago"})
	store.failDay = true
	j.Tick(context.Background(), to.Add(2*time.Hour))
	if _, ok := store.day(7, "2026-07-01", SourceOpenMeteo); ok {
		t.Fatal("a failed write stored a day")
	}
	store.failDay = false
	j.Tick(context.Background(), to.Add(2*time.Hour+15*time.Minute))
	if m, ok := store.day(7, "2026-07-01", SourceOpenMeteo); !ok || m.Samples != 1 {
		t.Errorf("the next pass did not close the day: %+v (%v)", m, ok)
	}
}
