package billing

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// Things Apply noticed that a person at NationCam should look at. They go in
// the ledger row's detail ("flags") and so into the staff billing view.
const (
	// FlagPriceNotInMap: the subscription is on a price STRIPE_PRICES does
	// not name. The status follows the subscription; no plan was set.
	FlagPriceNotInMap = "price_not_in_map"
	// FlagRetentionKept: the new plan keeps photos for less time than the
	// account had, so the rule it had was written to photo_retention.
	// Nothing is deleted until staff clear it (confirm_shorter_retention).
	FlagRetentionKept = "retention_kept"
	// FlagPlanNotApplied: the account's present rule is one this build does
	// not know, so the plan was left alone rather than risk shortening it.
	FlagPlanNotApplied = "plan_not_applied"
	// FlagQuantityCapped: the subscription pays for more cameras than an
	// account can hold; the limit was recorded.
	FlagQuantityCapped = "quantity_capped"
	// FlagNotByCard: the account is billed by invoice, or is a personal
	// account; a subscription does nothing to it.
	FlagNotByCard = "not_billed_by_card"
	// FlagCustomerMismatch: the subscription belongs to another customer
	// than the account's.
	FlagCustomerMismatch = "customer_mismatch"
	// FlagOverdueBeforePaid: the subscription is overdue but the account was
	// never active, so there is no service to keep for a grace.
	FlagOverdueBeforePaid = "overdue_before_first_payment"
	// FlagUnknownStatus: the provider used a status this build does not know.
	FlagUnknownStatus = "unknown_subscription_status"
)

// MaxCameraSeats is the most cameras an account can pay for (the CHECK on
// accounts.camera_seats).
const MaxCameraSeats = 500

// Applied is what a subscription does to an account.
type Applied struct {
	// Next is every column ApplyAccountSubscription writes: the account's
	// own values where nothing changes.
	Next db.ApplyAccountSubscriptionParams
	// From and To are the stored status before and after.
	From, To string
	// Changed is false when Next is what the account already has.
	Changed bool
	Flags   []string
}

// Apply is the one place a subscription is turned into an account's billing
// columns. It is pure: the account as read under its lock, the subscription
// as the provider gave it just now, and the time.
//
//	subscription          account             becomes
//	active, trialing      any                 active; plan, cameras, paid period from the subscription
//	past_due, unpaid      active              past_due, grace = now + 14 days
//	                      past_due            unchanged: the grace is set once and a repeat does not move it
//	                      anything else       unchanged
//	canceled, paused      active              frozen, hold = now + 90 days
//	                      past_due            unchanged: our grace date still decides
//	                      anything else       unchanged
//	incomplete, none      any                 unchanged
//
// What it can never do, whatever the provider says:
//
//   - write `ended`. An account ends only when its hold has run out, and only
//     the hourly job writes that (BillingToEnded).
//   - move a grace or a hold an account is already on. Both are set on
//     entering the state and belong to the job and to staff afterwards.
//   - take service away from an account staff are holding active. The status
//     is recorded as the subscription has it, but plans.Resolve serves the
//     account in full for as long as the override applies, and when it ends
//     the grace or the hold starts again in full from that moment
//     (OverrideEnded), exactly as for an account billed by invoice.
//   - shorten how long photos are kept. A plan that keeps them for less is
//     applied with the old rule pinned in photo_retention (FlagRetentionKept).
//   - clear a plan. A lapse changes the status, never the plan.
//   - touch an account billed by invoice, or a personal account.
func Apply(cur db.GetAccountBillingRow, sub *Subscription, now time.Time) Applied {
	next := db.ApplyAccountSubscriptionParams{
		AccountID: cur.AccountID, BillingStatus: cur.BillingStatus, BillingSource: cur.BillingSource,
		CameraSeats: cur.CameraSeats, PaidThrough: cur.PaidThrough, GraceEndsAt: cur.GraceEndsAt,
		FrozenAt: cur.FrozenAt, HoldEndsAt: cur.HoldEndsAt, CancelAtPeriodEnd: cur.CancelAtPeriodEnd,
		StripeSubscriptionID: cur.StripeSubscriptionID, Plan: cur.Plan, PhotoRetention: cur.PhotoRetention,
	}
	out := Applied{Next: next, From: cur.BillingStatus, To: cur.BillingStatus}
	if sub == nil {
		return out
	}
	if cur.Personal || cur.BillingSource.String == "invoice" {
		out.Flags = append(out.Flags, FlagNotByCard)
		return out
	}
	if cur.StripeCustomerID.Valid && sub.CustomerRef != "" && sub.CustomerRef != cur.StripeCustomerID.String {
		out.Flags = append(out.Flags, FlagCustomerMismatch)
		return out
	}

	none := pgtype.Timestamptz{}
	at := func(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
	byCard := pgtype.Text{String: ProviderStripe, Valid: true}
	ref := pgtype.Text{String: sub.Ref, Valid: sub.Ref != ""}
	status := cur.BillingStatus
	if status == "" {
		status = plans.StatusExempt
	}
	// follows says the account is on this subscription now: its plan and its
	// camera count are the subscription's.
	follows := false

	switch sub.Status {
	case SubActive, SubTrialing:
		// Paid: in service at once, from any state. From frozen nothing was
		// deleted; from ended the photos already thinned are gone.
		next.BillingStatus, next.BillingSource = plans.StatusActive, byCard
		next.GraceEndsAt, next.FrozenAt, next.HoldEndsAt = none, none, none
		next.PaidThrough = none
		if !sub.PeriodEnd.IsZero() {
			next.PaidThrough = at(sub.PeriodEnd)
		}
		next.CancelAtPeriodEnd, next.StripeSubscriptionID = sub.CancelAtPeriodEnd, ref
		follows = true
	case SubPastDue, SubUnpaid:
		switch status {
		case plans.StatusActive:
			next.BillingStatus, next.BillingSource = plans.StatusPastDue, byCard
			next.GraceEndsAt = at(plans.GraceEnd(now))
			follows = true
		case plans.StatusPastDue:
			follows = true // the grace it has stands
		case plans.StatusUnpaid, plans.StatusExempt:
			out.Flags = append(out.Flags, FlagOverdueBeforePaid)
		}
		if next.BillingSource == byCard {
			next.CancelAtPeriodEnd, next.StripeSubscriptionID = sub.CancelAtPeriodEnd, ref
		}
	case SubCanceled, SubPaused:
		if status == plans.StatusActive && cur.BillingSource == byCard {
			next.BillingStatus = plans.StatusFrozen
			next.FrozenAt, next.HoldEndsAt = at(now), at(plans.HoldEnd(now))
			next.GraceEndsAt = none
		}
		if sub.Status == SubCanceled {
			// A cancelled subscription is over: the account can buy another.
			if !cur.StripeSubscriptionID.Valid || cur.StripeSubscriptionID.String == sub.Ref {
				next.StripeSubscriptionID, next.CancelAtPeriodEnd = pgtype.Text{}, false
			}
		} else if next.BillingSource == byCard {
			next.StripeSubscriptionID = ref
		}
	case SubIncomplete:
		// The first payment has not gone through. Nothing yet.
	case SubIncompleteExpired:
		if cur.StripeSubscriptionID.Valid && cur.StripeSubscriptionID.String == sub.Ref {
			next.StripeSubscriptionID, next.CancelAtPeriodEnd = pgtype.Text{}, false
		}
	default:
		out.Flags = append(out.Flags, FlagUnknownStatus)
	}

	if follows {
		// Cameras paid for.
		if q := sub.Quantity; q >= 1 {
			if q > MaxCameraSeats {
				q = MaxCameraSeats
				out.Flags = append(out.Flags, FlagQuantityCapped)
			}
			seats := int32(q)
			next.CameraSeats = &seats
		}
		// The plan. One whose price is not in the map sets none.
		switch {
		case sub.Plan == "":
			out.Flags = append(out.Flags, FlagPriceNotInMap)
		case sub.Plan != cur.Plan.String || !cur.Plan.Valid:
			var curPlan, curRule *string
			if cur.Plan.Valid {
				curPlan = &cur.Plan.String
			}
			if cur.PhotoRetention.Valid {
				curRule = &cur.PhotoRetention.String
			}
			had := plans.For(true, curPlan, curRule).Retention
			gets := plans.For(true, &sub.Plan, curRule).Retention
			switch {
			// The project end date is the same before and after, so the two
			// rules alone decide.
			case !plans.Shorter(had, nil, gets, nil):
				next.Plan = pgtype.Text{String: sub.Plan, Valid: true}
			case plans.ValidRetention(had):
				// A downgrade never deletes by itself: the rule the account
				// had stays, written down, until staff clear it.
				next.Plan = pgtype.Text{String: sub.Plan, Valid: true}
				next.PhotoRetention = pgtype.Text{String: had, Valid: true}
				out.Flags = append(out.Flags, FlagRetentionKept)
			default:
				out.Flags = append(out.Flags, FlagPlanNotApplied)
			}
		}
	}

	// The last word, whatever happened above: this function does not end an
	// account and does not move a clock that is already running.
	if next.BillingStatus == plans.StatusEnded && cur.BillingStatus != plans.StatusEnded {
		next.BillingStatus = cur.BillingStatus
	}
	if cur.BillingStatus == plans.StatusPastDue && next.BillingStatus == plans.StatusPastDue {
		next.GraceEndsAt = cur.GraceEndsAt
	}
	if cur.BillingStatus == plans.StatusFrozen && next.BillingStatus == plans.StatusFrozen {
		next.FrozenAt, next.HoldEndsAt = cur.FrozenAt, cur.HoldEndsAt
	}

	out.Next, out.To = next, next.BillingStatus
	out.Changed = next.BillingStatus != cur.BillingStatus || next.BillingSource != cur.BillingSource ||
		!sameSeats(next.CameraSeats, cur.CameraSeats) || !sameTime(next.PaidThrough, cur.PaidThrough) ||
		!sameTime(next.GraceEndsAt, cur.GraceEndsAt) || !sameTime(next.FrozenAt, cur.FrozenAt) ||
		!sameTime(next.HoldEndsAt, cur.HoldEndsAt) || next.CancelAtPeriodEnd != cur.CancelAtPeriodEnd ||
		next.StripeSubscriptionID != cur.StripeSubscriptionID || next.Plan != cur.Plan || next.PhotoRetention != cur.PhotoRetention
	return out
}

func sameSeats(a, b *int32) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

func sameTime(a, b pgtype.Timestamptz) bool {
	return a.Valid == b.Valid && (!a.Valid || a.Time.Equal(b.Time))
}
