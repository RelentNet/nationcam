package siteweather

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var linkDay = time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)

// at is a time on the test day, UTC.
func at(h, m, s int) time.Time {
	return linkDay.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(s)*time.Second)
}

func fp(v float64) *float64 { return &v }

func okRow(loc int32, source string, t time.Time, temp float64) Reading {
	kind := KindModel
	if strings.Contains(source, "nws") || strings.HasPrefix(source, PrefixStation) {
		kind = KindObserved
	}
	return Reading{LocationID: loc, Source: source, Kind: kind, ObservedAt: t, Status: StatusOK, TempF: fp(temp)}
}

func gapRow(loc int32, source string, t time.Time) Reading {
	return Reading{LocationID: loc, Source: source, Kind: KindModel, ObservedAt: t, Status: StatusFailed, Error: ReasonTimeout}
}

func glmRow(loc int32, t time.Time, status string) Reading {
	return Reading{LocationID: loc, Source: SourceGLM, Kind: KindObserved, ObservedAt: t, Status: StatusOK, LightningStatus: status}
}

// here is a camera that has stood at location 7 since before the test day.
var here = Placements{Current: 7, Stays: []Stay{{LocationID: 7, From: linkDay.Add(-48 * time.Hour)}}}

func one(t *testing.T, frame time.Time, p Placements, obs []Reading, alerts []AlertSpan) Linked {
	t.Helper()
	got := Link([]time.Time{frame}, p, obs, alerts)
	if len(got) != 1 {
		t.Fatalf("Link gave %d answers for one frame", len(got))
	}
	return got[0]
}

// describe is a frame's weather readings as "source@offset", in order, with
// a "*" on the primary one.
func describe(l Linked) string {
	var parts []string
	for _, r := range l.Readings {
		s := fmt.Sprintf("%s@%s", r.Source, r.Offset)
		if l.Primary != nil && l.Primary.Source == r.Source && l.Primary.ObservedAt.Equal(r.ObservedAt) {
			s += "*"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

// The tolerance is inclusive, to the second, and a sample from after the
// photo is never used.
func TestLinkTolerances(t *testing.T) {
	obs := []Reading{
		okRow(7, SourceOpenMeteo, at(14, 0, 0), 61),
		okRow(7, "nws:KMSY", at(13, 53, 0), 60),
		glmRow(7, at(14, 0, 0), "caution"),
		// Later samples: never the conditions of an earlier photo.
		okRow(7, SourceOpenMeteo, at(16, 0, 0), 99),
		okRow(7, "nws:KMSY", at(16, 0, 0), 99),
		glmRow(7, at(16, 0, 0), "alert"),
	}
	for _, tc := range []struct {
		name      string
		frame     time.Time
		want      string
		lightning bool
	}{
		{"the same second", at(14, 0, 0), "open-meteo@0s* nws:KMSY@7m0s", true},
		{"one second before the model sample", at(13, 59, 59), "nws:KMSY@6m59s*", false},
		{"model at exactly 20 minutes", at(14, 20, 0), "open-meteo@20m0s* nws:KMSY@27m0s", true},
		{"model one second past 20 minutes", at(14, 20, 1), "nws:KMSY@27m1s*", false},
		{"station at exactly 75 minutes", at(15, 8, 0), "nws:KMSY@1h15m0s*", false},
		{"station one second past 75 minutes", at(15, 8, 1), "", false},
		{"one second before every sample", at(13, 52, 59), "", false},
	} {
		l := one(t, tc.frame, here, obs, nil)
		if got := describe(l); got != tc.want {
			t.Errorf("%s: readings = %q, want %q", tc.name, got, tc.want)
		}
		if (l.Lightning != nil) != tc.lightning {
			t.Errorf("%s: lightning = %v, want present %v", tc.name, l.Lightning, tc.lightning)
		}
		for _, r := range append(append([]LinkedReading{}, l.Readings...), l.Unavailable...) {
			if r.Offset < 0 || r.ObservedAt.After(tc.frame) {
				t.Errorf("%s: a sample from after the photo was used: %+v", tc.name, r)
			}
		}
		if tc.want == "" && !tc.lightning && (l.Found() || l.Why != WhyNotRecorded || l.Primary != nil) {
			t.Errorf("%s: nothing was in tolerance, got %+v", tc.name, l)
		}
	}
}

// A camera photographing every minute: every photo gets the quarter-hour
// sample at or before it, with the true offset, and never the next one.
func TestLinkOneMinuteLane(t *testing.T) {
	var obs []Reading
	for q := 0; q < 96; q++ {
		obs = append(obs, okRow(7, SourceOpenMeteo, linkDay.Add(time.Duration(q)*15*time.Minute), float64(q)))
		obs = append(obs, glmRow(7, linkDay.Add(time.Duration(q)*15*time.Minute), "clear"))
	}
	frames := make([]time.Time, 1440)
	for m := range frames {
		frames[m] = linkDay.Add(time.Duration(m) * time.Minute)
	}
	got := Link(frames, here, obs, nil)
	if len(got) != 1440 {
		t.Fatalf("%d answers for 1440 frames", len(got))
	}
	for m, l := range got {
		if l.Primary == nil || l.Lightning == nil {
			t.Fatalf("minute %d: %+v", m, l)
		}
		wantOffset := time.Duration(m%15) * time.Minute
		if l.Primary.Offset != wantOffset || *l.Primary.TempF != float64(m/15) || l.Lightning.Offset != wantOffset {
			t.Fatalf("minute %d: reading for %s, offset %s, temp %v; want offset %s, temp %d",
				m, l.Primary.ObservedAt.Format("15:04"), l.Primary.Offset, *l.Primary.TempF, wantOffset, m/15)
		}
	}
	// 14:07 says "the reading for 14:00, 7 minutes before".
	if l := got[14*60+7]; !l.Primary.ObservedAt.Equal(at(14, 0, 0)) || l.Primary.Offset != 7*time.Minute {
		t.Errorf("14:07 = %s, %s", l.Primary.ObservedAt, l.Primary.Offset)
	}
}

// A camera moved to another site keeps the old site's conditions on its old
// photos; photos older than its first stay get nothing (never where it
// stands now, which may be another site, even another account's); a time
// between stays is not known and gets nothing.
func TestLinkMovedCamera(t *testing.T) {
	moved, back := at(12, 0, 0), at(18, 0, 0)
	gone := at(15, 0, 0)
	p := Placements{Current: 9, Stays: []Stay{
		{LocationID: 9, From: back}, // out of order on purpose
		{LocationID: 7, From: at(6, 0, 0), To: &moved},
		{LocationID: 8, From: moved, To: &gone},
	}}
	var obs []Reading
	for _, loc := range []int32{7, 8, 9} {
		for h := 0; h < 24; h++ {
			obs = append(obs, okRow(loc, SourceOpenMeteo, at(h, 0, 0), float64(loc)*100+float64(h)))
		}
	}
	for _, tc := range []struct {
		name  string
		frame time.Time
		loc   int32
		temp  float64
		why   string
	}{
		{"before the first stay: not where it stands now", at(5, 10, 0), 0, 0, WhyNotYet},
		{"at the old site", at(11, 10, 0), 7, 711, WhyNone},
		{"the last second at the old site", at(11, 59, 59), 0, 0, WhyNotRecorded}, // 11:00 is 59m59s back: out of tolerance
		{"the moment of the move", at(12, 0, 0), 8, 812, WhyNone},
		{"at the second site", at(14, 5, 0), 8, 814, WhyNone},
		{"between stays", at(16, 5, 0), 0, 0, WhyNotRecorded},
		{"back, at the third site", at(18, 5, 0), 9, 918, WhyNone},
	} {
		l := one(t, tc.frame, p, obs, nil)
		if l.Why != tc.why {
			t.Errorf("%s: why = %q, want %q", tc.name, l.Why, tc.why)
			continue
		}
		if tc.why != WhyNone {
			if l.Primary != nil || l.Found() {
				t.Errorf("%s: got conditions %+v", tc.name, l)
			}
			continue
		}
		if l.LocationID != tc.loc || l.Primary == nil || *l.Primary.TempF != tc.temp {
			t.Errorf("%s: location %d, primary %+v; want location %d, temp %v", tc.name, l.LocationID, l.Primary, tc.loc, tc.temp)
		}
	}
	// A time between stays never borrows another site's weather, even with a
	// sample of every site one second before it; nor does a time before the
	// first stay, with a sample of where the camera stands now right there.
	for _, frame := range []time.Time{at(16, 0, 1), at(6, 0, 0).Add(-time.Second), at(0, 0, 0)} {
		if l := one(t, frame, p, obs, nil); l.Found() || l.LocationID != 0 || l.Primary != nil {
			t.Errorf("%s: %+v", frame.Format(time.RFC3339), l)
		}
	}
}

// A gap row is a source that did not answer: listed as unavailable, with its
// reason and no value, never as a reading. An older good sample still inside
// the tolerance is the reading instead.
func TestLinkGapRow(t *testing.T) {
	obs := []Reading{
		okRow(7, SourceOpenMeteo, at(13, 45, 0), 60),
		gapRow(7, SourceOpenMeteo, at(14, 0, 0)),
		gapRow(7, SourceGLM, at(14, 0, 0)),
		gapRow(7, SourceNWS, at(14, 0, 0)), // written before a station was known
	}
	l := one(t, at(14, 7, 0), here, obs, nil)
	if l.Primary != nil || len(l.Readings) != 0 || l.Lightning != nil {
		t.Fatalf("a gap row became a value: %+v", l)
	}
	if len(l.Unavailable) != 3 || !l.Found() || l.Why != WhyNone {
		t.Fatalf("unavailable = %+v, why %q", l.Unavailable, l.Why)
	}
	for _, u := range l.Unavailable {
		if u.Status != StatusFailed || u.Error != ReasonTimeout || u.TempF != nil || u.Offset != 7*time.Minute {
			t.Errorf("unavailable entry %+v", u)
		}
	}
	// 14:03: the 13:45 reading is 18 minutes back, inside the tolerance.
	l = one(t, at(14, 3, 0), here, obs, nil)
	if l.Primary == nil || l.Primary.Offset != 18*time.Minute || *l.Primary.TempF != 60 {
		t.Errorf("14:03 primary = %+v", l.Primary)
	}
	if len(l.Unavailable) != 2 { // lightning and the station still did not answer
		t.Errorf("14:03 unavailable = %+v", l.Unavailable)
	}
	// A reading after a gap row hides it.
	obs = append(obs, okRow(7, "nws:KMSY", at(14, 5, 0), 58))
	if l = one(t, at(14, 7, 0), here, obs, nil); describe(l) != "nws:KMSY@2m0s*" || len(l.Unavailable) != 2 {
		t.Errorf("after the station answered: %q, unavailable %+v", describe(l), l.Unavailable)
	}
}

// A reading filled in later is shown, last, and is never the primary one,
// whichever way it is marked and however good its source.
func TestLinkBackfilledNeverPrimary(t *testing.T) {
	flagged := okRow(7, SourceOpenMeteo, at(14, 0, 0), 61)
	flagged.Backfilled = true
	named := okRow(7, "backfill:open-meteo", at(14, 0, 0), 62)
	station := okRow(7, "station:44", at(14, 0, 0), 63)
	station.Backfilled = true

	for name, obs := range map[string][]Reading{
		"flagged":               {flagged},
		"named":                 {named},
		"an on-site station":    {station},
		"all three":             {flagged, named, station},
		"named, nws backfilled": {named, okRow(7, "backfill:nws:KMSY", at(13, 30, 0), 50)},
	} {
		l := one(t, at(14, 5, 0), here, obs, nil)
		if l.Primary != nil {
			t.Errorf("%s: primary = %+v", name, l.Primary)
		}
		if len(l.Readings) == 0 || !FilledLater(l.Readings[0].Reading) {
			t.Errorf("%s: readings = %+v", name, l.Readings)
		}
	}
	// With a recorded reading from a worse source beside it, that one is
	// primary and first.
	l := one(t, at(14, 5, 0), here, []Reading{flagged, station, okRow(7, "nws:KMSY", at(13, 53, 0), 60)}, nil)
	if l.Primary == nil || l.Primary.Source != "nws:KMSY" || l.Readings[0].Source != "nws:KMSY" || len(l.Readings) != 3 {
		t.Errorf("primary = %+v, readings = %s", l.Primary, describe(l))
	}
}

func TestLinkPrecedence(t *testing.T) {
	om := okRow(7, SourceOpenMeteo, at(14, 0, 0), 61)
	nws := okRow(7, "nws:KMSY", at(14, 4, 0), 60) // newer than the model: still second
	st := okRow(7, "station:44", at(13, 50, 0), 59)
	other := okRow(7, "somebody-else", at(14, 5, 0), 1)
	for _, tc := range []struct {
		obs  []Reading
		want string
	}{
		{[]Reading{nws, om}, "open-meteo@5m0s* nws:KMSY@1m0s"},
		{[]Reading{nws, om, st}, "station:44@15m0s* open-meteo@5m0s nws:KMSY@1m0s"},
		{[]Reading{nws}, "nws:KMSY@1m0s*"},
		{[]Reading{other, nws}, "nws:KMSY@1m0s* somebody-else@0s"},
	} {
		if got := describe(one(t, at(14, 5, 0), here, tc.obs, nil)); got != tc.want {
			t.Errorf("readings = %q, want %q", got, tc.want)
		}
	}
	if Tolerance("nws:KMSY") != ToleranceStation || Tolerance("backfill:nws:KMSY") != ToleranceStation ||
		Tolerance(SourceOpenMeteo) != ToleranceModel || Tolerance(SourceGLM) != ToleranceModel || Tolerance("station:44") != ToleranceModel {
		t.Error("tolerances")
	}
}

func TestLinkAlertsInForce(t *testing.T) {
	tp := func(t time.Time) *time.Time { return &t }
	obs := []Reading{}
	for h := 0; h < 24; h++ {
		for _, m := range []int{0, 15, 30, 45} {
			obs = append(obs, okRow(7, SourceOpenMeteo, at(h, m, 0), 60))
		}
	}
	alerts := []AlertSpan{
		// Issued 10:02, first seen 10:15, seen until 12:00, ends 13:00.
		{LocationID: 7, ID: "a", Event: "Flood Advisory", Severity: "Minor", Onset: tp(at(10, 2, 0)), Ends: tp(at(13, 0, 0)), FirstSeen: at(10, 15, 0), LastSeen: at(12, 45, 0)},
		// A watch seen from 09:00 that only begins at 11:00, cancelled early (last seen 11:30, ends 20:00).
		{LocationID: 7, ID: "b", Event: "Tornado Watch", Severity: "Severe", Onset: tp(at(11, 0, 0)), Ends: tp(at(20, 0, 0)), FirstSeen: at(9, 0, 0), LastSeen: at(11, 30, 0)},
		// No onset and no end: from first seen to last seen plus the grace.
		{LocationID: 7, ID: "c", Event: "Special Weather Statement", Severity: "Unknown", FirstSeen: at(10, 30, 0), LastSeen: at(10, 45, 0)},
		// The same product reissued under a new id: one line.
		{LocationID: 7, ID: "a2", Event: "Flood Advisory", Severity: "Minor", Onset: tp(at(10, 2, 0)), Ends: tp(at(13, 0, 0)), FirstSeen: at(11, 0, 0), LastSeen: at(12, 45, 0)},
		// Another location's.
		{LocationID: 8, ID: "z", Event: "Hurricane Warning", Severity: "Extreme", FirstSeen: at(0, 0, 0), LastSeen: at(23, 0, 0)},
	}
	for _, tc := range []struct {
		frame time.Time
		want  string
	}{
		{at(10, 1, 0), ""},
		{at(10, 5, 0), "Flood Advisory/Minor"}, // in force from its onset, before the recorder saw it
		{at(10, 29, 59), "Flood Advisory/Minor"},
		{at(10, 30, 0), "Flood Advisory/Minor Special Weather Statement/Unknown"},
		{at(11, 0, 0), "Tornado Watch/Severe Flood Advisory/Minor Special Weather Statement/Unknown"},
		{at(11, 5, 0), "Tornado Watch/Severe Flood Advisory/Minor"}, // c: last seen 10:45, plus 20 minutes
		{at(11, 49, 59), "Tornado Watch/Severe Flood Advisory/Minor"},
		{at(11, 50, 0), "Flood Advisory/Minor"}, // b cancelled: last seen 11:30
		{at(12, 59, 59), "Flood Advisory/Minor"},
		{at(13, 0, 0), ""}, // ended
	} {
		l := one(t, tc.frame, here, obs, alerts)
		var parts []string
		for _, a := range l.Alerts {
			parts = append(parts, a.Event+"/"+a.Severity)
		}
		if got := strings.Join(parts, " "); got != tc.want {
			t.Errorf("%s: alerts = %q, want %q", tc.frame.Format("15:04:05"), got, tc.want)
		}
	}
}

func TestLinkWhy(t *testing.T) {
	closed := at(10, 0, 0)
	obs := []Reading{okRow(7, SourceOpenMeteo, at(14, 0, 0), 60)}
	for _, tc := range []struct {
		name  string
		p     Placements
		frame time.Time
		why   string
	}{
		{"no location, never recorded", Placements{}, at(14, 5, 0), WhyNoLocation},
		{"never recorded, nothing stored for where it stands", Placements{Current: 3}, at(14, 5, 0), WhyNotYet},
		{"before the first stay, nothing stored", Placements{Current: 7, Stays: []Stay{{LocationID: 7, From: at(20, 0, 0)}}}, at(9, 0, 0), WhyNotYet},
		{"recorded, and no sample in tolerance", here, at(9, 0, 0), WhyNotRecorded},
		{"after its only stay ended", Placements{Current: 7, Stays: []Stay{{LocationID: 7, From: at(1, 0, 0), To: &closed}}}, at(14, 5, 0), WhyNotRecorded},
		{"found", here, at(14, 5, 0), WhyNone},
	} {
		l := one(t, tc.frame, tc.p, obs, nil)
		if l.Why != tc.why || (tc.why == WhyNone) != l.Found() {
			t.Errorf("%s: why = %q (found %v), want %q", tc.name, l.Why, l.Found(), tc.why)
		}
	}
	if got := Link(nil, here, obs, nil); len(got) != 0 {
		t.Errorf("no frames: %v", got)
	}
}

// The archive names a photo by the wall clock of America/Chicago. On the day
// the clock is set back, 01:00 to 02:00 happens twice and the stored photo is
// the second pass's; on the day it is set forward, 02:00 to 03:00 does not
// happen. Each photo must be linked by the moment it was really taken.
func TestLinkDSTDay(t *testing.T) {
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	utc := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct{ day, clock, want string }{
		{"2026-07-01", "14:30", "2026-07-01T19:30:00Z"}, // CDT, UTC-5
		{"2026-12-10", "14:30", "2026-12-10T20:30:00Z"}, // CST, UTC-6
		// Clocks back, 2026-11-01 02:00 CDT -> 01:00 CST.
		{"2026-11-01", "00:59", "2026-11-01T05:59:00Z"},
		{"2026-11-01", "01:00", "2026-11-01T07:00:00Z"}, // the second 01:00
		{"2026-11-01", "01:30", "2026-11-01T07:30:00Z"},
		{"2026-11-01", "01:59", "2026-11-01T07:59:00Z"},
		{"2026-11-01", "02:00", "2026-11-01T08:00:00Z"},
		{"2026-11-01", "23:45", "2026-11-02T05:45:00Z"},
		// Clocks forward, 2026-03-08 02:00 CST -> 03:00 CDT.
		{"2026-03-08", "01:59", "2026-03-08T07:59:00Z"},
		{"2026-03-08", "03:00", "2026-03-08T08:00:00Z"},
		{"2026-03-08", "23:45", "2026-03-09T04:45:00Z"},
	} {
		got, ok := LocalInstant(tc.day, tc.clock, chicago)
		if !ok || !got.Equal(utc(tc.want)) {
			t.Errorf("LocalInstant(%s %s) = %s, %v; want %s", tc.day, tc.clock, got.UTC().Format(time.RFC3339), ok, tc.want)
		}
	}
	if _, ok := LocalInstant("2026-11-01", "2530", chicago); ok {
		t.Error("a bad clock made a time")
	}

	// The whole clocks-back day, a photo every 15 minutes by the wall clock
	// (96 names for 25 hours), against samples every 15 real minutes whose
	// temperature is their own UTC hour and minute. Every photo gets the
	// sample of its own moment, offset zero.
	stay := Placements{Current: 7, Stays: []Stay{{LocationID: 7, From: utc("2026-10-01T00:00:00Z")}}}
	var obs []Reading
	for ts := utc("2026-11-01T04:00:00Z"); ts.Before(utc("2026-11-02T07:00:00Z")); ts = ts.Add(15 * time.Minute) {
		obs = append(obs, okRow(7, SourceOpenMeteo, ts, float64(ts.Hour()*100+ts.Minute())))
	}
	var frames []time.Time
	var names []string
	for h := 0; h < 24; h++ {
		for _, m := range []int{0, 15, 30, 45} {
			clock := fmt.Sprintf("%02d:%02d", h, m)
			ts, ok := LocalInstant("2026-11-01", clock, chicago)
			if !ok {
				t.Fatal(clock)
			}
			frames, names = append(frames, ts), append(names, clock)
		}
	}
	for i, l := range Link(frames, stay, obs, nil) {
		if l.Primary == nil || l.Primary.Offset != 0 || !l.Primary.ObservedAt.Equal(frames[i]) {
			t.Fatalf("%s: %+v", names[i], l.Primary)
		}
		// 00:45 is 05:45 UTC (CDT); 01:00 is 07:00 UTC (the second pass, CST).
		h, m := i/4, (i%4)*15
		wantUTCHour := h + 6
		if h < 1 {
			wantUTCHour = h + 5
		}
		if want := float64((wantUTCHour%24)*100 + m); *l.Primary.TempF != want {
			t.Errorf("%s: linked to the sample of %04.0f UTC, want %04.0f", names[i], *l.Primary.TempF, want)
		}
	}
}

func TestCondition(t *testing.T) {
	for code, want := range map[int]string{0: "Clear", 2: "Partly cloudy", 63: "Rain", 95: "Thunderstorm", 86: "Snow showers", 4: "", -1: ""} {
		if got := Condition(code); got != want {
			t.Errorf("Condition(%d) = %q, want %q", code, got, want)
		}
	}
}

// BenchmarkLinkDay is one day of a camera photographing every minute.
func BenchmarkLinkDay(b *testing.B) {
	var obs []Reading
	for q := 0; q < 100; q++ {
		ts := linkDay.Add(time.Duration(q-4) * 15 * time.Minute)
		obs = append(obs, okRow(7, SourceOpenMeteo, ts, 60), glmRow(7, ts, "clear"))
		if q%4 == 0 {
			obs = append(obs, okRow(7, "nws:KMSY", ts.Add(-7*time.Minute), 59))
		}
	}
	frames := make([]time.Time, 1440)
	for m := range frames {
		frames[m] = linkDay.Add(time.Duration(m) * time.Minute)
	}
	b.ReportAllocs()
	for b.Loop() {
		Link(frames, here, obs, nil)
	}
}
