// Package plans is the one place that says what a customer's plan gives
// (DAN-586). It is pure: no database, no HTTP. The retention job, the capture
// job and the API all ask For; nothing else decides what a plan is worth.
//
// The plan ids match web-next/src/lib/constructionPricing.ts and the CHECK on
// accounts.plan; GET /api/v1/plans serves this table.
package plans

import (
	"strconv"
	"time"
)

// Plan ids, as stored in accounts.plan.
const (
	Essential = "essential"
	Pro       = "pro"
	Premium   = "premium"
)

// Photo retention rules, as stored in accounts.photo_retention and returned
// by the API. internal/archive decides what each one keeps.
const (
	// RetentionStandard: every frame for 14 days, then the frame nearest
	// noon until the day is 365 days old. What every camera got before plans.
	RetentionStandard = "standard"
	// RetentionProjectPlus1Y: every frame until one year after the project's
	// end date; with no end date, everything.
	RetentionProjectPlus1Y = "project_plus_1y"
	// Retention3Y: every frame for three years.
	Retention3Y = "3y"
	// RetentionPermanent: every frame, for good.
	RetentionPermanent = "permanent"
	// RetentionUnknown is what For answers for a plan this build does not
	// know (one a newer build stored). The archive deletes nothing under it.
	RetentionUnknown = "unknown"
)

// StandardCaptureMinutes is how often a camera with no plan is photographed.
const StandardCaptureMinutes = 15

// Plan is one row of the plan table.
type Plan struct {
	ID                    string
	Name                  string
	PhotoRetention        string
	FastestCaptureMinutes int
	// MonthlyCents is the price of one camera for one month, in US cents. It
	// is the one copy of the price on the server: the payment provider's
	// prices are checked against it at boot (billing.Provider.VerifyPrices)
	// and web-next/src/lib/constructionPricing.ts is held to it by a test.
	MonthlyCents int
	// WeatherRecording says the weather at the plan's locations is recorded
	// (DAN-587): what it was when each photo was taken, kept for good.
	WeatherRecording bool
}

// Currency is the currency every plan is priced in.
const Currency = "usd"

var table = []Plan{
	{ID: Essential, Name: "Essential", PhotoRetention: RetentionProjectPlus1Y, FastestCaptureMinutes: 15, MonthlyCents: 7900, WeatherRecording: true},
	{ID: Pro, Name: "Pro", PhotoRetention: Retention3Y, FastestCaptureMinutes: 1, MonthlyCents: 22900, WeatherRecording: true},
	{ID: Premium, Name: "Premium", PhotoRetention: RetentionPermanent, FastestCaptureMinutes: 1, MonthlyCents: 34900, WeatherRecording: true},
}

// All is every plan, cheapest first.
func All() []Plan { return append([]Plan(nil), table...) }

// Lookup finds a plan by id.
func Lookup(id string) (Plan, bool) {
	for _, p := range table {
		if p.ID == id {
			return p, true
		}
	}
	return Plan{}, false
}

// ValidRetention says whether s is a rule an account can be given.
func ValidRetention(s string) bool {
	switch s {
	case RetentionStandard, RetentionProjectPlus1Y, Retention3Y, RetentionPermanent:
		return true
	}
	return false
}

// Spec is what a camera is entitled to.
type Spec struct {
	// Plan is the account's plan id; "" with none.
	Plan string
	// Retention is the effective photo retention rule.
	Retention string
	// FastestCaptureMinutes is the shortest capture interval allowed.
	FastestCaptureMinutes int
	// Paid is true only when the camera has an account and that account has
	// a plan this build knows.
	Paid bool
	// WeatherRecording is true when the account's plan records the weather
	// at its locations. Never true without a plan this build knows, and never
	// while the account's service is off (Resolve).
	WeatherRecording bool
}

// For is the rule. hasAccount: the camera belongs to an account. plan: the
// account's plan, nil for none. retentionOverride: the account's
// photo_retention, nil to follow the plan.
//
// A camera with no account gets the standard rule whatever else is passed.
// Otherwise the retention is the override if set, else the plan's, else
// standard. A plan or an override this build does not know yields
// RetentionUnknown, under which nothing is deleted.
func For(hasAccount bool, plan *string, retentionOverride *string) Spec {
	s := Spec{Retention: RetentionStandard, FastestCaptureMinutes: StandardCaptureMinutes}
	if !hasAccount {
		return s
	}
	if plan != nil && *plan != "" {
		s.Plan = *plan
		if p, ok := Lookup(*plan); ok {
			s.Retention, s.FastestCaptureMinutes, s.Paid = p.PhotoRetention, p.FastestCaptureMinutes, true
			s.WeatherRecording = p.WeatherRecording
		} else {
			s.Retention = RetentionUnknown
		}
	}
	if retentionOverride != nil && *retentionOverride != "" {
		s.Retention = *retentionOverride
		if !ValidRetention(*retentionOverride) {
			s.Retention = RetentionUnknown
		}
	}
	return s
}

// Need is a paid setting someone asks for on a camera. The zero value asks
// only that the camera is on a paid plan at all.
type Need struct {
	// CaptureMinutes is the capture interval asked for; 0 asks for none.
	CaptureMinutes int
}

// ValidCaptureMinutes says whether m is an interval a camera can be set to.
func ValidCaptureMinutes(m int) bool { return m == 1 || m == 5 || m == StandardCaptureMinutes }

// Covers says whether the spec gives what need asks for, and if not, why in
// words for a person. A spec that is not Paid covers nothing.
func (s Spec) Covers(need Need) (bool, string) {
	if !s.Paid {
		return false, "it is not on a paid plan"
	}
	if need.CaptureMinutes > 0 && need.CaptureMinutes < s.FastestCaptureMinutes {
		name := s.Plan
		if p, ok := Lookup(s.Plan); ok {
			name = p.Name
		}
		if s.FastestCaptureMinutes == 1 {
			return false, "the " + name + " plan captures every minute at most"
		}
		return false, "the " + name + " plan captures every " + strconv.Itoa(s.FastestCaptureMinutes) + " minutes at most"
	}
	return true, ""
}

// EffectiveCaptureMinutes is how often a camera is really photographed: what
// is stored for it, or the plan's fastest when that is slower. A stored value
// this build does not know (0 included) counts as the standard 15. The stored
// value is never rewritten: a camera whose account loses its plan is captured
// every 15 minutes and goes back to its setting when the plan returns.
func EffectiveCaptureMinutes(stored int, s Spec) int {
	if !ValidCaptureMinutes(stored) {
		stored = StandardCaptureMinutes
	}
	if stored < s.FastestCaptureMinutes {
		return s.FastestCaptureMinutes
	}
	return stored
}

// Shorter says whether changing an account (or a location) from one
// retention rule and project end date to another could delete photos the old
// one would have kept. It errs towards true: a true only costs the caller a
// confirmation, a false lets the next hourly pass delete for good.
//
//   - To permanent: never shorter.
//   - From standard: never shorter, every other rule keeps at least as much.
//   - The same rule: shorter only for project_plus_1y with an earlier end
//     date (no date counts as the latest possible one).
//   - Anything else: shorter.
func Shorter(oldRule string, oldEnd *time.Time, newRule string, newEnd *time.Time) bool {
	switch {
	case newRule == RetentionPermanent || newRule == RetentionUnknown:
		return false
	case oldRule == RetentionStandard:
		return false
	case oldRule != newRule:
		return true
	case oldRule != RetentionProjectPlus1Y:
		return false
	case newEnd == nil:
		return false
	case oldEnd == nil:
		return true
	}
	return day(*newEnd) < day(*oldEnd)
}

// day is a time's calendar date as written, whatever its zone.
func day(t time.Time) string { return t.Format("2006-01-02") }
