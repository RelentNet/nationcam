package sql

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// TestCardPaymentQueries checks the queries the payment step added (DAN-627)
// against a real Postgres: the customer link, the write a subscription makes
// with its own guards (never 'ended', a running grace or hold never earlier),
// and the two ledger lookups.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestCardPaymentQueries(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, Schema); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	q := db.New(tx)
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	ts := func(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)

	a, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: "Card Customer", CreatedBy: "u1"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := q.CreateAccount(ctx, db.CreateAccountParams{Name: "Other", CreatedBy: "u2"})
	exec(t, ctx, tx, `UPDATE accounts SET billing_status = 'unpaid' WHERE account_id = $1`, a)

	// The customer link: set once, never replaced, found by it.
	if _, err := q.GetAccountByStripeCustomer(ctx, "cus_test_a"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("unknown customer: %v", err)
	}
	if n, err := q.SetAccountStripeCustomer(ctx, db.SetAccountStripeCustomerParams{AccountID: a, Customer: "cus_test_a"}); err != nil || n != 1 {
		t.Fatalf("set customer: %d %v", n, err)
	}
	if n, _ := q.SetAccountStripeCustomer(ctx, db.SetAccountStripeCustomerParams{AccountID: a, Customer: "cus_test_OTHER"}); n != 0 {
		t.Error("an account's customer was replaced")
	}
	if id, err := q.GetAccountByStripeCustomer(ctx, "cus_test_a"); err != nil || id != a {
		t.Errorf("by customer: %d %v", id, err)
	}
	if ids, _ := q.ListStripeAccounts(ctx); !slices.Equal(ids, []int32{a}) {
		t.Errorf("stripe accounts = %v, want [%d] (not %d)", ids, a, b)
	}

	// Paid: everything a subscription says is written.
	seats := int32(3)
	paid := db.ApplyAccountSubscriptionParams{AccountID: a, BillingStatus: "active", BillingSource: text("stripe"), CameraSeats: &seats,
		PaidThrough: ts(now.AddDate(0, 1, 0)), StripeSubscriptionID: text("sub_test_1"), Plan: text("pro")}
	if n, err := q.ApplyAccountSubscription(ctx, paid); err != nil || n != 1 {
		t.Fatalf("apply paid: %d %v", n, err)
	}
	row, err := q.GetAccountBilling(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if row.BillingStatus != "active" || row.BillingSource.String != "stripe" || *row.CameraSeats != 3 || row.Plan.String != "pro" ||
		row.StripeSubscriptionID.String != "sub_test_1" || row.StripeCustomerID.String != "cus_test_a" || !row.PaidThrough.Time.Equal(now.AddDate(0, 1, 0)) {
		t.Errorf("after paying: %+v", row)
	}

	// Past due, then the same again with an earlier grace and a later one:
	// a running grace only ever moves later.
	grace := now.AddDate(0, 0, 14)
	due := paid
	due.BillingStatus, due.GraceEndsAt = "past_due", ts(grace)
	if n, _ := q.ApplyAccountSubscription(ctx, due); n != 1 {
		t.Fatal("apply past_due matched nothing")
	}
	due.GraceEndsAt = ts(grace.AddDate(0, 0, -10))
	q.ApplyAccountSubscription(ctx, due) //nolint:errcheck
	if row, _ = q.GetAccountBilling(ctx, a); !row.GraceEndsAt.Time.Equal(grace) {
		t.Errorf("a running grace was shortened to %v", row.GraceEndsAt.Time)
	}
	due.GraceEndsAt = pgtype.Timestamptz{}
	if _, err := q.ApplyAccountSubscription(ctx, due); err != nil {
		t.Errorf("past_due with no new grace: %v", err)
	}
	if row, _ = q.GetAccountBilling(ctx, a); !row.GraceEndsAt.Time.Equal(grace) {
		t.Errorf("a running grace was cleared: %v", row.GraceEndsAt)
	}

	// Frozen: the same for the hold.
	hold := now.AddDate(0, 0, 90)
	frozen := paid
	frozen.BillingStatus, frozen.FrozenAt, frozen.HoldEndsAt = "frozen", ts(now), ts(hold)
	if n, _ := q.ApplyAccountSubscription(ctx, frozen); n != 1 {
		t.Fatal("apply frozen matched nothing")
	}
	frozen.HoldEndsAt = ts(hold.AddDate(0, 0, -30))
	q.ApplyAccountSubscription(ctx, frozen) //nolint:errcheck
	if row, _ = q.GetAccountBilling(ctx, a); !row.HoldEndsAt.Time.Equal(hold) || row.GraceEndsAt.Valid {
		t.Errorf("after freezing twice: hold %v grace %v", row.HoldEndsAt.Time, row.GraceEndsAt)
	}

	// Never 'ended': the write matches nothing and the row is as it was.
	ended := frozen
	ended.BillingStatus = "ended"
	if n, err := q.ApplyAccountSubscription(ctx, ended); err != nil || n != 0 {
		t.Errorf("a subscription ended an account: %d %v", n, err)
	}
	if row, _ = q.GetAccountBilling(ctx, a); row.BillingStatus != "frozen" {
		t.Errorf("status = %s", row.BillingStatus)
	}
	// An account the job ended can be written as ended (unchanged) and can
	// be brought back.
	exec(t, ctx, tx, `UPDATE accounts SET billing_status = 'ended' WHERE account_id = $1`, a)
	if n, _ := q.ApplyAccountSubscription(ctx, ended); n != 1 {
		t.Error("an ended account could not be left ended")
	}
	if n, _ := q.ApplyAccountSubscription(ctx, paid); n != 1 {
		t.Error("an ended account could not be reactivated")
	}
	if row, _ = q.GetAccountBilling(ctx, a); row.BillingStatus != "active" || row.HoldEndsAt.Valid || row.FrozenAt.Valid {
		t.Errorf("after paying again: %+v", row)
	}
	// The table's CHECKs still hold for this write: past_due needs a grace.
	sp, _ := tx.Begin(ctx)
	bad := paid
	bad.BillingStatus = "past_due"
	if _, err := db.New(sp).ApplyAccountSubscription(ctx, bad); err == nil {
		t.Error("past_due with no grace was accepted")
	}
	sp.Rollback(ctx) //nolint:errcheck

	// The ledger lookups.
	seen := func(id string) bool {
		t.Helper()
		ok, err := q.BillingEventSeen(ctx, db.BillingEventSeenParams{Provider: "stripe", ProviderEventID: id})
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if seen("evt_test_1") {
		t.Error("an event nobody recorded is seen")
	}
	ins := db.InsertBillingEventParams{AccountID: &a, Provider: "stripe", ProviderEventID: text("evt_test_1"), Kind: "invoice.paid", Detail: []byte(`{}`), Actor: "stripe"}
	if _, err := q.InsertBillingEvent(ctx, ins); err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertBillingEvent(ctx, ins); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("the same event twice: %v", err)
	}
	if !seen("evt_test_1") || seen("evt_test_2") {
		t.Error("BillingEventSeen is wrong")
	}
	// An event for no account is recorded too (an unknown customer).
	ins.AccountID, ins.ProviderEventID = nil, text("evt_test_nobody")
	if _, err := q.InsertBillingEvent(ctx, ins); err != nil || !seen("evt_test_nobody") {
		t.Errorf("an event with no account: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := q.InsertBillingEvent(ctx, db.InsertBillingEventParams{AccountID: &a, Provider: "stripe", Kind: "checkout.started", Detail: []byte(`{}`), Actor: "u1"}); err != nil {
			t.Fatal(err)
		}
	}
	count := func(id int32, kind string, since time.Time) int32 {
		n, err := q.CountBillingEventsSince(ctx, db.CountBillingEventsSinceParams{AccountID: id, Kind: kind, Since: since})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(a, "checkout.started", time.Now().Add(-time.Hour)); n != 3 {
		t.Errorf("checkouts in the last hour = %d", n)
	}
	if count(a, "checkout.started", time.Now().Add(time.Hour)) != 0 || count(b, "checkout.started", time.Now().Add(-time.Hour)) != 0 || count(a, "invoice.paid", time.Now().Add(-time.Hour)) != 1 {
		t.Error("CountBillingEventsSince counts the wrong rows")
	}
}
