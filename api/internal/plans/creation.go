package plans

import (
	"fmt"
	"time"
)

// What an account may add, and how what it adds is stored (DAN-627). Like
// Resolve this is pure, and it is the one rule: the versioned API and the
// unversioned /me routes both ask Creating and store what it answers, so the
// two cannot disagree about who may add a camera, how many, or which cameras
// go live without a review.

// Limits bounds an account's cameras. Zero means no bound.
type Limits struct {
	MaxCameras    int // at once, in any status
	CamerasPerDay int // added in any 24 hours
}

// Why an account may not add a location or a camera.
const (
	// RefuseUnpaid: a company account that has never been paid for is a shell
	// (members and invites only). Nothing is started on the streaming server
	// for it.
	RefuseUnpaid = "choose a plan first: this account has not been paid for yet, so it cannot hold locations or cameras"
	// RefuseFrozen: the account's service is off for non-payment.
	RefuseFrozen = "this account cannot add or resume cameras until its bill is paid"
	// RefusePrivate: a private location was asked for on an account that is
	// not paying for private cameras.
	RefusePrivate = "private locations need a plan: this account's locations are public and reviewed by NationCam"
)

// Visibility and status values Creation stores.
const (
	Public  = "public"
	Private = "private"
)

// MinCamerasPerDay is the least a paying account may add in 24 hours,
// however few cameras it pays for.
const MinCamerasPerDay = 5

// Creation is what an account may add right now.
type Creation struct {
	// Refusal is non-empty when the account may add nothing: the 403's words.
	Refusal string
	// Paid says the account is paying for private cameras (Resolve's
	// Spec.Paid and PrivateOn, and not a person's own account): its locations
	// are private unless it asks otherwise, and what is private skips review.
	Paid bool
	// Limits bounds its cameras; BySeats says the bound is the number of
	// cameras the account pays for rather than the fixed one.
	Limits  Limits
	BySeats bool
}

// Creating is the rule.
//
//	unpaid                         nothing: RefuseUnpaid
//	frozen, ended, grace run out   nothing: RefuseFrozen
//	paid (a plan, in service)      private by default, private skips review
//	everything else                public and reviewed, as before billing
//
// Limits are base for every account except one that is billed and has a
// number of cameras paid for: that number at once, and that number (at least
// MinCamerasPerDay) in 24 hours. An exempt account (staff-set plan, comp) and
// a person's own account keep base whatever is recorded on them, and a
// person's own account is never Paid: it is the free, public, reviewed path.
func Creating(a Account, personal bool, seats *int32, base Limits, now time.Time) Creation {
	svc := Resolve(a, now)
	c := Creation{Limits: base}
	switch {
	case svc.State == StatusUnpaid:
		c.Refusal = RefuseUnpaid
	case !svc.PrivateOn:
		c.Refusal = RefuseFrozen
	}
	c.Paid = c.Refusal == "" && !personal && svc.Spec.Paid && svc.PrivateOn
	if !personal && seats != nil && *seats > 0 && a.Status != "" && a.Status != StatusExempt {
		c.BySeats = true
		c.Limits = Limits{MaxCameras: int(*seats), CamerasPerDay: max(MinCamerasPerDay, int(*seats))}
	}
	return c
}

// Row is how a new location or camera is stored.
type Row struct {
	Status       string
	Visibility   string
	AutoApproved bool
}

// Location says how a new location is stored. requested is the visibility
// the caller asked for, "" for none: a paying account's locations are private
// unless it asks for a public one. A private location on any other account is
// refused. Anything public is pending, on every account.
func (c Creation) Location(requested string) (row Row, refusal string) {
	if requested == "" {
		requested = Public
		if c.Paid {
			requested = Private
		}
	}
	if requested == Private {
		if !c.Paid {
			return Row{}, RefusePrivate
		}
		return Row{Status: "approved", Visibility: Private, AutoApproved: true}, ""
	}
	return Row{Status: "pending", Visibility: Public}, ""
}

// Camera says how a new camera is stored, given its location's visibility
// and status. On a paying account a camera added to a private, approved
// location goes live at once and is private itself; every other camera is
// pending and public, as before. (A private location still in review holds
// its new cameras for review too: they could not be watched until it is
// approved anyway.)
func (c Creation) Camera(locationVisibility, locationStatus string) Row {
	if c.Paid && locationVisibility == Private && locationStatus == "approved" {
		return Row{Status: "active", Visibility: Private, AutoApproved: true}
	}
	return Row{Status: "pending", Visibility: Public}
}

// OverLimit says why one more camera cannot be added, given how many the
// account has and how many it added in the last 24 hours; "" when it can.
func (c Creation) OverLimit(total, lastDay int) string {
	if m := c.Limits.MaxCameras; m > 0 && total >= m {
		if c.BySeats {
			return fmt.Sprintf("camera limit reached: this account's plan covers %d cameras; add a camera to your plan to add another", m)
		}
		return fmt.Sprintf("camera limit reached: this account may have at most %d cameras", m)
	}
	if m := c.Limits.CamerasPerDay; m > 0 && lastDay >= m {
		return fmt.Sprintf("daily limit reached: at most %d cameras may be added in 24 hours", m)
	}
	return ""
}
