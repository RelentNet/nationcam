package billing

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

var applyNow = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)

// card is an account billed by card, in a status, with the dates that status
// needs.
func card(status string, mut ...func(*db.GetAccountBillingRow)) db.GetAccountBillingRow {
	r := db.GetAccountBillingRow{AccountID: 1, BillingStatus: status,
		StripeCustomerID: text("cus_test_1"), StripeSubscriptionID: text("sub_test_1")}
	switch status {
	case plans.StatusExempt, plans.StatusUnpaid:
		r.StripeSubscriptionID = pgtype.Text{}
	default:
		r.BillingSource, r.Plan = text(ProviderStripe), text(plans.Pro)
		seats := int32(2)
		r.CameraSeats = &seats
	}
	switch status {
	case plans.StatusPastDue:
		r.GraceEndsAt = ts(applyNow.Add(5 * day))
	case plans.StatusFrozen, plans.StatusEnded:
		r.FrozenAt, r.HoldEndsAt = ts(applyNow.Add(-10*day)), ts(applyNow.Add(80*day))
	}
	for _, m := range mut {
		m(&r)
	}
	return r
}

func subOf(status string, mut ...func(*Subscription)) *Subscription {
	s := &Subscription{Ref: "sub_test_1", CustomerRef: "cus_test_1", Status: status, Plan: plans.Pro, PriceRef: "price_test_pro",
		Quantity: 2, MonthlyCents: 22900, PeriodEnd: applyNow.Add(30 * day)}
	for _, m := range mut {
		m(s)
	}
	return s
}

// applyOne is Apply for a customer whose only subscription is sub (nil:
// none), as the Reconciler would hand it over: through Follow, with the
// account's stored subscription id.
func applyOne(cur db.GetAccountBillingRow, sub *Subscription, now time.Time) Applied {
	var subs []*Subscription
	if sub != nil {
		subs = []*Subscription{sub}
	}
	return Apply(cur, Follow(cur.StripeSubscriptionID.String, subs), now)
}

var (
	accountStatuses = []string{plans.StatusExempt, plans.StatusUnpaid, plans.StatusActive, plans.StatusPastDue, plans.StatusFrozen, plans.StatusEnded}
	subStatuses     = []string{SubActive, SubTrialing, SubPastDue, SubUnpaid, SubCanceled, SubPaused, SubIncomplete, SubIncompleteExpired, "something_new"}
)

// Every subscription status against every account status: the whole table in
// Apply's comment, and the three things that never happen in any cell.
func TestApplyTable(t *testing.T) {
	want := func(sub, account string) string {
		// An exempt account is arranged with NationCam: nothing a card
		// subscription says moves it.
		if account == plans.StatusExempt {
			return account
		}
		switch sub {
		case SubActive, SubTrialing:
			return plans.StatusActive
		case SubPastDue, SubUnpaid:
			if account == plans.StatusActive {
				return plans.StatusPastDue
			}
		case SubCanceled, SubPaused, SubIncomplete, SubIncompleteExpired:
			// No live subscription: an account being served by card stops
			// being served.
			if account == plans.StatusActive || account == plans.StatusPastDue {
				return plans.StatusFrozen
			}
		}
		return account
	}
	for _, account := range accountStatuses {
		for _, sub := range subStatuses {
			cur := card(account)
			a := applyOne(cur, subOf(sub), applyNow)
			name := sub + " on " + account
			if a.To != want(sub, account) || a.From != account || a.Next.BillingStatus != a.To {
				t.Errorf("%s: %s -> %s, want %s", name, a.From, a.To, want(sub, account))
			}
			// Never ended, unless it already was.
			if a.To == plans.StatusEnded && account != plans.StatusEnded {
				t.Errorf("%s: a subscription ended an account", name)
			}
			// A grace or a hold that is running is not moved.
			if account == plans.StatusPastDue && a.To == plans.StatusPastDue && !sameTime(a.Next.GraceEndsAt, cur.GraceEndsAt) {
				t.Errorf("%s: the grace moved from %v to %v", name, cur.GraceEndsAt.Time, a.Next.GraceEndsAt.Time)
			}
			if account == plans.StatusFrozen && a.To == plans.StatusFrozen &&
				(!sameTime(a.Next.HoldEndsAt, cur.HoldEndsAt) || !sameTime(a.Next.FrozenAt, cur.FrozenAt)) {
				t.Errorf("%s: the hold moved", name)
			}
			// The table's CHECKs.
			if a.To != plans.StatusExempt && a.To != plans.StatusUnpaid && !a.Next.BillingSource.Valid {
				t.Errorf("%s: %s with no source", name, a.To)
			}
			if a.To == plans.StatusPastDue && !a.Next.GraceEndsAt.Valid {
				t.Errorf("%s: past_due with no grace", name)
			}
			if a.To == plans.StatusFrozen && !a.Next.HoldEndsAt.Valid {
				t.Errorf("%s: frozen with no hold", name)
			}
			// The plan is never taken away.
			if cur.Plan.Valid && !a.Next.Plan.Valid {
				t.Errorf("%s: the plan was cleared", name)
			}
			if account == plans.StatusExempt {
				// (Flagged whenever there was a subscription worth the name.)
				never := sub == SubIncomplete || sub == SubIncompleteExpired
				if a.Changed || slices.Contains(a.Flags, FlagNotByCard) == never {
					t.Errorf("%s: an exempt account was touched: changed %v flags %v", name, a.Changed, a.Flags)
				}
			} else if (sub == "something_new") != slices.Contains(a.Flags, FlagUnknownStatus) {
				t.Errorf("%s: flags = %v", name, a.Flags)
			}
			// Applying the answer again changes nothing more.
			again := cur
			again.BillingStatus, again.BillingSource, again.CameraSeats, again.PaidThrough = a.Next.BillingStatus, a.Next.BillingSource, a.Next.CameraSeats, a.Next.PaidThrough
			again.GraceEndsAt, again.FrozenAt, again.HoldEndsAt = a.Next.GraceEndsAt, a.Next.FrozenAt, a.Next.HoldEndsAt
			again.CancelAtPeriodEnd, again.StripeSubscriptionID = a.Next.CancelAtPeriodEnd, a.Next.StripeSubscriptionID
			again.Plan, again.PhotoRetention = a.Next.Plan, a.Next.PhotoRetention
			if b := applyOne(again, subOf(sub), applyNow.Add(time.Hour)); b.Changed {
				t.Errorf("%s: applying it twice changed the account again: %+v", name, b.Next)
			}
		}
	}
}

func TestApplyPaidSetsEverythingFromTheSubscription(t *testing.T) {
	a := applyOne(card(plans.StatusUnpaid), subOf(SubActive, func(s *Subscription) { s.Quantity, s.Plan = 5, plans.Essential }), applyNow)
	n := a.Next
	if !a.Changed || n.BillingStatus != plans.StatusActive || n.BillingSource.String != ProviderStripe ||
		n.Plan.String != plans.Essential || n.CameraSeats == nil || *n.CameraSeats != 5 ||
		!n.PaidThrough.Time.Equal(applyNow.Add(30*day)) || n.StripeSubscriptionID.String != "sub_test_1" ||
		n.GraceEndsAt.Valid || n.HoldEndsAt.Valid || n.FrozenAt.Valid || n.PhotoRetention.Valid || len(a.Flags) != 0 {
		t.Errorf("first payment: %+v flags %v", n, a.Flags)
	}
	// Paid again from frozen, ended and past_due: back in service, clocks
	// cleared, plan kept.
	for _, from := range []string{plans.StatusFrozen, plans.StatusEnded, plans.StatusPastDue} {
		a := applyOne(card(from), subOf(SubActive), applyNow)
		if a.To != plans.StatusActive || a.Next.GraceEndsAt.Valid || a.Next.HoldEndsAt.Valid || a.Next.FrozenAt.Valid || a.Next.Plan.String != plans.Pro {
			t.Errorf("paid from %s: %+v", from, a.Next)
		}
	}
}

func TestApplyGraceIsSetOnceAndHoldStartsOnCancel(t *testing.T) {
	a := applyOne(card(plans.StatusActive), subOf(SubPastDue), applyNow)
	if a.To != plans.StatusPastDue || !a.Next.GraceEndsAt.Time.Equal(plans.GraceEnd(applyNow)) {
		t.Fatalf("payment failed: %+v", a.Next)
	}
	// The same news a week later moves nothing.
	cur := card(plans.StatusPastDue, func(r *db.GetAccountBillingRow) { r.GraceEndsAt = a.Next.GraceEndsAt })
	b := applyOne(cur, subOf(SubPastDue), applyNow.Add(7*day))
	if b.Changed || !b.Next.GraceEndsAt.Time.Equal(plans.GraceEnd(applyNow)) {
		t.Errorf("a repeat moved the grace: %+v", b.Next)
	}
	// Stripe giving up (unpaid) while past due: still past due, on the grace
	// it had. The job freezes it when that ends.
	c := applyOne(cur, subOf(SubUnpaid), applyNow.Add(7*day))
	if c.To != plans.StatusPastDue || !c.Next.GraceEndsAt.Time.Equal(plans.GraceEnd(applyNow)) {
		t.Errorf("unpaid while past due: %+v", c.Next)
	}
	// The subscription ending while past due (the customer cancels, or Stripe
	// is set to cancel after its retries): there is no live subscription any
	// more, so the account is frozen then, with the full hold. (Before
	// DAN-627's review this test held it on its grace; the rule is now that an
	// account in service by card with no live subscription is frozen.)
	for _, s := range []string{SubCanceled, SubPaused} {
		at := applyNow.Add(7 * day)
		c := applyOne(cur, subOf(s), at)
		if c.To != plans.StatusFrozen || !c.Next.HoldEndsAt.Time.Equal(plans.HoldEnd(at)) || !c.Next.FrozenAt.Time.Equal(at) || c.Next.GraceEndsAt.Valid {
			t.Errorf("%s while past due: %+v", s, c.Next)
		}
	}

	// A paid-up customer's subscription ends (cancel at period end, when the
	// period ends): frozen, with the full hold and no grace.
	f := applyOne(card(plans.StatusActive, func(r *db.GetAccountBillingRow) { r.CancelAtPeriodEnd = true }), subOf(SubCanceled), applyNow)
	if f.To != plans.StatusFrozen || !f.Next.FrozenAt.Time.Equal(applyNow) || !f.Next.HoldEndsAt.Time.Equal(plans.HoldEnd(applyNow)) ||
		f.Next.GraceEndsAt.Valid || f.Next.StripeSubscriptionID.Valid || f.Next.CancelAtPeriodEnd || f.Next.Plan.String != plans.Pro {
		t.Errorf("cancelled: %+v", f.Next)
	}
	// While it is only scheduled, the account stays active and says so.
	s := applyOne(card(plans.StatusActive), subOf(SubActive, func(s *Subscription) { s.CancelAtPeriodEnd = true }), applyNow)
	if s.To != plans.StatusActive || !s.Next.CancelAtPeriodEnd || !s.Changed {
		t.Errorf("cancel scheduled: %+v", s.Next)
	}
}

func TestApplyNeverTakesServiceFromAnAccountStaffHoldActive(t *testing.T) {
	until := applyNow.Add(10 * day)
	held := func(r *db.GetAccountBillingRow) {
		r.ServiceOverride, r.ServiceOverrideUntil = text(plans.OverrideActive), ts(until)
	}
	for _, s := range []string{SubPastDue, SubUnpaid, SubCanceled, SubPaused} {
		cur := card(plans.StatusActive, held)
		a := applyOne(cur, subOf(s), applyNow)
		after := cur
		after.BillingStatus, after.GraceEndsAt, after.HoldEndsAt = a.Next.BillingStatus, a.Next.GraceEndsAt, a.Next.HoldEndsAt
		// Whatever was recorded, the account is served in full for as long
		// as the override applies.
		if svc := ColumnsOf(after).Resolve(applyNow); !svc.PrivateOn || !svc.Spec.Paid {
			t.Errorf("%s under an active override: service = %+v", s, svc)
		}
		if svc := ColumnsOf(after).Resolve(until.Add(-time.Second)); !svc.PrivateOn {
			t.Errorf("%s: service stopped before the override ended", s)
		}
		// And when it ends, the clock that was recorded restarts in full
		// from that moment: the time held active did not count.
		field, date, ok := OverrideEnded(a.To, until, a.Next.GraceEndsAt, a.Next.HoldEndsAt)
		switch a.To {
		case plans.StatusPastDue:
			if !ok || field != "grace_ends_at" || !date.Equal(plans.GraceEnd(until)) {
				t.Errorf("%s: grace after the override = %v %v", s, field, date)
			}
		case plans.StatusFrozen:
			if !ok || field != "hold_ends_at" || !date.Equal(plans.HoldEnd(until)) {
				t.Errorf("%s: hold after the override = %v %v", s, field, date)
			}
		default:
			t.Errorf("%s: unexpected status %s", s, a.To)
		}
	}
	// A frozen override wins over a payment: the status is active, the
	// service is not.
	cur := card(plans.StatusFrozen, func(r *db.GetAccountBillingRow) { r.ServiceOverride = text(plans.OverrideFrozen) })
	a := applyOne(cur, subOf(SubActive), applyNow)
	cur.BillingStatus, cur.HoldEndsAt = a.Next.BillingStatus, a.Next.HoldEndsAt
	if a.To != plans.StatusActive || ColumnsOf(cur).Resolve(applyNow).PrivateOn {
		t.Errorf("payment under a frozen override: to %s, on %v", a.To, ColumnsOf(cur).Resolve(applyNow).PrivateOn)
	}
}

func TestApplyDowngradeKeepsTheLongerRetention(t *testing.T) {
	// Premium (permanent) down to Essential (project + 1 year).
	cur := card(plans.StatusActive, func(r *db.GetAccountBillingRow) { r.Plan = text(plans.Premium) })
	a := applyOne(cur, subOf(SubActive, func(s *Subscription) { s.Plan = plans.Essential }), applyNow)
	if a.Next.Plan.String != plans.Essential || a.Next.PhotoRetention.String != plans.RetentionPermanent || !slices.Contains(a.Flags, FlagRetentionKept) {
		t.Fatalf("downgrade: plan %v retention %v flags %v", a.Next.Plan, a.Next.PhotoRetention, a.Flags)
	}
	// What the account is served with afterwards keeps photos as long as
	// before, and the capture speed is the new plan's.
	spec := plans.For(true, &a.Next.Plan.String, &a.Next.PhotoRetention.String)
	if spec.Retention != plans.RetentionPermanent || spec.FastestCaptureMinutes != 15 {
		t.Errorf("after the downgrade: %+v", spec)
	}
	// Pro (3 years) down to Essential too.
	cur.Plan = text(plans.Pro)
	if a := applyOne(cur, subOf(SubActive, func(s *Subscription) { s.Plan = plans.Essential }), applyNow); a.Next.PhotoRetention.String != plans.Retention3Y {
		t.Errorf("pro to essential: %+v", a.Next.PhotoRetention)
	}
	// An upgrade pins nothing.
	cur.Plan = text(plans.Essential)
	if a := applyOne(cur, subOf(SubActive, func(s *Subscription) { s.Plan = plans.Premium }), applyNow); a.Next.Plan.String != plans.Premium || a.Next.PhotoRetention.Valid || len(a.Flags) != 0 {
		t.Errorf("upgrade: %+v %v", a.Next, a.Flags)
	}
	// A rule staff set stays whatever the plan does.
	cur.Plan, cur.PhotoRetention = text(plans.Premium), text(plans.Retention3Y)
	if a := applyOne(cur, subOf(SubActive, func(s *Subscription) { s.Plan = plans.Essential }), applyNow); a.Next.PhotoRetention.String != plans.Retention3Y || a.Next.Plan.String != plans.Essential {
		t.Errorf("staff's rule: %+v", a.Next)
	}
	// A rule this build does not know: the plan is left alone.
	cur.Plan, cur.PhotoRetention = text("platinum"), pgtype.Text{}
	if a := applyOne(cur, subOf(SubActive, func(s *Subscription) { s.Plan = plans.Essential }), applyNow); a.Next.Plan.String != "platinum" || !slices.Contains(a.Flags, FlagPlanNotApplied) {
		t.Errorf("unknown rule: %+v %v", a.Next.Plan, a.Flags)
	}
}

func TestApplyOddSubscriptions(t *testing.T) {
	// A price that is not in the map never puts an account in service: the
	// account stays as it was, and it is flagged. (This test used to expect
	// `active` with no plan: a buyer of anything else sold on the same Stripe
	// account would have been served.)
	a := applyOne(card(plans.StatusUnpaid), subOf(SubActive, func(s *Subscription) { s.Plan, s.PriceRef = "", "price_test_UNKNOWN" }), applyNow)
	if a.Changed || a.To != plans.StatusUnpaid || a.Next.Plan.Valid || !slices.Contains(a.Flags, FlagPriceNotInMap) {
		t.Errorf("unknown price: %+v %v", a.Next, a.Flags)
	}
	// An account following a subscription that moved to such a price has no
	// live subscription: frozen, its plan kept, its subscription still known.
	a = applyOne(card(plans.StatusActive), subOf(SubActive, func(s *Subscription) { s.Plan = "" }), applyNow)
	if a.To != plans.StatusFrozen || a.Next.Plan.String != plans.Pro || a.Next.StripeSubscriptionID.String != "sub_test_1" || !slices.Contains(a.Flags, FlagPriceNotInMap) {
		t.Errorf("unknown price on a planned account: %+v %v", a.Next, a.Flags)
	}
	// More cameras than an account can hold.
	a = applyOne(card(plans.StatusActive), subOf(SubActive, func(s *Subscription) { s.Quantity = 9000 }), applyNow)
	if *a.Next.CameraSeats != MaxCameraSeats || !slices.Contains(a.Flags, FlagQuantityCapped) {
		t.Errorf("9000 cameras: %v %v", *a.Next.CameraSeats, a.Flags)
	}
	// Overdue before it was ever paid: no grace to give.
	a = applyOne(card(plans.StatusUnpaid), subOf(SubPastDue), applyNow)
	if a.Changed || !slices.Contains(a.Flags, FlagOverdueBeforePaid) {
		t.Errorf("overdue before paid: %+v %v", a.Next, a.Flags)
	}
	// An account with no customer at the provider was not asked about:
	// nothing changes.
	if a := Apply(card(plans.StatusActive), Standing{}, applyNow); a.Changed {
		t.Errorf("an account with no customer was changed: %+v", a.Next)
	}
	// A customer with no subscription at all: an account in service by card
	// is frozen (nothing else would ever stop serving it); any other is left.
	if a := applyOne(card(plans.StatusActive), nil, applyNow); a.To != plans.StatusFrozen || a.Next.StripeSubscriptionID.Valid {
		t.Errorf("no subscription on an active account: %+v", a.Next)
	}
	for _, status := range []string{plans.StatusUnpaid, plans.StatusFrozen, plans.StatusEnded} {
		if a := applyOne(card(status), nil, applyNow); a.To != status {
			t.Errorf("no subscription on %s: -> %s", status, a.To)
		}
	}
	// An account billed by invoice, and a personal one, are not a
	// subscription's to move.
	inv := card(plans.StatusActive, func(r *db.GetAccountBillingRow) { r.BillingSource = text("invoice") })
	if a := applyOne(inv, subOf(SubCanceled), applyNow); a.Changed || !slices.Contains(a.Flags, FlagNotByCard) {
		t.Errorf("invoice account: %+v %v", a.Next, a.Flags)
	}
	personal := card(plans.StatusUnpaid, func(r *db.GetAccountBillingRow) { r.Personal = true })
	if a := applyOne(personal, subOf(SubActive), applyNow); a.Changed || !slices.Contains(a.Flags, FlagNotByCard) {
		t.Errorf("personal account: %+v %v", a.Next, a.Flags)
	}
	// Another customer's subscription.
	if a := applyOne(card(plans.StatusUnpaid), subOf(SubActive, func(s *Subscription) { s.CustomerRef = "cus_test_SOMEONE_ELSE" }), applyNow); a.Changed || !slices.Contains(a.Flags, FlagCustomerMismatch) {
		t.Errorf("another customer: %+v %v", a.Next, a.Flags)
	}
	// A cancelled subscription that is not the one on the account (an old
	// one) does not take the current one's id away.
	cur := card(plans.StatusFrozen, func(r *db.GetAccountBillingRow) { r.StripeSubscriptionID = text("sub_test_CURRENT") })
	if a := applyOne(cur, subOf(SubCanceled), applyNow); a.Next.StripeSubscriptionID.String != "sub_test_CURRENT" {
		t.Errorf("an old cancelled subscription cleared the id: %+v", a.Next.StripeSubscriptionID)
	}
}

// Follow: which of a customer's subscriptions an account follows.
func TestFollow(t *testing.T) {
	sub := func(ref, status string) *Subscription {
		return &Subscription{Ref: ref, CustomerRef: "cus_test_1", Status: status, Plan: plans.Pro}
	}
	unmapped := func(ref, status string) *Subscription {
		return &Subscription{Ref: ref, CustomerRef: "cus_test_1", Status: status, PriceRef: "price_test_OTHER"}
	}
	cases := []struct {
		name   string
		stored string
		subs   []*Subscription // newest first
		want   string          // the Ref followed; "" for none
		flag   bool
	}{
		{"nothing", "", nil, "", false},
		{"the stored one while it runs", "A", []*Subscription{sub("B", SubActive), sub("A", SubActive)}, "A", false},
		{"the stored one while it is owed for", "A", []*Subscription{sub("B", SubActive), sub("A", SubPastDue)}, "A", false},
		{"a newer failed one does not hide the stored one", "A", []*Subscription{sub("B", SubIncompleteExpired), sub("A", SubActive)}, "A", false},
		{"nor hide that it was cancelled", "A", []*Subscription{sub("B", SubIncompleteExpired), sub("A", SubCanceled)}, "A", false},
		{"nor does one still being paid for the first time", "A", []*Subscription{sub("B", SubIncomplete), sub("A", SubCanceled)}, "A", false},
		{"stored cancelled, another live: the live one", "A", []*Subscription{sub("A", SubCanceled), sub("B", SubActive)}, "B", false},
		{"stored cancelled, a newer live one", "A", []*Subscription{sub("B", SubTrialing), sub("A", SubCanceled)}, "B", false},
		{"none stored: the newest live", "", []*Subscription{sub("C", SubIncompleteExpired), sub("B", SubActive), sub("A", SubActive)}, "B", false},
		{"none stored, only failed ones", "", []*Subscription{sub("B", SubIncompleteExpired), sub("A", SubIncomplete)}, "", false},
		{"none stored, a cancelled and a failed", "", []*Subscription{sub("B", SubIncompleteExpired), sub("A", SubCanceled)}, "A", false},
		{"stored gone at the provider, another live", "GONE", []*Subscription{sub("B", SubActive)}, "B", false},
		{"stored paused is followed", "A", []*Subscription{sub("A", SubPaused)}, "A", false},
		{"a price not in the map is not served on", "", []*Subscription{unmapped("X", SubActive)}, "X", true},
		{"nor chosen over a plan's", "", []*Subscription{unmapped("X", SubActive), sub("A", SubActive)}, "A", true},
		{"stored moved to such a price, another live", "A", []*Subscription{unmapped("A", SubActive), sub("B", SubActive)}, "B", true},
	}
	for _, c := range cases {
		st := Follow(c.stored, c.subs)
		got := ""
		if st.Sub != nil {
			got = st.Sub.Ref
		}
		if !st.Asked || got != c.want || slices.Contains(st.Flags, FlagPriceNotInMap) != c.flag {
			t.Errorf("%s: followed %q (flags %v), want %q", c.name, got, st.Flags, c.want)
		}
		if st.Sub != nil && st.Sub.neverStarted() {
			t.Errorf("%s: a subscription that never started was followed", c.name)
		}
	}
	// What is followed for the record when nothing is live never serves.
	if st := Follow("", []*Subscription{unmapped("X", SubActive)}); st.Sub.Serves() {
		t.Error("a subscription on an unknown price serves")
	}
}

// Every pair of subscriptions a customer can have, with either one the
// account's stored one, against an account in service by card. The account
// stays in service exactly when the subscription Follow picks is live, and is
// frozen otherwise: a second subscription can neither hide that the first
// ended nor keep an account alive that follows another.
func TestApplyOverTwoSubscriptions(t *testing.T) {
	statuses := []string{SubActive, SubTrialing, SubPastDue, SubUnpaid, SubCanceled, SubPaused, SubIncomplete, SubIncompleteExpired}
	live := func(s string) bool {
		return s == SubActive || s == SubTrialing || s == SubPastDue || s == SubUnpaid
	}
	started := func(s string) bool { return s != SubIncomplete && s != SubIncompleteExpired }
	for _, account := range []string{plans.StatusActive, plans.StatusPastDue} {
		for _, older := range statuses {
			for _, newer := range statuses {
				for _, stored := range []string{"sub_old", "sub_new", ""} {
					name := fmt.Sprintf("%s account, old %s, new %s, stored %q", account, older, newer, stored)
					cur := card(account, func(r *db.GetAccountBillingRow) { r.StripeSubscriptionID = text(stored) })
					subs := []*Subscription{
						subOf(newer, func(s *Subscription) { s.Ref = "sub_new" }),
						subOf(older, func(s *Subscription) { s.Ref = "sub_old" }),
					}
					a := Apply(cur, Follow(stored, subs), applyNow)

					// Which one decides, said here independently of Follow.
					mine := map[string]string{"sub_old": older, "sub_new": newer}[stored]
					var decides string
					switch {
					case stored != "" && started(mine) && mine != SubCanceled:
						decides = mine // the one the account is on, while it is not over
					case live(newer):
						decides = newer
					case live(older):
						decides = older
					}
					want := account
					switch {
					case decides == SubActive || decides == SubTrialing:
						want = plans.StatusActive
					case decides == SubPastDue || decides == SubUnpaid:
						want = plans.StatusPastDue
					default:
						want = plans.StatusFrozen
					}
					if a.To != want {
						t.Errorf("%s: -> %s, want %s", name, a.To, want)
					}
					if a.To == plans.StatusFrozen && (!a.Next.HoldEndsAt.Time.Equal(plans.HoldEnd(applyNow)) || a.Next.GraceEndsAt.Valid) {
						t.Errorf("%s: frozen without the full hold: %+v", name, a.Next)
					}
					if a.To == plans.StatusEnded {
						t.Errorf("%s: ended", name)
					}
				}
			}
		}
	}

	// The review's sequence, step by step: two checkouts were started; A was
	// paid, B failed and expired (and is the newer), then A is cancelled.
	cur := card(plans.StatusActive, func(r *db.GetAccountBillingRow) { r.StripeSubscriptionID = text("sub_A") })
	a := subOf(SubCanceled, func(s *Subscription) { s.Ref = "sub_A" })
	b := subOf(SubIncompleteExpired, func(s *Subscription) { s.Ref = "sub_B" })
	got := Apply(cur, Follow("sub_A", []*Subscription{b, a}), applyNow)
	if got.To != plans.StatusFrozen || got.Next.StripeSubscriptionID.Valid {
		t.Errorf("A cancelled behind a newer failed B: -> %s, subscription %v", got.To, got.Next.StripeSubscriptionID)
	}
}

// An account NationCam arranged is never moved by anything a card
// subscription says: exempt (with or without a plan) and billed by invoice,
// in every status, against every subscription status.
func TestApplyNeverMovesAStaffArrangedAccount(t *testing.T) {
	arranged := map[string]db.GetAccountBillingRow{
		"exempt":             card(plans.StatusExempt),
		"exempt on a plan":   card(plans.StatusExempt, func(r *db.GetAccountBillingRow) { r.Plan = text(plans.Premium) }),
		"exempt, status ''":  card("", func(r *db.GetAccountBillingRow) { r.BillingSource, r.Plan = pgtype.Text{}, pgtype.Text{} }),
		"invoice, active":    card(plans.StatusActive, func(r *db.GetAccountBillingRow) { r.BillingSource = text("invoice") }),
		"invoice, past due":  card(plans.StatusPastDue, func(r *db.GetAccountBillingRow) { r.BillingSource = text("invoice") }),
		"invoice, frozen":    card(plans.StatusFrozen, func(r *db.GetAccountBillingRow) { r.BillingSource = text("invoice") }),
		"invoice, ended":     card(plans.StatusEnded, func(r *db.GetAccountBillingRow) { r.BillingSource = text("invoice") }),
		"a personal account": card(plans.StatusUnpaid, func(r *db.GetAccountBillingRow) { r.Personal = true }),
	}
	for name, cur := range arranged {
		for _, s := range subStatuses {
			never := s == SubIncomplete || s == SubIncompleteExpired
			if a := applyOne(cur, subOf(s), applyNow); a.Changed || a.To != cur.BillingStatus || slices.Contains(a.Flags, FlagNotByCard) == never {
				t.Errorf("%s, subscription %s: changed %v -> %s flags %v", name, s, a.Changed, a.To, a.Flags)
			}
		}
		if a := applyOne(cur, nil, applyNow); a.Changed {
			t.Errorf("%s, no subscription: changed", name)
		}
	}
}
