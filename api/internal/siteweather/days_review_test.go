package siteweather

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Review fixes to day summaries and weather days (DAN-577). These figures
// are evidence in delay disputes: a wrong number, or "no weather" said of a
// day that was not watched, is the worst outcome.

// station is one NWS report ending at at: rain is the station's
// precipitationLastHour (nil when it gave none).
func station(at time.Time, rain *float64) Reading {
	r := Reading{LocationID: 7, Source: "nws:KMSY", Kind: KindObserved, ObservedAt: at, Status: StatusOK, TempF: fp(70)}
	if rain != nil {
		r.PrecipIn, r.PrecipIntervalS = rain, i32(3600)
	}
	return r
}

func flagOf(d Day, r Rules) string { return Evaluate(d, r, true).Flag }

// 1. A day with nothing recorded, or too little, is unknown whatever the
// rules are, an alert-only rule included; a rule met by data that exists
// still flags it.
func TestNothingRecordedIsUnknownWhateverTheRules(t *testing.T) {
	alertOnly := Rules{NWSSeverity: sp("Severe")}
	from, to, _ := DayBounds("2026-07-01", nil)

	empty := Summarise(nil, nil, "2026-07-01", nil)
	if v := Evaluate(empty, alertOnly, true); v.Flag != FlagUnknown || len(v.Reasons) == 0 || v.Reasons[0].Rule != "coverage" {
		t.Errorf("nothing recorded, alert rule only = %+v, want unknown", v)
	}
	thin := Summarise(every(from, from.Add(10*15*time.Minute), StepModel, func(at time.Time) Reading { return model(at) }), nil, "2026-07-01", nil)
	for name, r := range map[string]Rules{"alert only": alertOnly, "low temperature only": {MinTempF: fp(20)}, "lightning only": {LightningAlertMinutes: ip(30)}} {
		if f := flagOf(thin, r); f != FlagUnknown {
			t.Errorf("10 of 96 samples, %s: %s, want unknown", name, f)
		}
	}
	full := Summarise(every(from, to, StepModel, func(at time.Time) Reading { return model(at) }), nil, "2026-07-01", nil)
	if f := flagOf(full, alertOnly); f != FlagNone {
		t.Errorf("a fully recorded quiet day, alert rule only: %s, want none", f)
	}
	// An alert met with nothing else recorded still flags the day.
	at := from.Add(10 * time.Hour)
	warned := Summarise(nil, []AlertSpan{{ID: "w", Event: "Severe Thunderstorm Warning", Severity: "Severe", Onset: &at, FirstSeen: at, LastSeen: at.Add(time.Hour)}}, "2026-07-01", nil)
	if v := Evaluate(warned, alertOnly, true); v.Flag != FlagWeatherDay {
		t.Errorf("a Severe alert seen, nothing else recorded = %+v", v)
	}
	// A rule met on thin evidence flags the day, and says how thin.
	gusty := Summarise(every(from, from.Add(4*15*time.Minute), StepModel, func(at time.Time) Reading { return model(at, func(r *Reading) { r.GustMph = fp(41) }) }), nil, "2026-07-01", nil)
	v := Evaluate(gusty, Rules{GustMph: fp(30)}, true)
	if v.Flag != FlagWeatherDay || v.Reasons[0].Coverage == nil || *v.Reasons[0].Coverage != 0.04 || !strings.Contains(v.Reasons[0].Detail, "4 of 96") {
		t.Errorf("a 41 mph gust in 4 of 96 samples = %+v", v)
	}
}

// 3. Each source is judged on its own; the reason names the source and
// its kind; primary is the best source with enough samples.
func TestEverySourceIsJudgedOnItsOwn(t *testing.T) {
	from, to, _ := DayBounds("2026-07-01", nil)
	dryModel := every(from, to, StepModel, func(at time.Time) Reading { return model(at) })
	// The model is dry all day; the station 8 miles away measured 0.40 in.
	rows := append([]Reading{}, dryModel...)
	rows = append(rows, every(from.Add(-7*time.Minute), to.Add(-7*time.Minute), time.Hour, func(at time.Time) Reading {
		v := 0.0
		if at.Hour() == 14 {
			v = 0.40
		}
		return station(at, &v)
	})...)
	d := Summarise(rows, nil, "2026-07-01", nil)
	v := Evaluate(d, Rules{RainIn: fp(0.10)}, true)
	if v.Flag != FlagWeatherDay || len(v.Reasons) != 1 || v.Reasons[0].Source != "nws:KMSY" || v.Reasons[0].Kind != KindObserved ||
		!strings.Contains(v.Reasons[0].Detail, "measured") {
		t.Fatalf("a measured 0.40 in beside a dry model = %+v", v)
	}
	// The model meeting it says it is a model.
	wetModel := Summarise(every(from, to, StepModel, func(at time.Time) Reading { return model(at, func(r *Reading) { r.PrecipIn = fp(0.01) }) }), nil, "2026-07-01", nil)
	if v := Evaluate(wetModel, Rules{RainIn: fp(0.10)}, true); v.Reasons[0].Kind != KindModel || !strings.Contains(v.Reasons[0].Detail, "(model;") {
		t.Errorf("a wet model = %+v", v)
	}

	// Primary is the best-ranked source with enough samples, not the best
	// with any sample: a model with 40 of 96 gives way to a full station.
	thinModel := every(from, from.Add(40*StepModel), StepModel, func(at time.Time) Reading { return model(at) })
	fullStation := every(from.Add(-7*time.Minute), to.Add(-7*time.Minute), time.Hour, func(at time.Time) Reading { return station(at, fp(0)) })
	d = Summarise(append(append([]Reading{}, thinModel...), fullStation...), nil, "2026-07-01", nil)
	if p := d.Primary(); p == nil || p.Source != "nws:KMSY" {
		t.Errorf("primary = %+v, want the station", p)
	}
	if v := Evaluate(d, Rules{RainIn: fp(0.10)}, true); v.Flag != FlagNone {
		t.Errorf("a dry, fully covered station beside a thin model = %+v, want none", v)
	}
	if p := Summarise(thinModel, nil, "2026-07-01", nil).Primary(); p != nil {
		t.Errorf("primary of a day with only 40 of 96 samples = %+v, want none", p)
	}
}

// 4. A station that reports "the last hour" every 20 minutes counts each
// clock hour once: a 0.5 in shower is 0.5 in, not 1.0.
func TestTwentyMinuteStationShowerCountsOnce(t *testing.T) {
	from, to, _ := DayBounds("2026-07-01", nil)
	shower := from.Add(10*time.Hour + 52*time.Minute) // 0.5 in at 10:52
	var rows []Reading
	for at := from.Add(15 * time.Minute); !at.After(to); at = at.Add(20 * time.Minute) { // :15, :35, :55
		v := 0.0
		if shower.After(at.Add(-time.Hour)) && !shower.After(at) { // a rolling hour
			v = 0.5
		}
		rows = append(rows, station(at, &v))
	}
	d := Summarise(rows, nil, "2026-07-01", nil)
	s := d.Sources[0]
	if s.RainIn == nil || *s.RainIn != 0.5 || *s.RainHours != 1 {
		t.Errorf("a 0.5 in shower at a 20-minute station = %v in over %v h, want 0.5 over 1", deref(s.RainIn), deref(s.RainHours))
	}
	if s.RainSamples != 24 || s.RainExpected != 24 {
		t.Errorf("rain hours = %d of %d, want 24 of 24", s.RainSamples, s.RainExpected)
	}

	// An hourly METAR station at :53 with a SPECI at :20 in the shower hour:
	// the SPECI is not the hour's report.
	var metar []Reading
	for at := from.Add(-7 * time.Minute); !at.After(to); at = at.Add(time.Hour) {
		v := 0.0
		if at.Hour() == 10 {
			v = 0.30
		}
		if at.After(from) || at.Equal(from.Add(-7*time.Minute)) {
			metar = append(metar, station(at, &v))
		}
	}
	metar = append(metar, station(from.Add(10*time.Hour+20*time.Minute), fp(0.25)))
	m := Summarise(metar, nil, "2026-07-01", nil).Sources[0]
	if *m.RainIn != 0.30 || m.RainSamples != 24 || m.RainExpected != 24 {
		t.Errorf("hourly METARs with a SPECI = %v in, %d of %d rain hours", deref(m.RainIn), m.RainSamples, m.RainExpected)
	}
}

// 4. A station that gives a precipitation value in only 3 hours of 24 has
// 3 of 24 rain hours: the rain rule is unknown, never "none".
func TestStationRainCoverageIsItsOwn(t *testing.T) {
	from, to, _ := DayBounds("2026-07-01", nil)
	rows := every(from.Add(-7*time.Minute), to.Add(-7*time.Minute), time.Hour, func(at time.Time) Reading {
		if h := at.Hour(); h == 3 || h == 9 || h == 15 {
			return station(at, fp(0))
		}
		return station(at, nil)
	})
	d := Summarise(rows, nil, "2026-07-01", nil)
	s := d.Sources[0]
	if s.Samples != 24 || s.RainSamples != 3 || s.RainExpected != 24 {
		t.Fatalf("station = %d samples, %d of %d rain hours; want 24, 3 of 24", s.Samples, s.RainSamples, s.RainExpected)
	}
	v := Evaluate(d, Rules{RainIn: fp(0.10)}, true)
	if v.Flag != FlagUnknown || !strings.Contains(v.Reasons[0].Detail, "rain") {
		t.Errorf("rain reported in 3 hours of 24 = %+v, want unknown", v)
	}
	// The same station judged on gusts is fully covered.
	if f := flagOf(d, Rules{MaxTempF: fp(95)}); f != FlagNone {
		t.Errorf("temperature rule on a fully covered station: %s", f)
	}
}

// 4. One sample that says it covers an hour never moves the buckets of the
// others: the model's 96 quarter hours of 0.01 in are 0.96 in over 24 h.
func TestOneSamplesIntervalDoesNotMoveTheRainSteps(t *testing.T) {
	from, to, _ := DayBounds("2026-07-01", nil)
	rows := every(from, to, StepModel, func(at time.Time) Reading { return model(at, func(r *Reading) { r.PrecipIn = fp(0.01) }) })
	rows[len(rows)-1].PrecipIntervalS = i32(3600)
	s := Summarise(rows, nil, "2026-07-01", nil).Sources[0]
	if *s.RainIn != 0.96 || *s.RainHours != 24 || s.RainSamples != 96 || s.RainExpected != 96 {
		t.Errorf("model rain = %v in over %v h, %d of %d steps", deref(s.RainIn), deref(s.RainHours), s.RainSamples, s.RainExpected)
	}
}

// 7. An alert first seen today with an onset days ago does not mark the
// earlier days the recorder never observed; it does mark a day it did.
func TestAlertOnsetBeforeTheRecorderSawIt(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	d1From, d1To, _ := DayBounds("2026-07-01", chicago)
	d3From, _, _ := DayBounds("2026-07-03", chicago)
	onset := d1From.Add(6 * time.Hour)
	seen := d3From.Add(9 * time.Hour)
	alerts := []AlertSpan{{LocationID: 7, ID: "fw", Event: "Flood Warning", Severity: "Severe", Onset: &onset, FirstSeen: seen, LastSeen: seen.Add(2 * time.Hour)}}
	rows := every(d3From, d3From.Add(24*time.Hour), StepModel, func(at time.Time) Reading { return model(at) })

	if a := Summarise(rows, alerts, "2026-07-01", chicago).Alerts; len(a) != 0 {
		t.Errorf("an unobserved day before the alert was first seen has %+v", a)
	}
	if a := Summarise(rows, alerts, "2026-07-03", chicago).Alerts; len(a) != 1 {
		t.Errorf("the day it was seen: %+v", a)
	}
	// The recorder was running on 07-01: the onset counts there.
	watched := append(append([]Reading{}, rows...), every(d1From, d1To, StepModel, func(at time.Time) Reading { return model(at) })...)
	if a := Summarise(watched, alerts, "2026-07-01", chicago).Alerts; len(a) != 1 || !a[0].From.Equal(onset) {
		t.Errorf("an observed day after the onset: %+v", a)
	}
	// A filled-in reading is not the recorder watching.
	filled := every(d1From, d1To, StepModel, func(at time.Time) Reading {
		r := model(at)
		r.Source, r.Backfilled = SourceBackfillModel, true
		return r
	})
	if a := Summarise(append(append([]Reading{}, rows...), filled...), alerts, "2026-07-01", chicago).Alerts; len(a) != 0 {
		t.Errorf("a day with only filled-in readings has %+v", a)
	}
}

// 5. A closed day that has rows stored after it was closed is closed again
// on the next pass, with one query per pass; a restart rewrites nothing
// that has not changed; and the stored day reads exactly as the one worked
// out from the samples.
func TestChangedDaysAreClosedAgain(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	store := newFakeStore()
	from, to, _ := DayBounds("2026-07-01", chicago)
	ctx := context.Background()
	// The model missed 10:00 to 14:00.
	for _, r := range every(from, to, StepModel, func(at time.Time) Reading { return model(at) }) {
		if r.ObservedAt.After(from.Add(10*time.Hour)) && !r.ObservedAt.After(from.Add(14*time.Hour)) {
			continue
		}
		_, _ = store.InsertObservation(ctx, r)
	}
	site := Site{LocationID: 7, Timezone: "America/Chicago"}
	other := Site{LocationID: 8, Timezone: "America/Chicago"}
	j := closer(store, site, other)
	j.Tick(ctx, to.Add(2*time.Hour))
	if m, ok := store.day(7, "2026-07-01", SourceOpenMeteo); !ok || m.Samples != 80 {
		t.Fatalf("closed day = %+v (%v)", m, ok)
	}
	if store.changedQueries != 1 {
		t.Errorf("%d queries for two locations in one pass, want 1", store.changedQueries)
	}
	writes := store.dayWrites

	// A restart: nothing changed, nothing rewritten.
	closer(store, site, other).Tick(ctx, to.Add(3*time.Hour))
	j.Tick(ctx, to.Add(3*time.Hour+15*time.Minute))
	if store.dayWrites != writes {
		t.Errorf("%d day writes after a restart with nothing new, want %d", store.dayWrites, writes)
	}

	// The gap is filled in later, with 0.60 in of rain: the next pass closes
	// the day again.
	for _, r := range every(from.Add(10*time.Hour), from.Add(14*time.Hour), StepModel, func(at time.Time) Reading {
		r := model(at, func(r *Reading) { r.PrecipIn = fp(0.0375) })
		r.Source, r.Backfilled = SourceBackfillModel, true
		return r
	}) {
		_, _ = store.InsertObservation(ctx, r)
	}
	j.Tick(ctx, to.Add(5*time.Hour))
	b, ok := store.day(7, "2026-07-01", SourceBackfillModel)
	if !ok || b.Samples != 16 || b.RainIn == nil || *b.RainIn != 0.6 {
		t.Fatalf("the filled-in source of the closed day = %+v (%v)", b, ok)
	}
	if store.dayWrites != writes+1 {
		t.Errorf("%d day writes, want %d", store.dayWrites, writes+1)
	}

	// Stored and worked out from the samples agree, figures and flag.
	rows, alerts, _ := store.Stored(ctx, 7, from, to)
	fresh := Summarise(rows, alerts, "2026-07-01", chicago)
	var stored []DayRow
	for _, src := range []string{SourceOpenMeteo, SourceBackfillModel} {
		r, _ := store.day(7, "2026-07-01", src)
		stored = append(stored, r)
	}
	back := DayOfRows("2026-07-01", chicago, stored)
	if !reflect.DeepEqual(back.Sources, fresh.Sources) {
		t.Errorf("stored sources differ from the samples':\n got  %+v\n want %+v", back.Sources, fresh.Sources)
	}
	for _, r := range []Rules{DefaultRules(), {RainIn: fp(0.5)}, {NWSSeverity: sp("Minor")}} {
		if a, b := Evaluate(back, r, true), Evaluate(fresh, r, true); !reflect.DeepEqual(a, b) {
			t.Errorf("rules %+v: stored %+v, from the samples %+v", r, a, b)
		}
	}
}

func TestClosable(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, chicago)
		if err != nil {
			t.Fatal(err)
		}
		return v.UTC()
	}
	for _, c := range []struct {
		now, day string
		want     bool
	}{
		{"2026-07-02 01:45", "2026-07-01", false}, // before 02:00 local
		{"2026-07-02 02:00", "2026-07-01", true},
		{"2026-07-02 02:00", "2026-07-02", false}, // today
		{"2026-07-02 01:45", "2026-06-30", true},  // the day before yesterday
		{"2026-07-09 09:00", "2026-07-02", true},  // 7 days back
		{"2026-07-09 09:00", "2026-07-01", false}, // 8
		{"2026-03-08 03:00", "2026-03-07", true},  // 02:00 does not exist this night
		{"2026-11-01 01:30", "2026-10-31", false}, // 01:30 happens twice; neither is 02:00
		{"2026-11-01 02:00", "2026-10-31", true},
	} {
		if got := closable(at(c.now), chicago, c.day); got != c.want {
			t.Errorf("at %s, %s closable = %v, want %v", c.now, c.day, got, c.want)
		}
	}
}

// 6. A year of samples is cut into days in one pass.
func TestDaySlicesIsOnePass(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	first := "2026-01-01"
	var spans [][2]time.Time
	day := first
	for i := 0; i < 366; i++ {
		f, to, _ := DayBounds(day, chicago)
		spans = append(spans, [2]time.Time{f, to})
		day = NextDay(day)
	}
	var rows []Reading
	for at := spans[0][0].Add(-time.Hour); !at.After(spans[len(spans)-1][1].Add(time.Hour)); at = at.Add(StepModel) {
		rows = append(rows, model(at), glm(at, 0, 0))
	}
	before := daySliceSteps.Load()
	slices := DaySlices(rows, spans)
	moves := daySliceSteps.Load() - before
	if moves > int64(2*len(rows)) {
		t.Errorf("%d index moves for %d rows over %d days: not one pass", moves, len(rows), len(spans))
	}
	for i, sp := range spans {
		want := 0
		for _, r := range rows {
			if r.ObservedAt.After(sp[0].Add(-RainKeySlack)) && !r.ObservedAt.After(sp[1].Add(RainKeySlack)) {
				want++
			}
		}
		if len(slices[i]) != want {
			t.Fatalf("day %d: %d rows, want %d", i, len(slices[i]), want)
		}
		if i%30 != 0 {
			continue
		}
		// The slice summarises exactly as all the rows do.
		d := spans[i][0].In(chicago).Format("2006-01-02")
		if a, b := Summarise(slices[i], nil, d, chicago), Summarise(rows, nil, d, chicago); !reflect.DeepEqual(a, b) {
			t.Fatalf("%s from its slice differs from all rows", d)
		}
	}
}

func ip(v int) *int       { return &v }
func sp(v string) *string { return &v }
