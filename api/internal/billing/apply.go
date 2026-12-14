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
	// FlagPriceNotInMap: a subscription of the customer is on a price
	// STRIPE_PRICES does not name. It never puts an account in service, and
	// an account following it has no live subscription.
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
	// FlagNotByCard: the account is billed by invoice, is exempt (arranged
	// with NationCam) or is a personal account; a subscription does nothing
	// to it.
	FlagNotByCard = "not_billed_by_card"
	// FlagCustomerMismatch: the subscription belongs to another customer
	// than the account's.
	FlagCustomerMismatch = "customer_mismatch"
	// FlagOverdueBeforePaid: the subscription is overdue but the account was
	// never active, so there is no service to keep for a grace.
	FlagOverdueBeforePaid = "overdue_before_first_payment"
	// FlagUnknownStatus: the provider used a status this build does not know.
	FlagUnknownStatus = "unknown_subscription_status"
	// FlagAccountMismatch: a checkout event named another account than the
	// one its customer belongs to. Recorded; nothing was changed.
	FlagAccountMismatch = "account_reference_mismatch"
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
// columns. It is pure: the account as read under its lock, the customer's
// standing as the provider gave it just now (Follow: the one subscription the
// account follows), and the time.
//
//	followed subscription         account             becomes
//	active, trialing              any but exempt      active; plan, cameras, paid period from the subscription
//	past_due, unpaid              active              past_due, grace = now + 14 days
//	                              past_due            unchanged: the grace is set once and a repeat does not move it
//	                              anything else       unchanged
//	none that is live: cancelled, active, past_due    frozen, hold = now + 90 days
//	paused, never completed, on   (billed by card)
//	a price not in the map, or    anything else       unchanged
//	no subscription at all
//	a status this build does      any                 unchanged, flagged
//	not know
//
// "No live subscription" is the customer's whole standing, not the newest
// subscription's status: an account in service by card whose customer has
// nothing live is frozen whatever else the customer has, because nothing else
// would ever stop serving it (the hourly job clocks only invoice accounts and
// graces).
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
//   - put an account in service on a price that is not a plan's
//     (FlagPriceNotInMap).
//   - touch an account NationCam arranged: one billed by invoice, an exempt
//     one, or a personal account (FlagNotByCard). A card subscription moves
//     only an account that is unpaid or already billed by card.
func Apply(cur db.GetAccountBillingRow, st Standing, now time.Time) Applied {
	next := db.ApplyAccountSubscriptionParams{
		AccountID: cur.AccountID, BillingStatus: cur.BillingStatus, BillingSource: cur.BillingSource,
		CameraSeats: cur.CameraSeats, PaidThrough: cur.PaidThrough, GraceEndsAt: cur.GraceEndsAt,
		FrozenAt: cur.FrozenAt, HoldEndsAt: cur.HoldEndsAt, CancelAtPeriodEnd: cur.CancelAtPeriodEnd,
		StripeSubscriptionID: cur.StripeSubscriptionID, Plan: cur.Plan, PhotoRetention: cur.PhotoRetention,
	}
	out := Applied{Next: next, From: cur.BillingStatus, To: cur.BillingStatus}
	if !st.Asked {
		return out
	}
	out.Flags = append(out.Flags, st.Flags...)
	sub := st.Sub
	status := cur.BillingStatus
	if status == "" {
		status = plans.StatusExempt
	}
	if cur.Personal || cur.BillingSource.String == "invoice" || status == plans.StatusExempt {
		if sub != nil {
			out.Flags = append(out.Flags, FlagNotByCard)
		}
		return out
	}
	if sub != nil && cur.StripeCustomerID.Valid && sub.CustomerRef != "" && sub.CustomerRef != cur.StripeCustomerID.String {
		out.Flags = append(out.Flags, FlagCustomerMismatch)
		return out
	}

	none := pgtype.Timestamptz{}
	at := func(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
	byCard := pgtype.Text{String: ProviderStripe, Valid: true}
	var ref pgtype.Text
	if sub != nil {
		ref = pgtype.Text{String: sub.Ref, Valid: sub.Ref != ""}
	}
	// follows says the account is on this subscription now: its plan and its
	// camera count are the subscription's.
	follows := false

	switch {
	case sub.Serves() && (sub.Status == SubActive || sub.Status == SubTrialing):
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
	case sub.Serves():
		// past_due, unpaid.
		switch status {
		case plans.StatusActive:
			next.BillingStatus, next.BillingSource = plans.StatusPastDue, byCard
			next.GraceEndsAt = at(plans.GraceEnd(now))
			follows = true
		case plans.StatusPastDue:
			follows = true // the grace it has stands
		case plans.StatusUnpaid:
			out.Flags = append(out.Flags, FlagOverdueBeforePaid)
		}
		if next.BillingSource == byCard {
			next.CancelAtPeriodEnd, next.StripeSubscriptionID = sub.CancelAtPeriodEnd, ref
		}
	case sub != nil && !sub.Live() && !sub.Terminal() && sub.Status != SubPaused && !sub.neverStarted():
		// A word this build does not know: nothing is taken away on a guess.
		out.Flags = append(out.Flags, FlagUnknownStatus)
	default:
		// The customer has no live subscription: nothing, one that is over or
		// paused, or one on a price that is no plan's. An account that was
		// being served by card stops being served, with the full hold.
		if (status == plans.StatusActive || status == plans.StatusPastDue) && cur.BillingSource == byCard {
			next.BillingStatus = plans.StatusFrozen
			next.FrozenAt, next.HoldEndsAt = at(now), at(plans.HoldEnd(now))
			next.GraceEndsAt = none
		}
		switch {
		case sub == nil || sub.Terminal():
			// Over: the account can buy another. An old subscription ending
			// does not take the id of the one the account is on.
			if sub == nil || !cur.StripeSubscriptionID.Valid || cur.StripeSubscriptionID.String == sub.Ref {
				next.StripeSubscriptionID, next.CancelAtPeriodEnd = pgtype.Text{}, false
			}
		case sub.Status == SubPaused && next.BillingSource == byCard:
			next.StripeSubscriptionID = ref
		}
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
		// The plan. (A subscription that Serves is on a plan's price.)
		if sub.Plan != cur.Plan.String || !cur.Plan.Valid {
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
