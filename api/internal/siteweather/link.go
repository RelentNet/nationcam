package siteweather

import (
	"sort"
	"strings"
	"time"
)

// Linking a photo to the conditions it was taken in (DAN-577 step 3).
//
// Nothing is stored per photo. A photo has a time; the conditions are the
// stored samples of the location the camera stood at then, looked up by that
// time. "At the moment of capture" means, per source, the latest good sample
// whose time is at or before the photo's and no further back than the
// source's tolerance. A sample is never moved, averaged or interpolated: it
// is returned with its own time and how far before the photo that was.

// How far before a photo a sample may be and still be its conditions. The
// model and the lightning status are stored every 15 minutes; an NWS station
// reports about hourly. The tolerance is inclusive.
const (
	ToleranceModel   = 20 * time.Minute
	ToleranceStation = 75 * time.Minute
)

// AlertSeenGrace is how long after the recorder last saw an alert it still
// counts as in force. The recorder looks every 15 minutes, so an alert last
// seen at 14:00 was in force for some of the time up to 14:15.
const AlertSeenGrace = 20 * time.Minute

// Tolerance is how far before a photo a sample of the given source may be.
func Tolerance(source string) time.Duration {
	if laneOf(source) == SourceNWS || laneOf(source) == PrefixBackfill+SourceNWS {
		return ToleranceStation
	}
	return ToleranceModel
}

// laneOf is the series a source's samples belong to. Every NWS station is
// one series, with the gap rows written before a station was known, so a
// location whose nearest station changed still has one NWS answer.
func laneOf(source string) string {
	switch {
	case source == SourceNWS, strings.HasPrefix(source, PrefixNWS):
		return SourceNWS
	case strings.HasPrefix(source, PrefixBackfill+PrefixNWS):
		return PrefixBackfill + SourceNWS
	}
	return source
}

// FilledLater says whether a sample was fetched after the fact rather than
// recorded at the time. Such a sample is shown, labelled, and is never the
// primary reading of a photo.
func FilledLater(r Reading) bool {
	return r.Backfilled || strings.HasPrefix(r.Source, PrefixBackfill)
}

// Stay is one row of camera_placements: the camera stood at a recorded
// location from From until To (nil: it still does).
type Stay struct {
	LocationID int32
	From       time.Time
	To         *time.Time
}

// Placements is where a camera has been. Current is the location it stands
// at now (0 for none): it only tells "stands nowhere" from "not recorded
// yet" for a camera with no stays, and is never where a photo's conditions
// come from. Stays are its rows, in any order.
type Placements struct {
	Current int32
	Stays   []Stay
}

// AlertSpan is one row of site_alerts.
type AlertSpan struct {
	LocationID int32
	ID         string
	Event      string
	Severity   string
	Onset      *time.Time
	Ends       *time.Time
	FirstSeen  time.Time
	LastSeen   time.Time
}

// inForce says whether the alert was in force at t: it had begun (its onset
// when it has one, else when the recorder first saw it), the recorder last
// saw it no more than AlertSeenGrace before t or later, and it had not ended.
func (a AlertSpan) inForce(t time.Time) bool {
	begins := a.FirstSeen
	if a.Onset != nil {
		begins = *a.Onset
	}
	until := a.LastSeen.Add(AlertSeenGrace)
	if a.Ends != nil && a.Ends.Before(until) {
		until = *a.Ends
	}
	return !t.Before(begins) && t.Before(until)
}

// LinkedReading is a stored sample with how long before the photo it is for.
type LinkedReading struct {
	Reading
	Offset time.Duration
}

// LinkedAlert is an alert in force when a photo was taken.
type LinkedAlert struct {
	Event    string
	Severity string
}

// Why a photo has no conditions (Linked.Why).
const (
	// WhyNone: it has some.
	WhyNone = ""
	// WhyNoLocation: the camera stands at no location and never was recorded
	// at one.
	WhyNoLocation = "no location"
	// WhyNotYet: the photo is older than the camera's first recorded stay, or
	// the camera has none: it was not being recorded yet.
	WhyNotYet = "not yet"
	// WhyNotRecorded: the camera was recorded before this time and was not
	// being recorded at it (its account was out of service, or the recorder
	// was not running).
	WhyNotRecorded = "not recorded"
)

// Linked is the conditions of one photo.
type Linked struct {
	// LocationID is where the camera stood; 0 when that is not known.
	LocationID int32
	// Primary is the reading to show first: the good, not-filled-in-later
	// reading of the source Precedence ranks best. nil when there is none.
	Primary *LinkedReading
	// Readings is every good weather reading, best source first, the ones
	// filled in later last.
	Readings []LinkedReading
	// Lightning is the stored satellite lightning status. nil when none.
	Lightning *LinkedReading
	// Unavailable is the sources that were asked at the time and did not
	// answer: gap rows. They carry no values.
	Unavailable []LinkedReading
	// Alerts is the alerts in force, most severe first.
	Alerts []LinkedAlert
	// Why says why there is nothing at all: no reading, no lightning status
	// and no gap row. WhyNone otherwise.
	Why string
}

// Found says whether anything was stored for the photo's time.
func (l Linked) Found() bool {
	return len(l.Readings) > 0 || l.Lightning != nil || len(l.Unavailable) > 0
}

var severityRank = map[string]int{"Extreme": 0, "Severe": 1, "Moderate": 2, "Minor": 3}

func rankSeverity(s string) int {
	if r, ok := severityRank[s]; ok {
		return r
	}
	return len(severityRank)
}

// locate is where the camera stood at t: the stay that covers t, else 0.
// A time before the first stay (or a camera with no stays) is before the
// camera was recorded at all, and where it stood then is not known: the
// location it stands at now is not used, because a camera that has been
// moved would then be given another site's weather, possibly another
// account's record. A time after the first stay began that no stay covers is
// a time the camera was not being recorded. stays is sorted by From. before
// says t is before the first stay.
func locate(stays []Stay, t time.Time) (loc int32, before bool) {
	if len(stays) == 0 || t.Before(stays[0].From) {
		return 0, true
	}
	i := sort.Search(len(stays), func(i int) bool { return stays[i].From.After(t) }) - 1
	if s := stays[i]; s.To == nil || t.Before(*s.To) {
		return s.LocationID, false
	}
	return 0, false
}

// Link gives each photo time its conditions. It reads nothing: observations
// and alerts are the stored rows of every location in placements for a span
// that covers the photos (ToleranceStation before the first, to the last),
// in any order. The answer has one entry per frame, in the frames' order.
//
// Per photo: the location is the one the camera stood at then (see locate),
// so a camera moved to another site keeps the old site's conditions on its
// old photos, and a photo older than the camera's first stay gets none
// (WhyNotYet). Per source the latest good sample at or before the photo and
// within Tolerance is its reading; a source with no such sample but a gap
// row in that window is listed as unavailable, never as a value. The primary
// reading is chosen by Precedence among the good readings that were not
// filled in later. Nothing is interpolated.
func Link(frames []time.Time, placements Placements, observations []Reading, alerts []AlertSpan) []Linked {
	stays := append([]Stay(nil), placements.Stays...)
	sort.Slice(stays, func(a, b int) bool { return stays[a].From.Before(stays[b].From) })

	// location -> lane -> samples by time.
	lanes := map[int32]map[string][]Reading{}
	for _, r := range observations {
		byLane := lanes[r.LocationID]
		if byLane == nil {
			byLane = map[string][]Reading{}
			lanes[r.LocationID] = byLane
		}
		byLane[laneOf(r.Source)] = append(byLane[laneOf(r.Source)], r)
	}
	laneNames := map[int32][]string{}
	for loc, byLane := range lanes {
		for name, rows := range byLane {
			sort.SliceStable(rows, func(a, b int) bool { return rows[a].ObservedAt.Before(rows[b].ObservedAt) })
			laneNames[loc] = append(laneNames[loc], name)
		}
		sort.Strings(laneNames[loc])
	}
	alertsAt := map[int32][]AlertSpan{}
	for _, a := range alerts {
		alertsAt[a.LocationID] = append(alertsAt[a.LocationID], a)
	}

	out := make([]Linked, len(frames))
	for i, t := range frames {
		loc, before := locate(stays, t)
		l := Linked{LocationID: loc}
		if loc != 0 {
			for _, name := range laneNames[loc] {
				good, gap := latest(lanes[loc][name], t)
				switch {
				case good != nil && name == SourceGLM:
					l.Lightning = good
				case good != nil:
					l.Readings = append(l.Readings, *good)
				case gap != nil:
					l.Unavailable = append(l.Unavailable, *gap)
				}
			}
			sort.SliceStable(l.Readings, func(a, b int) bool {
				ra, rb := l.Readings[a], l.Readings[b]
				if fa, fb := FilledLater(ra.Reading), FilledLater(rb.Reading); fa != fb {
					return !fa
				}
				if ka, kb := Rank(ra.Source), Rank(rb.Source); ka != kb {
					return ka < kb
				}
				return ra.Offset < rb.Offset
			})
			if len(l.Readings) > 0 && !FilledLater(l.Readings[0].Reading) {
				first := l.Readings[0]
				l.Primary = &first
			}
		}
		switch {
		case l.Found():
			l.Alerts = alertsInForce(alertsAt[loc], t)
		case !before:
			l.Why = WhyNotRecorded
		case len(stays) == 0 && placements.Current == 0:
			l.Why = WhyNoLocation
		default:
			l.Why = WhyNotYet
		}
		out[i] = l
	}
	return out
}

// latest finds, in one lane's samples (sorted by time), the latest good one
// at or before t within the lane's tolerance, and failing that the latest
// gap row in the same window.
func latest(rows []Reading, t time.Time) (good, gap *LinkedReading) {
	if len(rows) == 0 {
		return nil, nil
	}
	tol := Tolerance(rows[0].Source)
	// The first sample after t; everything before it is at or before t.
	for i := sort.Search(len(rows), func(i int) bool { return rows[i].ObservedAt.After(t) }) - 1; i >= 0; i-- {
		off := t.Sub(rows[i].ObservedAt)
		if off > tol {
			break
		}
		if rows[i].Status == StatusOK {
			return &LinkedReading{Reading: rows[i], Offset: off}, nil
		}
		if gap == nil {
			gap = &LinkedReading{Reading: rows[i], Offset: off}
		}
	}
	return nil, gap
}

// alertsInForce is the alerts in force at t, most severe first, one line for
// each event and severity (the NWS reissues a product under a new id, and
// the old and the new one overlap for a pass).
func alertsInForce(spans []AlertSpan, t time.Time) []LinkedAlert {
	var out []LinkedAlert
	seen := map[LinkedAlert]bool{}
	for _, a := range spans {
		k := LinkedAlert{Event: a.Event, Severity: a.Severity}
		if a.inForce(t) && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if ra, rb := rankSeverity(out[a].Severity), rankSeverity(out[b].Severity); ra != rb {
			return ra < rb
		}
		return out[a].Event < out[b].Event
	})
	return out
}

// LocalInstant is the moment a wall-clock time on a day was, in a timezone:
// day is YYYY-MM-DD and clock HH:MM. In the hour a clock is set back (01:00
// to 02:00 on the first Sunday of November in the United States) each wall
// time happens twice; the answer is then the later one. ok is false when the
// two do not make a time. A caller that knows more about which of the two it
// means (an archived photo's file time) uses LocalCandidates.
func LocalInstant(day, clock string, loc *time.Location) (at time.Time, ok bool) {
	first, second, twice, ok := LocalCandidates(day, clock, loc)
	if twice {
		return second, ok
	}
	return first, ok
}

// LocalCandidates is the moments a wall-clock time on a day can be: first is
// the one time.ParseInLocation gives; when the wall time happens twice (the
// hour a clock is set back), twice is true and second is the one an hour
// later. ok is false when the two do not make a time.
func LocalCandidates(day, clock string, loc *time.Location) (first, second time.Time, twice, ok bool) {
	const layout = "2006-01-02 15:04"
	t, err := time.ParseInLocation(layout, day+" "+clock, loc)
	if err != nil {
		return time.Time{}, time.Time{}, false, false
	}
	if later := t.Add(time.Hour); later.In(loc).Format(layout) == day+" "+clock {
		return t, later, true, true
	}
	return t, time.Time{}, false, true
}

// Closest is whichever of two moments is nearer to t; the later one on a tie.
func Closest(t, a, b time.Time) time.Time {
	if a.After(b) {
		a, b = b, a
	}
	da, db := t.Sub(a), t.Sub(b)
	if da < 0 {
		da = -da
	}
	if db < 0 {
		db = -db
	}
	if da < db {
		return a
	}
	return b
}

// Condition is a WMO weather code in words; "" for a code it does not know.
func Condition(code int) string {
	switch {
	case code == 0:
		return "Clear"
	case code == 1:
		return "Mainly clear"
	case code == 2:
		return "Partly cloudy"
	case code == 3:
		return "Overcast"
	case code == 45 || code == 48:
		return "Fog"
	case code >= 51 && code <= 57:
		return "Drizzle"
	case code >= 61 && code <= 67:
		return "Rain"
	case code >= 71 && code <= 77:
		return "Snow"
	case code >= 80 && code <= 82:
		return "Showers"
	case code >= 85 && code <= 86:
		return "Snow showers"
	case code >= 95 && code <= 99:
		return "Thunderstorm"
	}
	return ""
}
