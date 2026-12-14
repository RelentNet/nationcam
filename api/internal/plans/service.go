package plans

import "time"

// Billing state (DAN-627). An account's plan says what it bought; its billing
// state says how much of that it gets today. Resolve is the one place the two
// meet: every reader (viewing, capture, retention, the paid-setting gate, the
// API shapes, the billing job) asks it and nothing else decides.

// Billing statuses, as stored in accounts.billing_status.
const (
	// StatusExempt: not billed through the system (a staff-set plan, a comp,
	// NationCam's own). The plan alone decides, as before billing existed.
	// Every account that existed before billing is this.
	StatusExempt = "exempt"
	// StatusUnpaid: a self-serve account that has never paid.
	StatusUnpaid = "unpaid"
	// StatusActive: paid.
	StatusActive = "active"
	// StatusPastDue: a payment is overdue; the full plan until the grace date.
	StatusPastDue = "past_due"
	// StatusFrozen: private viewing and capture are off; every photo is kept.
	StatusFrozen = "frozen"
	// StatusEnded: as frozen, but the photos fall to the standard rule.
	StatusEnded = "ended"
)

// Staff overrides, as stored in accounts.service_override.
const (
	OverrideActive = "active"
	OverrideFrozen = "frozen"
)

// StateUnknown is the state of an account whose status this build does not
// know (one a newer build stored). It is served like an exempt account and
// none of its photos are deleted.
const StateUnknown = "unknown"

// RetentionHold keeps every photo: the rule of a frozen account. It is never
// stored and cannot be given to an account; internal/archive deletes nothing
// under it (and nothing under a rule it does not know, so a build from before
// billing is safe too).
const RetentionHold = "hold"

// How long the two clocks run.
const (
	// GraceDays is how long a past-due account keeps its full service.
	GraceDays = 14
	// HoldDays is how long a frozen account's photos are kept whole.
	HoldDays = 90
	// GraceNoticeDays and HoldNoticeDays are how far ahead of each end the
	// account is told.
	GraceNoticeDays = 3
	HoldNoticeDays  = 14
)

// GraceEnd is when an account that became past due at `from` is frozen.
func GraceEnd(from time.Time) time.Time { return from.AddDate(0, 0, GraceDays) }

// HoldEnd is when the photos of an account frozen at `from` stop being held.
func HoldEnd(from time.Time) time.Time { return from.AddDate(0, 0, HoldDays) }

// ValidStatus says whether s is a billing status this build knows.
func ValidStatus(s string) bool {
	switch s {
	case StatusExempt, StatusUnpaid, StatusActive, StatusPastDue, StatusFrozen, StatusEnded:
		return true
	}
	return false
}

// Account is what Resolve needs to know about a camera's account.
type Account struct {
	// HasAccount: the camera belongs to an account. false for a camera
	// NationCam runs itself; everything else is then ignored.
	HasAccount bool
	// Plan and RetentionOverride are accounts.plan and photo_retention, nil
	// for none (as For takes them).
	Plan              *string
	RetentionOverride *string
	// Status is accounts.billing_status. "" reads as exempt.
	Status string
	// GraceEndsAt is when a past-due account's service stops; nil for none.
	GraceEndsAt *time.Time
	// Override is accounts.service_override ("" for none) and OverrideUntil
	// when it stops applying (nil: until staff clear it).
	Override      string
	OverrideUntil *time.Time
}

// Service is what an account gets right now.
type Service struct {
	// Spec is what its cameras are entitled to: retention, capture, Paid.
	Spec Spec
	// State is the status in effect: the stored one, or "frozen" for a
	// past-due account whose grace has run out, or what a staff override says.
	State string
	// PrivateOn says whether the account's private cameras can be watched by
	// its members and are photographed. Public cameras are not affected by it.
	PrivateOn bool
	// Warn is non-empty when the service is on but about to stop: the state
	// is past_due and Warn says so in words for a person.
	Warn string
}

// Resolve is the rule.
//
//	override active (not expired)            the plan, private on
//	override frozen (not expired)            as frozen
//	exempt, active, past_due within grace    the plan, private on
//	unpaid                                   no plan, private off
//	frozen, past_due at or past grace        nothing paid, every photo held, private off
//	ended                                    no plan (standard retention), private off
//
// Time under an "active" override does not count against the grace or the
// hold: when one ends, the clock the account was on restarts in full
// (billing.OverrideEnded; the job and the staff edit write it).
//
// A camera with no account, and an account with no status, get exactly what
// For gives. "Deleting never follows a clock alone": a past-due account past
// its grace is frozen here at once, but ended exists only once the billing
// job has written it. A status this build does not know is served like an
// exempt account and keeps every photo.
func Resolve(a Account, now time.Time) Service {
	if !a.HasAccount {
		return Service{Spec: For(false, nil, nil), State: StatusExempt, PrivateOn: true}
	}
	full := func(state string) Service {
		return Service{Spec: For(true, a.Plan, a.RetentionOverride), State: state, PrivateOn: true}
	}
	frozen := func() Service {
		s := Spec{Retention: RetentionHold, FastestCaptureMinutes: StandardCaptureMinutes}
		if a.Plan != nil {
			s.Plan = *a.Plan
		}
		return Service{Spec: s, State: StatusFrozen}
	}

	if a.Override != "" && (a.OverrideUntil == nil || now.Before(*a.OverrideUntil)) {
		switch a.Override {
		case OverrideActive:
			return full(StatusActive)
		case OverrideFrozen:
			return frozen()
		}
		// An override this build does not know is not applied.
	}

	switch a.Status {
	case "", StatusExempt:
		return full(StatusExempt)
	case StatusActive:
		return full(StatusActive)
	case StatusPastDue:
		grace := a.GraceEndsAt
		// Time held active by staff does not count against the grace: when
		// such an override has run out, the grace runs in full from its end.
		// (An unexpired override returned above. The billing job writes the
		// same date to the row within the hour; this is what holds until
		// then, so the account is not frozen for an hour and then served
		// again.)
		if a.Override == OverrideActive && a.OverrideUntil != nil {
			if g := GraceEnd(*a.OverrideUntil); grace == nil || g.After(*grace) {
				grace = &g
			}
		}
		if grace != nil && !now.Before(*grace) {
			return frozen()
		}
		s := full(StatusPastDue)
		s.Warn = "payment is overdue"
		if grace != nil {
			s.Warn += "; private cameras stop on " + grace.UTC().Format("2006-01-02")
		}
		return s
	case StatusUnpaid:
		return Service{Spec: For(true, nil, nil), State: StatusUnpaid}
	case StatusFrozen:
		return frozen()
	case StatusEnded:
		return Service{Spec: For(true, nil, nil), State: StatusEnded}
	}
	s := full(StateUnknown)
	s.Spec.Retention = RetentionUnknown
	return s
}
