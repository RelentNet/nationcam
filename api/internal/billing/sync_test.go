package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// The card-payment queries of the in-memory store (job_test.go has the rest).
// sql/billing_test.go holds the real ones to the same behaviour.

func (m *memStore) GetAccountByStripeCustomer(_ context.Context, customer string) (int32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.ids() {
		if a := m.accounts[id]; a.StripeCustomerID.Valid && a.StripeCustomerID.String == customer {
			return id, nil
		}
	}
	return 0, pgx.ErrNoRows
}

func (m *memStore) SetAccountStripeCustomer(_ context.Context, arg db.SetAccountStripeCustomerParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.accounts[arg.AccountID]
	if a == nil || a.StripeCustomerID.Valid {
		return 0, nil
	}
	a.StripeCustomerID = text(arg.Customer)
	return 1, nil
}

func (m *memStore) ListStripeAccounts(context.Context) ([]int32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []int32
	for _, id := range m.ids() {
		if m.accounts[id].StripeCustomerID.Valid {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// ApplyAccountSubscription keeps the SQL's own guards: never ended, and a
// running grace or hold only ever later.
func (m *memStore) ApplyAccountSubscription(_ context.Context, arg db.ApplyAccountSubscriptionParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failTx != nil {
		return 0, m.failTx
	}
	a := m.accounts[arg.AccountID]
	if a == nil || (arg.BillingStatus == plans.StatusEnded && a.BillingStatus != plans.StatusEnded) {
		return 0, nil
	}
	later := func(cur, next pgtype.Timestamptz) pgtype.Timestamptz {
		if cur.Valid && (!next.Valid || cur.Time.After(next.Time)) {
			return cur
		}
		return next
	}
	if a.BillingStatus == plans.StatusPastDue && arg.BillingStatus == plans.StatusPastDue {
		arg.GraceEndsAt = later(a.GraceEndsAt, arg.GraceEndsAt)
	}
	if a.BillingStatus == plans.StatusFrozen && arg.BillingStatus == plans.StatusFrozen {
		arg.HoldEndsAt = later(a.HoldEndsAt, arg.HoldEndsAt)
	}
	a.BillingStatus, a.BillingSource, a.CameraSeats, a.PaidThrough = arg.BillingStatus, arg.BillingSource, arg.CameraSeats, arg.PaidThrough
	a.GraceEndsAt, a.FrozenAt, a.HoldEndsAt = arg.GraceEndsAt, arg.FrozenAt, arg.HoldEndsAt
	a.CancelAtPeriodEnd, a.StripeSubscriptionID = arg.CancelAtPeriodEnd, arg.StripeSubscriptionID
	a.Plan, a.PhotoRetention = arg.Plan, arg.PhotoRetention
	return 1, nil
}

func (m *memStore) BillingEventSeen(_ context.Context, arg db.BillingEventSeenParams) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.events {
		if e.Provider == arg.Provider && e.ProviderEventID.Valid && e.ProviderEventID.String == arg.ProviderEventID {
			return true, nil
		}
	}
	return false, nil
}

// ── The rig ──────────────────────────────────────────────────────────

type payRig struct {
	t     *testing.T
	st    *memStore
	fake  *Fake
	fs    *fakeStreams
	c     *clock
	rec   Reconciler
	job   *Job
	seq   int
	cus   string
	notes *[]string
}

type noteTaker struct{ notes *[]string }

func (n noteTaker) Notify(_ context.Context, id int32, kind string, _ map[string]any) bool {
	*n.notes = append(*n.notes, fmt.Sprintf("%d:%s", id, kind))
	return true
}

// newPayRig is one company account (id 1) that has just been made by a
// customer: unpaid, no plan, with a customer at the provider and two cameras,
// one private and one public, both running.
func newPayRig(t *testing.T) *payRig {
	t.Helper()
	acct := &memAccount{}
	acct.AccountID, acct.BillingStatus, acct.StripeCustomerID = 1, plans.StatusUnpaid, text(FakeCustomerRef(1))
	acct.streams = []db.ListAccountStreamsRow{{VideoID: 10, StreamID: "s10", Private: true}, {VideoID: 11, StreamID: "s11"}}
	job, st, fs, c := newJob(acct)
	notes := &[]string{}
	n := noteTaker{notes}
	job.Notifier = n
	fake := NewFake("whsec_test_NOT_A_REAL_SECRET")
	return &payRig{t: t, st: st, fake: fake, fs: fs, c: c, job: job, cus: FakeCustomerRef(1), notes: notes,
		rec: Reconciler{Store: st, Provider: fake, Streams: fs, Notifier: n, Now: c.now, Tx: st.rollbackTx}}
}

// rollbackTx is a transaction over the in-memory store as far as a reconcile
// needs one: when fn fails, the accounts and the ledger are put back as they
// were. (Camera marks are written by Syncer in transactions of its own.)
func (m *memStore) rollbackTx(_ context.Context, fn func(q ReconcileStore) error) error {
	m.mu.Lock()
	events := len(m.events)
	saved := map[int32]memAccount{}
	for id, a := range m.accounts {
		saved[id] = *a
	}
	m.mu.Unlock()
	err := fn(m)
	if err != nil {
		m.mu.Lock()
		m.events = m.events[:events]
		for id, a := range saved {
			*m.accounts[id] = a
		}
		m.mu.Unlock()
	}
	return err
}

// event plays the provider sending an event about the account's customer.
func (r *payRig) event(kind string) Outcome {
	r.t.Helper()
	r.seq++
	out, err := r.rec.Event(context.Background(), Event{ID: fmt.Sprintf("evt_test_%04d", r.seq), Type: kind, CustomerRef: r.cus, AccountID: 1})
	if err != nil {
		r.t.Fatalf("%s: %v", kind, err)
	}
	return out
}

func (r *payRig) acct() *memAccount { return r.st.accounts[1] }

func (r *payRig) service() plans.Service {
	return ColumnsOf(r.acct().GetAccountBillingRow).Resolve(r.c.t)
}

func (r *payRig) want(step, status string, on bool) {
	r.t.Helper()
	if got := r.st.status(1); got != status {
		r.t.Fatalf("%s: status = %s, want %s", step, got, status)
	}
	if got := r.service().PrivateOn; got != on {
		r.t.Fatalf("%s: private cameras on = %v, want %v", step, got, on)
	}
}

// The whole life of a card account, with no Stripe: the fake provider says
// what the subscription is, events arrive, the hourly job runs on a clock.
func TestCardAccountLifecycle(t *testing.T) {
	r := newPayRig(t)
	ctx := context.Background()
	r.want("just made", plans.StatusUnpaid, false)

	// Checkout: the customer pays for Pro, two cameras. Three events arrive;
	// the first already finds the subscription active.
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_1", Status: SubActive, Plan: plans.Pro, PriceRef: "price_test_pro",
		Quantity: 2, MonthlyCents: 22900, PeriodEnd: t0.Add(30 * day)})
	if out := r.event("checkout.session.completed"); !out.Changed || out.From != plans.StatusUnpaid || out.To != plans.StatusActive {
		t.Fatalf("checkout: %+v", out)
	}
	for _, kind := range []string{"customer.subscription.created", "invoice.paid"} {
		if out := r.event(kind); out.Changed {
			t.Errorf("%s changed the account again: %+v", kind, out)
		}
	}
	r.want("paid", plans.StatusActive, true)
	a := r.acct()
	if a.Plan.String != plans.Pro || *a.CameraSeats != 2 || a.BillingSource.String != ProviderStripe ||
		!a.PaidThrough.Time.Equal(t0.Add(30*day)) || a.StripeSubscriptionID.String != "sub_test_1" {
		t.Errorf("after paying: %+v", a.GetAccountBillingRow)
	}
	if svc := r.service(); !svc.Spec.Paid || svc.Spec.Retention != plans.Retention3Y {
		t.Errorf("service after paying: %+v", svc)
	}
	if !slices.Contains(*r.notes, "1:"+NoticeWelcome) {
		t.Errorf("notices = %v", *r.notes)
	}
	// The job has nothing to do with a card account that is paid up, even
	// once its paid period is over: only the provider says a payment failed.
	r.c.t = t0.Add(31 * day)
	if res := r.job.RunOnce(ctx); res.ToPastDue+res.ToFrozen+res.ToEnded != 0 {
		t.Errorf("the job moved a paid card account: %+v", res)
	}

	// Payment fails: past due, everything still works, the grace is set.
	failedAt := r.c.t
	r.fake.Subs[r.cus][0].Status = SubPastDue
	if out := r.event("invoice.payment_failed"); out.To != plans.StatusPastDue {
		t.Fatalf("payment failed: %+v", out)
	}
	r.want("payment failed", plans.StatusPastDue, true)
	grace := plans.GraceEnd(failedAt)
	if !r.acct().GraceEndsAt.Time.Equal(grace) {
		t.Fatalf("grace = %v, want %v", r.acct().GraceEndsAt.Time, grace)
	}
	// Stripe tries again and fails again, days later: the grace does not move.
	r.c.t = failedAt.Add(5 * day)
	r.event("invoice.payment_failed")
	r.fake.Subs[r.cus][0].Status = SubUnpaid // retries exhausted
	r.event("customer.subscription.updated")
	if !r.acct().GraceEndsAt.Time.Equal(grace) {
		t.Fatalf("a repeat moved the grace to %v", r.acct().GraceEndsAt.Time)
	}
	r.want("still failing", plans.StatusPastDue, true)
	if n := len(r.fs.take()); n != 0 {
		t.Errorf("%d stream commands while still in service", n)
	}

	// The grace runs out: the job freezes the account and stops its private
	// stream. The public camera is left alone.
	r.c.t = grace.Add(-time.Minute)
	r.job.RunOnce(ctx)
	r.want("a minute before the grace ends", plans.StatusPastDue, true)
	r.c.t = grace
	r.job.RunOnce(ctx)
	r.want("grace over", plans.StatusFrozen, false)
	if got := r.fs.take(); !slices.Equal(got, []string{"stop s10"}) {
		t.Errorf("stream commands on freeze = %v", got)
	}
	hold := r.acct().HoldEndsAt.Time
	if !hold.Equal(plans.HoldEnd(grace)) {
		t.Errorf("hold = %v", hold)
	}
	if svc := r.service(); svc.Spec.Retention != plans.RetentionHold {
		t.Errorf("frozen retention = %s", svc.Spec.Retention)
	}
	// More bad news from the provider while frozen changes nothing: not the
	// hold, and never "ended".
	r.c.t = grace.Add(20 * day)
	for _, s := range []string{SubUnpaid, SubCanceled, SubPaused} {
		r.fake.Subs[r.cus][0].Status = s
		r.event("customer.subscription.updated")
		if got := r.st.status(1); got != plans.StatusFrozen || !r.acct().HoldEndsAt.Time.Equal(hold) {
			t.Fatalf("%s while frozen: status %s hold %v", s, got, r.acct().HoldEndsAt.Time)
		}
	}
	// (Each of those settles the streams again, which repeats the stop: that
	// is how Syncer works, and it never starts anything.)
	for _, cmd := range r.fs.take() {
		if cmd != "stop s10" {
			t.Errorf("stream command while frozen: %s", cmd)
		}
	}

	// Paid again: active at once, the stream a freeze stopped is started,
	// and nothing about the plan was lost.
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_2", Status: SubActive, Plan: plans.Pro, PriceRef: "price_test_pro",
		Quantity: 2, MonthlyCents: 22900, PeriodEnd: r.c.t.Add(30 * day)})
	if out := r.event("invoice.paid"); out.From != plans.StatusFrozen || out.To != plans.StatusActive {
		t.Fatalf("paid again: %+v", out)
	}
	r.want("paid again", plans.StatusActive, true)
	if got := r.fs.take(); !slices.Equal(got, []string{"start s10"}) {
		t.Errorf("stream commands on reactivation = %v", got)
	}
	a = r.acct()
	if a.GraceEndsAt.Valid || a.HoldEndsAt.Valid || a.FrozenAt.Valid || a.Plan.String != plans.Pro || r.st.stoppedAt(1).Valid {
		t.Errorf("after paying again: %+v", a.GetAccountBillingRow)
	}
	if !slices.Contains(*r.notes, "1:"+NoticeReactivated) || !slices.Contains(*r.notes, "1:"+NoticePaymentFailed) {
		t.Errorf("notices = %v", *r.notes)
	}

	// The customer cancels: active until the period ends, then frozen with
	// the 90-day hold and no grace.
	r.fake.Subs[r.cus][0].CancelAtPeriodEnd = true
	r.event("customer.subscription.updated")
	r.want("cancel scheduled", plans.StatusActive, true)
	if !r.acct().CancelAtPeriodEnd {
		t.Error("cancel_at_period_end was not recorded")
	}
	r.c.t = r.c.t.Add(30 * day)
	cancelledAt := r.c.t
	r.fake.Subs[r.cus][0].Status = SubCanceled
	r.event("customer.subscription.deleted")
	r.want("cancelled", plans.StatusFrozen, false)
	if a := r.acct(); !a.HoldEndsAt.Time.Equal(plans.HoldEnd(cancelledAt)) || a.GraceEndsAt.Valid || a.StripeSubscriptionID.Valid || a.Plan.String != plans.Pro {
		t.Errorf("after cancelling: %+v", a.GetAccountBillingRow)
	}
	if got := r.fs.take(); !slices.Equal(got, []string{"stop s10"}) {
		t.Errorf("stream commands on cancel = %v", got)
	}

	// Only the job ends an account, and only when the hold has run.
	r.c.t = plans.HoldEnd(cancelledAt).Add(-time.Hour)
	r.job.RunOnce(ctx)
	r.want("an hour before the hold ends", plans.StatusFrozen, false)
	r.c.t = plans.HoldEnd(cancelledAt)
	r.job.RunOnce(ctx)
	r.want("hold over", plans.StatusEnded, false)
	// And even then, a new subscription brings the account back.
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_3", Status: SubActive, Plan: plans.Essential, PriceRef: "price_test_essential",
		Quantity: 1, MonthlyCents: 7900, PeriodEnd: r.c.t.Add(30 * day)})
	r.event("checkout.session.completed")
	r.want("bought again", plans.StatusActive, true)
	// A cheaper plan than before: the longer rule is kept, written down.
	if a := r.acct(); a.Plan.String != plans.Essential || a.PhotoRetention.String != plans.Retention3Y {
		t.Errorf("downgrade on return: plan %v retention %v", a.Plan, a.PhotoRetention)
	}

	// The ledger: every event once, with what it did, and nothing in a
	// detail but ids, the plan, counts, cents, the status word and dates.
	allowed := []string{"customer", "subscription", "subscription_status", "price", "plan", "quantity", "monthly_cents",
		"cancel_at_period_end", "grace_ends_at", "hold_ends_at", "flags"}
	var moves []string
	for _, e := range r.st.events {
		if e.Provider != ProviderStripe {
			continue
		}
		if !e.ProviderEventID.Valid {
			t.Errorf("a provider row with no event id: %+v", e)
		}
		if e.FromStatus.Valid {
			moves = append(moves, e.Kind+" "+e.FromStatus.String+">"+e.ToStatus.String)
		}
		var d map[string]any
		if err := json.Unmarshal(e.Detail, &d); err != nil {
			t.Fatalf("detail: %v", err)
		}
		for k := range d {
			if !slices.Contains(allowed, k) {
				t.Errorf("detail of %s has %q", e.Kind, k)
			}
		}
	}
	wantMoves := []string{
		"checkout.session.completed unpaid>active", "invoice.payment_failed active>past_due",
		"invoice.paid frozen>active", "customer.subscription.deleted active>frozen", "checkout.session.completed ended>active",
	}
	if !slices.Equal(moves, wantMoves) {
		t.Errorf("moves in the ledger:\n got %v\nwant %v", moves, wantMoves)
	}
	if len(r.st.hooks) == 0 {
		t.Error("no account.billing_changed was queued")
	}
}

func TestEventDuplicateIsDoneOnce(t *testing.T) {
	r := newPayRig(t)
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_1", Status: SubActive, Plan: plans.Pro, Quantity: 1, MonthlyCents: 22900})
	ev := Event{ID: "evt_test_same", Type: "invoice.paid", CustomerRef: r.cus}
	first, err := r.rec.Event(context.Background(), ev)
	if err != nil || !first.Changed {
		t.Fatalf("first: %+v %v", first, err)
	}
	// The provider says something else by the time the same event comes
	// again: a repeat must not even ask.
	r.fake.Subs[r.cus][0].Status = SubCanceled
	calls, events := r.fake.Calls(), len(r.st.events)
	second, err := r.rec.Event(context.Background(), ev)
	if err != nil || !second.Duplicate || second.Changed {
		t.Fatalf("second: %+v %v", second, err)
	}
	if r.fake.Calls() != calls || len(r.st.events) != events || r.st.status(1) != plans.StatusActive {
		t.Errorf("a repeat did work: calls %d->%d, events %d->%d, status %s", calls, r.fake.Calls(), events, len(r.st.events), r.st.status(1))
	}

	// Two deliveries of one event racing: the second finds the row already
	// there when it comes to write, and writes nothing.
	r2 := newPayRig(t)
	r2.rec.Tx = nil // the in-memory rollback cannot nest; the real store's row lock makes the inner one wait instead
	r2.fake.Set(r2.cus, &Subscription{Ref: "sub_test_1", Status: SubActive, Plan: plans.Pro, Quantity: 1})
	race := Event{ID: "evt_test_race", Type: "invoice.paid", CustomerRef: r2.cus}
	fired := false
	r2.fake.OnSubscription = func(string) {
		if fired {
			return
		}
		fired = true
		// The other delivery gets there first, start to finish.
		if out, err := r2.rec.Event(context.Background(), race); err != nil || !out.Changed {
			t.Errorf("inner delivery: %+v %v", out, err)
		}
	}
	out, err := r2.rec.Event(context.Background(), race)
	if err != nil || !out.Duplicate || out.Changed {
		t.Errorf("outer delivery: %+v %v", out, err)
	}
	n := 0
	for _, e := range r2.st.events {
		if e.ProviderEventID.String == "evt_test_race" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the event is in the ledger %d times", n)
	}
}

// Events say "look at this customer"; what is applied is what the provider
// says now. So the order they arrive in does not matter.
func TestEventsOutOfOrderConverge(t *testing.T) {
	// The truth at the provider: paid, then failed, then paid. The events
	// about the first two arrive after the third.
	r := newPayRig(t)
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_1", Status: SubActive, Plan: plans.Pro, Quantity: 1, MonthlyCents: 22900})
	r.event("invoice.paid") // the newest news first
	r.want("after the newest event", plans.StatusActive, true)
	r.event("invoice.payment_failed") // old news, late
	r.event("customer.subscription.created")
	r.want("after the late events", plans.StatusActive, true)
	if r.acct().GraceEndsAt.Valid {
		t.Error("a late payment_failed event started a grace on a paid account")
	}

	// And the other way round: "created" (incomplete) arriving after the
	// payment does not undo it, and a late "deleted" for a subscription that
	// has since been replaced does not freeze the account.
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_2", Status: SubActive, Plan: plans.Pro, Quantity: 1})
	r.event("customer.subscription.deleted")
	r.want("a late deleted event", plans.StatusActive, true)
}

func TestEventForAnUnknownCustomerIsRecordedAndChangesNothing(t *testing.T) {
	r := newPayRig(t)
	before := r.acct().GetAccountBillingRow
	out, err := r.rec.Event(context.Background(), Event{ID: "evt_test_stranger", Type: "invoice.paid", CustomerRef: "cus_test_NOBODY"})
	if err != nil || !out.Unknown || out.Changed {
		t.Fatalf("unknown customer: %+v %v", out, err)
	}
	if r.fake.Calls() != 0 || r.acct().GetAccountBillingRow != before {
		t.Error("an event for an unknown customer did something")
	}
	last := r.st.events[len(r.st.events)-1]
	if last.AccountID != nil || last.ProviderEventID.String != "evt_test_stranger" || last.Kind != "invoice.paid" {
		t.Errorf("recorded as %+v", last)
	}
	// Sent again: a duplicate, still nothing.
	if out, err := r.rec.Event(context.Background(), Event{ID: "evt_test_stranger", Type: "invoice.paid", CustomerRef: "cus_test_NOBODY"}); err != nil || !out.Duplicate {
		t.Errorf("again: %+v %v", out, err)
	}
	// The account id an event carries decides nothing. It cannot point an
	// event at an account that has another customer...
	r.fake.Set("cus_test_ATTACKER", &Subscription{Ref: "sub_test_x", Status: SubActive, Plan: plans.Premium, Quantity: 50})
	out, err = r.rec.Event(context.Background(), Event{ID: "evt_test_wrong", Type: "invoice.paid", CustomerRef: "cus_test_ATTACKER", AccountID: 1})
	if err != nil || !out.Unknown || r.st.status(1) != plans.StatusUnpaid {
		t.Errorf("an event naming account 1 with another customer: %+v %v, status %s", out, err, r.st.status(1))
	}
	// ...and it cannot give a customer to an account that has none. (This
	// test used to expect exactly that: the account was "found by" the id in
	// the event and took the event's customer, which let anyone who could put
	// an account id on a purchase from the same Stripe account capture it.)
	r.acct().StripeCustomerID = pgtype.Text{}
	before = r.acct().GetAccountBillingRow
	r.fake.Set("cus_test_late", &Subscription{Ref: "sub_test_l", Status: SubActive, Plan: plans.Pro, Quantity: 1})
	calls := r.fake.Calls()
	for i, kind := range []string{"checkout.session.completed", "customer.subscription.created", "invoice.paid"} {
		out, err = r.rec.Event(context.Background(), Event{ID: fmt.Sprintf("evt_test_adopt_%d", i), Type: kind, CustomerRef: "cus_test_late", AccountID: 1})
		if err != nil || !out.Unknown || out.Changed || out.AccountID != 0 {
			t.Errorf("%s naming an account with no customer: %+v %v", kind, out, err)
		}
		if last := r.st.events[len(r.st.events)-1]; last.AccountID != nil {
			t.Errorf("%s was recorded against account %d", kind, *last.AccountID)
		}
	}
	if r.acct().GetAccountBillingRow != before || r.fake.Calls() != calls {
		t.Errorf("an event bound a customer or moved the account: %+v", r.acct().GetAccountBillingRow)
	}
	// No event id: not an event.
	if _, err := r.rec.Event(context.Background(), Event{Type: "invoice.paid", CustomerRef: r.cus}); !errors.Is(err, ErrBadEvent) {
		t.Errorf("no id: %v", err)
	}
}

func TestEventThatCannotBeAppliedIsNotRecorded(t *testing.T) {
	r := newPayRig(t)
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_1", Status: SubActive, Plan: plans.Pro, Quantity: 1})
	ev := Event{ID: "evt_test_retry", Type: "invoice.paid", CustomerRef: r.cus}

	// The provider cannot be asked: an error, nothing written, so it is sent
	// again and works then.
	r.fake.Err = errors.New("stripe: HTTP 503")
	if _, err := r.rec.Event(context.Background(), ev); err == nil {
		t.Fatal("no error with the provider down")
	}
	if len(r.st.events) != 0 || r.st.status(1) != plans.StatusUnpaid {
		t.Fatalf("something was written: %d events, status %s", len(r.st.events), r.st.status(1))
	}
	r.fake.Err = nil
	// The database fails on the write: the same.
	r.st.failTx = errors.New("connection lost")
	if _, err := r.rec.Event(context.Background(), ev); err == nil {
		t.Fatal("no error with the write failing")
	}
	r.st.failTx = nil
	if out, err := r.rec.Event(context.Background(), ev); err != nil || !out.Changed || r.st.status(1) != plans.StatusActive {
		t.Errorf("the retry: %+v %v", out, err)
	}
}

func TestSubscriptionOnAPriceNotInTheMapIsFlagged(t *testing.T) {
	r := newPayRig(t)
	// Something else sold on the same Stripe account, bought by this
	// customer: it is recorded and flagged and the account stays as it was.
	// (This test used to expect the account to become active with no plan.)
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_1", Status: SubActive, PriceRef: "price_test_UNKNOWN", Quantity: 3, MonthlyCents: 5000})
	out := r.event("checkout.session.completed")
	if out.Changed || out.To != plans.StatusUnpaid || !slices.Contains(out.Flags, FlagPriceNotInMap) {
		t.Fatalf("outcome: %+v", out)
	}
	if a := r.acct(); a.Plan.Valid || a.CameraSeats != nil || a.BillingSource.Valid || a.StripeSubscriptionID.Valid {
		t.Errorf("account: %+v", a.GetAccountBillingRow)
	}
	r.want("a price that is no plan's", plans.StatusUnpaid, false)
	detail := string(r.st.events[len(r.st.events)-1].Detail)
	if !strings.Contains(detail, FlagPriceNotInMap) || !strings.Contains(detail, "price_test_UNKNOWN") {
		t.Errorf("the ledger row does not flag it: %s", detail)
	}

	// An account that is paid up, whose subscription is moved to such a
	// price: it has no live subscription any more.
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_2", Status: SubActive, Plan: plans.Pro, PriceRef: "price_test_pro", Quantity: 1})
	r.event("invoice.paid")
	r.want("paid", plans.StatusActive, true)
	r.fake.Subs[r.cus][0].Plan, r.fake.Subs[r.cus][0].PriceRef = "", "price_test_UNKNOWN"
	out = r.event("customer.subscription.updated")
	if out.To != plans.StatusFrozen || !slices.Contains(out.Flags, FlagPriceNotInMap) || r.acct().Plan.String != plans.Pro {
		t.Errorf("moved to an unknown price: %+v, plan %v", out, r.acct().Plan)
	}
	// Back on a plan's price: in service again.
	r.fake.Subs[r.cus][0].Plan, r.fake.Subs[r.cus][0].PriceRef = plans.Pro, "price_test_pro"
	r.event("customer.subscription.updated")
	r.want("back on a plan", plans.StatusActive, true)
}

// The review's sequence, through the Reconciler: two payments started, one
// paid (A), the other failed and expired (B, the newer), then A is cancelled.
// The newer, failed subscription must not hide that the account's own one
// ended.
func TestCancelledSubscriptionBehindANewerFailedOneFreezes(t *testing.T) {
	r := newPayRig(t)
	a := &Subscription{Ref: "sub_test_A", Status: SubActive, Plan: plans.Pro, PriceRef: "price_test_pro", Quantity: 2, PeriodEnd: t0.Add(30 * day)}
	b := &Subscription{Ref: "sub_test_B", Status: SubIncomplete, Plan: plans.Essential, PriceRef: "price_test_essential", Quantity: 1}
	r.fake.Add(r.cus, a)
	r.fake.Add(r.cus, b) // newer
	r.event("checkout.session.completed")
	r.want("A paid, B incomplete", plans.StatusActive, true)
	if got := r.acct(); got.StripeSubscriptionID.String != "sub_test_A" || got.Plan.String != plans.Pro || *got.CameraSeats != 2 {
		t.Fatalf("the account does not follow A: %+v", got.GetAccountBillingRow)
	}
	// B gives up. Nothing about the account changes, and A is still the one.
	b.Status = SubIncompleteExpired
	if out := r.event("customer.subscription.updated"); out.Changed {
		t.Errorf("B expiring changed the account: %+v", out)
	}
	r.want("B expired", plans.StatusActive, true)
	if r.acct().StripeSubscriptionID.String != "sub_test_A" {
		t.Fatalf("B expiring took A's id: %v", r.acct().StripeSubscriptionID)
	}
	// While A runs it is read by its id and nothing else is listed.
	reads := len(r.fake.Reads)
	r.event("invoice.paid")
	if len(r.fake.Reads) != reads || r.fake.ByRef[len(r.fake.ByRef)-1] != "sub_test_A" {
		t.Errorf("a running subscription was not read by its id alone: lists %d->%d, by id %v", reads, len(r.fake.Reads), r.fake.ByRef)
	}
	// A is cancelled: frozen, with the hold, its private stream stopped.
	r.fs.take()
	cancelledAt := r.c.t
	a.Status = SubCanceled
	out := r.event("customer.subscription.deleted")
	if out.From != plans.StatusActive || out.To != plans.StatusFrozen {
		t.Fatalf("A cancelled: %+v", out)
	}
	r.want("A cancelled", plans.StatusFrozen, false)
	if got := r.acct(); !got.HoldEndsAt.Time.Equal(plans.HoldEnd(cancelledAt)) || got.StripeSubscriptionID.Valid {
		t.Errorf("after A was cancelled: %+v", got.GetAccountBillingRow)
	}
	if got := r.fs.take(); !slices.Equal(got, []string{"stop s10"}) {
		t.Errorf("stream commands = %v", got)
	}
	// And every later read says the same, whatever order the two are in.
	for i := 0; i < 3; i++ {
		if out, err := r.rec.Account(context.Background(), 1, "alice"); err != nil || out.Changed || r.st.status(1) != plans.StatusFrozen {
			t.Errorf("re-read %d: %+v %v", i, out, err)
		}
	}

	// The same with no event at all for A's end (the sync and the boot pass):
	// a card account with nothing live is frozen whatever is newest.
	r2 := newPayRig(t)
	r2.fake.Add(r2.cus, &Subscription{Ref: "sub_test_A", Status: SubActive, Plan: plans.Pro, Quantity: 1})
	r2.event("invoice.paid")
	r2.fake.Add(r2.cus, &Subscription{Ref: "sub_test_A", Status: SubCanceled, Plan: plans.Pro, Quantity: 1})
	r2.fake.Add(r2.cus, &Subscription{Ref: "sub_test_B", Status: SubIncompleteExpired, Plan: plans.Pro, Quantity: 1})
	if changed, failed := r2.rec.All(context.Background()); changed != 1 || failed != 0 {
		t.Errorf("boot pass: changed %d failed %d", changed, failed)
	}
	r2.want("boot pass", plans.StatusFrozen, false)
	// A subscription gone from the provider altogether: the same.
	r3 := newPayRig(t)
	r3.fake.Add(r3.cus, &Subscription{Ref: "sub_test_A", Status: SubActive, Plan: plans.Pro, Quantity: 1})
	r3.event("invoice.paid")
	r3.fake.Set(r3.cus, nil)
	r3.event("customer.subscription.deleted")
	r3.want("nothing at the provider", plans.StatusFrozen, false)
}

// A checkout event that names another account than its customer's is not one
// we started: recorded against the customer's account, flagged, and nothing
// is read or changed on either.
func TestCheckoutEventNamingAnotherAccountChangesNothing(t *testing.T) {
	r := newPayRig(t)
	victim := &memAccount{}
	victim.AccountID, victim.BillingStatus = 2, plans.StatusUnpaid
	r.st.accounts[2] = victim
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_1", Status: SubActive, Plan: plans.Premium, Quantity: 50})
	before1, before2 := r.acct().GetAccountBillingRow, victim.GetAccountBillingRow
	out, err := r.rec.Event(context.Background(), Event{ID: "evt_test_cross", Type: EventCheckoutCompleted, CustomerRef: r.cus, AccountID: 2})
	if err != nil || out.Changed || out.AccountID != 1 || !slices.Contains(out.Flags, FlagAccountMismatch) {
		t.Fatalf("outcome: %+v %v", out, err)
	}
	if r.acct().GetAccountBillingRow != before1 || victim.GetAccountBillingRow != before2 || r.fake.Calls() != 0 {
		t.Error("a checkout naming another account moved something or asked the provider")
	}
	last := r.st.events[len(r.st.events)-1]
	if last.AccountID == nil || *last.AccountID != 1 || last.ProviderEventID.String != "evt_test_cross" ||
		!strings.Contains(string(last.Detail), FlagAccountMismatch) || !strings.Contains(string(last.Detail), `"referenced_account":2`) {
		t.Errorf("ledger row: %+v %s", last, last.Detail)
	}
	// Sent again: a duplicate.
	if out, err := r.rec.Event(context.Background(), Event{ID: "evt_test_cross", Type: EventCheckoutCompleted, CustomerRef: r.cus, AccountID: 2}); err != nil || !out.Duplicate {
		t.Errorf("again: %+v %v", out, err)
	}
	// One that agrees is applied as ever.
	if out := r.event(EventCheckoutCompleted); !out.Changed || out.To != plans.StatusActive {
		t.Errorf("a checkout for its own account: %+v", out)
	}
}

// An account NationCam arranged cannot be captured by anything the payment
// provider sends, even with a customer recorded on it: exempt (with a plan or
// without) and billed by invoice.
func TestEventsNeverMoveAStaffArrangedAccount(t *testing.T) {
	for name, set := range map[string]func(a *memAccount){
		"exempt": func(a *memAccount) { a.BillingStatus = plans.StatusExempt },
		"exempt on a plan": func(a *memAccount) {
			a.BillingStatus, a.Plan = plans.StatusExempt, text(plans.Premium)
		},
		"invoice": func(a *memAccount) {
			a.BillingStatus, a.BillingSource, a.Plan = plans.StatusActive, text("invoice"), text(plans.Essential)
		},
	} {
		for _, sub := range []string{SubActive, SubPastDue, SubCanceled} {
			r := newPayRig(t)
			set(r.acct())
			before := r.acct().GetAccountBillingRow
			r.fake.Set(r.cus, &Subscription{Ref: "sub_test_1", Status: sub, Plan: plans.Pro, Quantity: 40, PeriodEnd: t0.Add(30 * day)})
			for _, kind := range []string{EventCheckoutCompleted, "customer.subscription.updated", "invoice.paid", "customer.subscription.deleted"} {
				if out := r.event(kind); out.Changed || !slices.Contains(out.Flags, FlagNotByCard) {
					t.Errorf("%s, %s, %s: %+v", name, sub, kind, out)
				}
			}
			if out, err := r.rec.Account(context.Background(), 1, "alice"); err != nil || out.Changed {
				t.Errorf("%s, %s, sync: %+v %v", name, sub, out, err)
			}
			if r.acct().GetAccountBillingRow != before {
				t.Errorf("%s, %s: the account was moved: %+v", name, sub, r.acct().GetAccountBillingRow)
			}
			if got := r.fs.take(); len(got) != 0 {
				t.Errorf("%s, %s: streams were touched: %v", name, sub, got)
			}
		}
	}
}

func TestSyncAndTheBootPass(t *testing.T) {
	r := newPayRig(t)
	ctx := context.Background()
	// An event was missed while the server was down.
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_1", Status: SubActive, Plan: plans.Pro, Quantity: 2, MonthlyCents: 22900})
	// A second account with no customer at the provider: never asked about.
	other := invoice(2, plans.StatusActive)
	r.st.accounts[2] = other

	changed, failed := r.rec.All(ctx)
	if changed != 1 || failed != 0 || r.st.status(1) != plans.StatusActive {
		t.Fatalf("boot pass: changed %d failed %d status %s", changed, failed, r.st.status(1))
	}
	if !slices.Equal(r.fake.Reads, []string{r.cus}) {
		t.Errorf("customers read = %v", r.fake.Reads)
	}
	last := r.st.events[len(r.st.events)-1]
	if last.Kind != KindSubscriptionSynced || last.ProviderEventID.Valid || last.Actor != "boot" {
		t.Errorf("ledger row of the boot pass: %+v", last)
	}
	// Again: nothing changed, nothing written.
	n := len(r.st.events)
	if changed, _ := r.rec.All(ctx); changed != 0 || len(r.st.events) != n {
		t.Errorf("a second pass wrote something: changed %d, events %d->%d", changed, n, len(r.st.events))
	}
	// An account billed by invoice is never moved by a re-read, even with a
	// customer on it.
	other.StripeCustomerID = text("cus_test_2")
	r.fake.Set("cus_test_2", &Subscription{Ref: "sub_test_9", Status: SubCanceled})
	if out, err := r.rec.Account(ctx, 2, "alice"); err != nil || out.Changed || r.st.status(2) != plans.StatusActive {
		t.Errorf("invoice account: %+v %v", out, err)
	}
	// One account failing does not stop the pass.
	r.fake.Err = errors.New("stripe: HTTP 500")
	if _, failed := r.rec.All(ctx); failed != 2 {
		t.Errorf("failed = %d, want 2", failed)
	}
}

// An account staff are holding active is recorded as the provider has it and
// served in full until the override ends; then its clock starts in full.
func TestEventUnderAStaffActiveOverride(t *testing.T) {
	r := newPayRig(t)
	ctx := context.Background()
	r.fake.Set(r.cus, &Subscription{Ref: "sub_test_1", Status: SubActive, Plan: plans.Pro, Quantity: 1})
	r.event("invoice.paid")
	r.fs.take()
	until := r.c.t.Add(20 * day)
	r.acct().ServiceOverride, r.acct().ServiceOverrideUntil = text(plans.OverrideActive), ts(until)

	r.fake.Subs[r.cus][0].Status = SubCanceled
	r.event("customer.subscription.deleted")
	if r.st.status(1) != plans.StatusFrozen {
		t.Fatalf("status = %s", r.st.status(1))
	}
	if !r.service().PrivateOn {
		t.Fatal("an account staff hold active lost its service to a webhook")
	}
	if got := r.fs.take(); len(got) != 0 {
		t.Errorf("its streams were touched: %v", got)
	}
	// The job leaves it alone while the override is on the row, and when the
	// override runs out restarts the hold in full from then.
	r.c.t = until.Add(-time.Hour)
	r.job.RunOnce(ctx)
	if !r.service().PrivateOn {
		t.Fatal("service stopped before the override ended")
	}
	r.c.t = until
	r.job.RunOnce(ctx)
	if a := r.acct(); a.ServiceOverride.Valid || !a.HoldEndsAt.Time.Equal(plans.HoldEnd(until)) || r.st.status(1) != plans.StatusFrozen {
		t.Errorf("after the override: override %v hold %v status %s", a.ServiceOverride, a.HoldEndsAt.Time, r.st.status(1))
	}
	if got := r.fs.take(); !slices.Equal(got, []string{"stop s10"}) {
		t.Errorf("streams after the override ended = %v", got)
	}
}
