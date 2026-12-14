package sql

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// TestBillingState applies the schema (twice) to a scratch database and
// checks DAN-627 at the SQL level: every existing account is exempt, the
// CHECKs, the ledger's once-only index, the three conditional moves of the
// hourly job (and that each matches nothing once the account has changed),
// and that every reader's query carries the billing columns without changing
// which rows it returns.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestBillingState(t *testing.T) {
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

	account := func(name string) int32 {
		t.Helper()
		id, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: name, CreatedBy: "staff"})
		if err != nil {
			t.Fatalf("create account %s: %v", name, err)
		}
		return id
	}
	// An account made before billing existed, with a plan and a staff freeze
	// set by hand afterwards: applying the schema again must leave it alone.
	old := account("Old Customer")
	exec(t, ctx, tx, `UPDATE accounts SET plan = 'pro' WHERE account_id = $1`, old)
	if _, err := tx.Exec(ctx, Schema); err != nil {
		t.Fatalf("re-apply schema: %v", err)
	}
	b, err := q.GetAccountBilling(ctx, old)
	if err != nil {
		t.Fatalf("GetAccountBilling: %v", err)
	}
	if b.BillingStatus != "exempt" || b.BillingSource.Valid || b.CameraSeats != nil || b.PaidThrough.Valid || b.GraceEndsAt.Valid ||
		b.FrozenAt.Valid || b.HoldEndsAt.Valid || b.CancelAtPeriodEnd || b.ServiceOverride.Valid || b.ServiceOverrideNote != "" ||
		b.StripeCustomerID.Valid || b.StripeSubscriptionID.Valid || b.StreamsStoppedAt.Valid || b.Plan.String != "pro" || b.Personal || b.Name != "Old Customer" {
		t.Fatalf("an existing account's billing = %+v", b)
	}
	if _, err := q.GetAccountBilling(ctx, 1<<30); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("unknown account: %v", err)
	}

	// ── The CHECKs ──────────────────────────────────────────────
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	ts := func(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }
	set := func(arg db.SetAccountBillingParams) error {
		sp, err := tx.Begin(ctx) // a savepoint: a refused row must not end the test's transaction
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.New(sp).SetAccountBilling(ctx, arg); err != nil {
			_ = sp.Rollback(ctx)
			return err
		}
		return sp.Commit(ctx)
	}
	refused := func(name, constraint string, arg db.SetAccountBillingParams) {
		t.Helper()
		arg.AccountID = old
		var pg *pgconn.PgError
		if err := set(arg); !errors.As(err, &pg) || pg.Code != "23514" || pg.ConstraintName != constraint {
			t.Errorf("%s: err = %v, want a violation of %s", name, err, constraint)
		}
	}
	seats := func(n int32) *int32 { return &n }
	inv := text("invoice")
	refused("unknown status", "accounts_billing_status_check", db.SetAccountBillingParams{BillingStatus: "suspended", BillingSource: inv})
	refused("unknown source", "accounts_billing_source_check", db.SetAccountBillingParams{BillingStatus: "exempt", BillingSource: text("paypal")})
	for _, status := range []string{"active", "past_due", "frozen", "ended"} {
		refused(status+" with no source", "accounts_billing_managed_check",
			db.SetAccountBillingParams{BillingStatus: status, GraceEndsAt: ts(now), HoldEndsAt: ts(now)})
	}
	refused("past_due with no grace", "accounts_billing_grace_check", db.SetAccountBillingParams{BillingStatus: "past_due", BillingSource: inv})
	refused("frozen with no hold", "accounts_billing_hold_check", db.SetAccountBillingParams{BillingStatus: "frozen", BillingSource: inv})
	refused("unknown override", "accounts_service_override_check", db.SetAccountBillingParams{BillingStatus: "exempt", ServiceOverride: text("paused")})
	refused("no seats", "accounts_camera_seats_check", db.SetAccountBillingParams{BillingStatus: "exempt", CameraSeats: seats(0)})
	refused("too many seats", "accounts_camera_seats_check", db.SetAccountBillingParams{BillingStatus: "exempt", CameraSeats: seats(501)})
	if b, _ := q.GetAccountBilling(ctx, old); b.BillingStatus != "exempt" {
		t.Fatalf("a refused write changed the row: %+v", b)
	}
	// What is allowed.
	for name, arg := range map[string]db.SetAccountBillingParams{
		"exempt, nothing else": {BillingStatus: "exempt"},
		"unpaid, no source":    {BillingStatus: "unpaid"},
		"exempt with a source": {BillingStatus: "exempt", BillingSource: inv},
		"active by invoice":    {BillingStatus: "active", BillingSource: inv, CameraSeats: seats(500), PaidThrough: ts(now)},
		"active by card":       {BillingStatus: "active", BillingSource: text("stripe"), CameraSeats: seats(1)},
		"past_due":             {BillingStatus: "past_due", BillingSource: inv, GraceEndsAt: ts(now)},
		"frozen":               {BillingStatus: "frozen", BillingSource: inv, FrozenAt: ts(now), HoldEndsAt: ts(now)},
		"ended":                {BillingStatus: "ended", BillingSource: inv},
		"held active":          {BillingStatus: "frozen", BillingSource: inv, HoldEndsAt: ts(now), ServiceOverride: text("active"), ServiceOverrideUntil: ts(now), ServiceOverrideNote: "n"},
		"held frozen":          {BillingStatus: "exempt", ServiceOverride: text("frozen")},
	} {
		arg.AccountID = old
		if err := set(arg); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n, err := q.SetAccountBilling(ctx, db.SetAccountBillingParams{AccountID: 1 << 30, BillingStatus: "exempt"}); err != nil || n != 0 {
		t.Errorf("unknown account: %d, %v", n, err)
	}
	// One customer id, one account.
	other := account("Other")
	exec(t, ctx, tx, `UPDATE accounts SET stripe_customer_id = 'cus_1' WHERE account_id = $1`, old)
	sp, _ := tx.Begin(ctx)
	if _, err := sp.Exec(ctx, `UPDATE accounts SET stripe_customer_id = 'cus_1' WHERE account_id = $1`, other); err == nil {
		t.Error("two accounts share a stripe customer id")
	}
	_ = sp.Rollback(ctx)

	// ── The ledger ──────────────────────────────────────────────
	event := func(arg db.InsertBillingEventParams) (int64, error) {
		if arg.Detail == nil {
			arg.Detail = json.RawMessage(`{}`)
		}
		return q.InsertBillingEvent(ctx, arg)
	}
	e1, err := event(db.InsertBillingEventParams{AccountID: &old, Provider: "job", Kind: "state.changed",
		FromStatus: text("active"), ToStatus: text("past_due"), Detail: json.RawMessage(`{"grace_ends_at":"x"}`), Actor: "billing-job"})
	if err != nil || e1 == 0 {
		t.Fatalf("insert event: %d, %v", e1, err)
	}
	// Rows with no provider id never collide.
	e2, err := event(db.InsertBillingEventParams{AccountID: &old, Provider: "job", Kind: "state.changed"})
	if err != nil || e2 <= e1 {
		t.Fatalf("second event: %d, %v", e2, err)
	}
	// A provider id is recorded once per provider.
	once := db.InsertBillingEventParams{AccountID: &old, Provider: "job", ProviderEventID: text("notice:grace_ending:1:2027"), Kind: "notice.grace_ending"}
	e3, err := event(once)
	if err != nil {
		t.Fatalf("once-only event: %v", err)
	}
	if _, err := event(once); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("the same provider event twice: %v, want no row", err)
	}
	once.Provider = "stripe"
	e4, err := event(once)
	if err != nil {
		t.Errorf("the same id from another provider: %v", err)
	}
	sp, _ = tx.Begin(ctx)
	if _, err := db.New(sp).InsertBillingEvent(ctx, db.InsertBillingEventParams{AccountID: &old, Provider: "someone", Kind: "x", Detail: json.RawMessage(`{}`)}); err == nil {
		t.Error("an unknown provider was recorded")
	}
	_ = sp.Rollback(ctx)

	// Newest first, a page at a time, one account's only.
	if _, err := event(db.InsertBillingEventParams{AccountID: &other, Provider: "staff", Kind: "override.set", Actor: "sam"}); err != nil {
		t.Fatal(err)
	}
	page, err := q.ListBillingEvents(ctx, db.ListBillingEventsParams{AccountID: old, RowLimit: 3})
	if err != nil || len(page) != 3 || page[0].EventID != e4 || page[1].EventID != e3 || page[2].EventID != e2 {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	page, err = q.ListBillingEvents(ctx, db.ListBillingEventsParams{AccountID: old, BeforeID: page[2].EventID, RowLimit: 3})
	if err != nil || len(page) != 1 || page[0].EventID != e1 || page[0].FromStatus.String != "active" || page[0].ToStatus.String != "past_due" ||
		page[0].Actor != "billing-job" || string(page[0].Detail) != `{"grace_ends_at": "x"}` || page[0].CreatedAt.IsZero() {
		t.Fatalf("second page = %+v, %v", page, err)
	}

	// ── The hourly job's queries ────────────────────────────────
	day := 24 * time.Hour
	billed := func(name string, arg db.SetAccountBillingParams) int32 {
		t.Helper()
		arg.AccountID = account(name)
		if arg.BillingSource.String == "" && arg.BillingStatus != "exempt" && arg.BillingStatus != "unpaid" {
			arg.BillingSource = inv
		}
		if err := set(arg); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return arg.AccountID
	}
	if err := set(db.SetAccountBillingParams{AccountID: old, BillingStatus: "exempt"}); err != nil {
		t.Fatal(err)
	}
	lapsed := billed("lapsed", db.SetAccountBillingParams{BillingStatus: "active", PaidThrough: ts(now)})
	notYet := billed("not yet", db.SetAccountBillingParams{BillingStatus: "active", PaidThrough: ts(now.Add(time.Second))})
	openEnded := billed("open ended", db.SetAccountBillingParams{BillingStatus: "active"})
	card := billed("card", db.SetAccountBillingParams{BillingStatus: "active", BillingSource: text("stripe"), PaidThrough: ts(now.Add(-day))})
	graceOver := billed("grace over", db.SetAccountBillingParams{BillingStatus: "past_due", GraceEndsAt: ts(now)})
	inGrace := billed("in grace", db.SetAccountBillingParams{BillingStatus: "past_due", GraceEndsAt: ts(now.Add(time.Second))})
	holdOver := billed("hold over", db.SetAccountBillingParams{BillingStatus: "frozen", FrozenAt: ts(now.Add(-90 * day)), HoldEndsAt: ts(now)})
	held := billed("held", db.SetAccountBillingParams{BillingStatus: "frozen", HoldEndsAt: ts(now.Add(time.Second))})
	heldActive := billed("staff hold", db.SetAccountBillingParams{BillingStatus: "frozen", HoldEndsAt: ts(now.Add(-day)), ServiceOverride: text("active")})
	holdExpired := billed("staff hold over", db.SetAccountBillingParams{BillingStatus: "past_due", GraceEndsAt: ts(now.Add(-day)),
		ServiceOverride: text("active"), ServiceOverrideUntil: ts(now)})
	// Frozen with its hold long over, held active until a day ago: the hold
	// restarts from the end of the override, it is not ended.
	holdHeld := billed("staff hold over, frozen", db.SetAccountBillingParams{BillingStatus: "frozen", FrozenAt: ts(now.Add(-120 * day)), HoldEndsAt: ts(now.Add(-30 * day)),
		ServiceOverride: text("active"), ServiceOverrideUntil: ts(now.Add(-day)), ServiceOverrideNote: "cheque"})
	staffFrozen := billed("staff freeze", db.SetAccountBillingParams{BillingStatus: "past_due", GraceEndsAt: ts(now.Add(-day)), ServiceOverride: text("frozen")})
	ended := billed("ended", db.SetAccountBillingParams{BillingStatus: "ended", HoldEndsAt: ts(now.Add(-day))})
	unpaid := billed("unpaid", db.SetAccountBillingParams{BillingStatus: "unpaid"})

	due, err := q.ListBillingDue(ctx, now)
	if err != nil {
		t.Fatalf("ListBillingDue: %v", err)
	}
	gotDue := map[int32]string{}
	for _, d := range due {
		gotDue[d.AccountID] = d.BillingStatus
	}
	// Not holdExpired or holdHeld: an account with an "active" override on its
	// row is never due, run out or not. It is ended first (below), which
	// restarts its grace or its hold.
	wantDue := map[int32]string{lapsed: "active", graceOver: "past_due", holdOver: "frozen", staffFrozen: "past_due"}
	if len(gotDue) != len(wantDue) {
		t.Errorf("due = %v, want %v", gotDue, wantDue)
	}
	for id, status := range wantDue {
		if gotDue[id] != status {
			t.Errorf("account %d: due as %q, want %q", id, gotDue[id], status)
		}
	}

	status := func(id int32) db.GetAccountBillingRow {
		t.Helper()
		r, err := q.GetAccountBilling(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// Each move changes exactly the accounts it is for, once.
	grace, hold := now.Add(14*day), now.Add(90*day)
	for _, id := range []int32{lapsed, notYet, openEnded, card, graceOver, old, heldActive, ended, unpaid} {
		n, err := q.BillingToPastDue(ctx, db.BillingToPastDueParams{AccountID: id, Now: now, GraceEndsAt: grace})
		if err != nil || (n == 1) != (id == lapsed) {
			t.Errorf("BillingToPastDue(%d) = %d, %v", id, n, err)
		}
	}
	if r := status(lapsed); r.BillingStatus != "past_due" || !r.GraceEndsAt.Time.Equal(grace) {
		t.Errorf("lapsed account = %+v", r)
	}
	if n, _ := q.BillingToPastDue(ctx, db.BillingToPastDueParams{AccountID: lapsed, Now: now, GraceEndsAt: grace.Add(day)}); n != 0 {
		t.Error("the move to past_due ran twice")
	}
	for _, id := range []int32{graceOver, inGrace, holdExpired, staffFrozen, lapsed, holdOver, old, ended} {
		n, err := q.BillingToFrozen(ctx, db.BillingToFrozenParams{AccountID: id, Now: now, HoldEndsAt: hold})
		want := id == graceOver || id == staffFrozen
		if err != nil || (n == 1) != want {
			t.Errorf("BillingToFrozen(%d) = %d, %v", id, n, err)
		}
	}
	if r := status(graceOver); r.BillingStatus != "frozen" || !r.FrozenAt.Time.Equal(now) || !r.HoldEndsAt.Time.Equal(hold) || !r.GraceEndsAt.Valid {
		t.Errorf("frozen account = %+v", r)
	}
	if n, _ := q.BillingToFrozen(ctx, db.BillingToFrozenParams{AccountID: graceOver, Now: now, HoldEndsAt: hold.Add(day)}); n != 0 {
		t.Error("the move to frozen ran twice")
	}
	for _, id := range []int32{holdOver, held, heldActive, holdHeld, graceOver, old, ended} {
		n, err := q.BillingToEnded(ctx, db.BillingToEndedParams{AccountID: id, Now: now})
		if err != nil || (n == 1) != (id == holdOver) {
			t.Errorf("BillingToEnded(%d) = %d, %v", id, n, err)
		}
	}
	if r := status(holdOver); r.BillingStatus != "ended" || !r.HoldEndsAt.Valid {
		t.Errorf("ended account = %+v", r)
	}
	// Overrides that ran out: exactly the two "active" ones with a date that
	// has passed. Ending one clears it and restarts the clock of the state the
	// account is in, never moving a date earlier, once.
	over, err := q.ListBillingOverridesEnded(ctx, now)
	if err != nil || len(over) != 2 {
		t.Fatalf("ListBillingOverridesEnded = %+v, %v", over, err)
	}
	for _, o := range over {
		if (o.AccountID != holdExpired || o.BillingStatus != "past_due") && (o.AccountID != holdHeld || o.BillingStatus != "frozen") {
			t.Errorf("override listed as ended: %+v", o)
		}
		arg := db.BillingEndOverrideParams{AccountID: o.AccountID, BillingStatus: o.BillingStatus, OverrideUntil: o.ServiceOverrideUntil.Time, Now: now,
			GraceEndsAt: o.ServiceOverrideUntil.Time.Add(14 * day), HoldEndsAt: o.ServiceOverrideUntil.Time.Add(90 * day)}
		// Not when the account changed since the list (another status, another date).
		stale := arg
		stale.BillingStatus = "active"
		if n, _ := q.BillingEndOverride(ctx, stale); n != 0 {
			t.Error("BillingEndOverride matched a status the account is not in")
		}
		stale = arg
		stale.OverrideUntil = arg.OverrideUntil.Add(time.Hour)
		if n, _ := q.BillingEndOverride(ctx, stale); n != 0 {
			t.Error("BillingEndOverride matched another override")
		}
		if n, err := q.BillingEndOverride(ctx, arg); err != nil || n != 1 {
			t.Fatalf("BillingEndOverride(%d) = %d, %v", o.AccountID, n, err)
		}
		if n, _ := q.BillingEndOverride(ctx, arg); n != 0 {
			t.Error("an override was ended twice")
		}
	}
	if r := status(holdExpired); r.BillingStatus != "past_due" || !r.GraceEndsAt.Time.Equal(now.Add(14*day)) || r.HoldEndsAt.Valid ||
		r.ServiceOverride.Valid || r.ServiceOverrideUntil.Valid {
		t.Errorf("past-due account after its override ended = %+v", r)
	}
	if r := status(holdHeld); r.BillingStatus != "frozen" || !r.HoldEndsAt.Time.Equal(now.Add(89*day)) || r.GraceEndsAt.Valid ||
		r.ServiceOverride.Valid || r.ServiceOverrideNote != "" || !r.FrozenAt.Time.Equal(now.Add(-120*day)) {
		t.Errorf("frozen account after its override ended = %+v", r)
	}
	// An override with no end date, a frozen one, and one not yet over are not ended.
	notOver := billed("held a while yet", db.SetAccountBillingParams{BillingStatus: "frozen", HoldEndsAt: ts(now.Add(-day)),
		ServiceOverride: text("active"), ServiceOverrideUntil: ts(now.Add(time.Second))})
	frozenOver := billed("staff freeze over", db.SetAccountBillingParams{BillingStatus: "frozen", HoldEndsAt: ts(now.Add(day)),
		ServiceOverride: text("frozen"), ServiceOverrideUntil: ts(now.Add(-day))})
	if over, _ := q.ListBillingOverridesEnded(ctx, now); len(over) != 0 {
		t.Errorf("still listed as ended: %+v", over)
	}
	for _, id := range []int32{notOver, frozenOver, heldActive} {
		if n, _ := q.BillingEndOverride(ctx, db.BillingEndOverrideParams{AccountID: id, BillingStatus: "frozen", OverrideUntil: now.Add(-day), Now: now,
			GraceEndsAt: now.Add(14 * day), HoldEndsAt: now.Add(900 * day)}); n != 0 {
			t.Errorf("BillingEndOverride touched account %d", id)
		}
	}
	// A restart never shortens: a hold staff set further out stays.
	long := billed("long hold", db.SetAccountBillingParams{BillingStatus: "frozen", HoldEndsAt: ts(now.Add(365 * day)),
		ServiceOverride: text("active"), ServiceOverrideUntil: ts(now.Add(-day))})
	if n, _ := q.BillingEndOverride(ctx, db.BillingEndOverrideParams{AccountID: long, BillingStatus: "frozen", OverrideUntil: now.Add(-day), Now: now,
		GraceEndsAt: now.Add(13 * day), HoldEndsAt: now.Add(89 * day)}); n != 1 || !status(long).HoldEndsAt.Time.Equal(now.Add(365*day)) {
		t.Errorf("long hold after its override ended = %+v", status(long))
	}
	// And the two whose clocks restarted are not due anything.
	for _, id := range []int32{holdExpired, holdHeld} {
		if n, _ := q.BillingToFrozen(ctx, db.BillingToFrozenParams{AccountID: id, Now: now, HoldEndsAt: hold}); n != 0 {
			t.Errorf("account %d was frozen right after its override ended", id)
		}
		if n, _ := q.BillingToEnded(ctx, db.BillingToEndedParams{AccountID: id, Now: now}); n != 0 {
			t.Errorf("account %d was ended right after its override ended", id)
		}
	}

	// A lost race: staff record the payment after the job listed the account.
	raced := billed("raced", db.SetAccountBillingParams{BillingStatus: "past_due", GraceEndsAt: ts(now)})
	if err := set(db.SetAccountBillingParams{AccountID: raced, BillingStatus: "active", BillingSource: inv, PaidThrough: ts(now.Add(30 * day))}); err != nil {
		t.Fatal(err)
	}
	if n, _ := q.BillingToFrozen(ctx, db.BillingToFrozenParams{AccountID: raced, Now: now, HoldEndsAt: hold}); n != 0 || status(raced).BillingStatus != "active" {
		t.Error("the job froze an account staff had just reactivated")
	}
	// Nothing is due any more except what moved one step and is not yet due again.
	if due, _ := q.ListBillingDue(ctx, now); len(due) != 0 {
		t.Errorf("a second pass still has %+v", due)
	}

	watched, err := q.ListBillingWatched(ctx)
	if err != nil {
		t.Fatalf("ListBillingWatched: %v", err)
	}
	seen := map[int32]bool{}
	for _, w := range watched {
		seen[w.AccountID] = true
	}
	for id, want := range map[int32]bool{old: false, other: false, notYet: false, openEnded: false, card: false, raced: false,
		lapsed: true, graceOver: true, inGrace: true, holdOver: true, held: true, heldActive: true, ended: true, unpaid: true} {
		if seen[id] != want {
			t.Errorf("account %d watched = %v, want %v", id, seen[id], want)
		}
	}

	// ── Streams, and the readers' queries ───────────────────────
	var stateID int32
	if err := tx.QueryRow(ctx, `INSERT INTO states (name) VALUES ('Billing State') RETURNING state_id`).Scan(&stateID); err != nil {
		t.Fatal(err)
	}
	site := insertSublocation(t, ctx, tx, stateID, "Billing Site")
	closed := insertSublocation(t, ctx, tx, stateID, "Billing Closed Site")
	exec(t, ctx, tx, `UPDATE sublocations SET visibility = 'private', account_id = $2 WHERE sublocation_id = $1`, closed, held)
	exec(t, ctx, tx, `UPDATE sublocations SET account_id = $2 WHERE sublocation_id = $1`, site, held)
	camera := func(title string, sub int32, acct *int32, status, visibility, stream string) int32 {
		t.Helper()
		var id int32
		if err := tx.QueryRow(ctx,
			`INSERT INTO videos (title, src, state_id, sublocation_id, status, visibility, account_id, stream_id)
			 VALUES ($1, 'https://s.example/memfs/'||$1||'.m3u8', $2, $3, $4, $5, $6, NULLIF($7, '')) RETURNING video_id`,
			title, stateID, sub, status, visibility, acct, stream).Scan(&id); err != nil {
			t.Fatalf("insert camera %s: %v", title, err)
		}
		return id
	}
	pub := camera("bpub", site, &held, "active", "public", "s-pub")
	priv := camera("bpriv", site, &held, "active", "private", "s-priv")
	inClosed := camera("bclosed", closed, &held, "active", "public", "s-closed")
	paused := camera("bpaused", site, &held, "paused", "private", "s-paused")
	camera("bexternal", site, &held, "active", "private", "")
	unowned := camera("bunowned", site, nil, "active", "public", "s-unowned")

	streams, err := q.ListAccountStreams(ctx, held)
	if err != nil || len(streams) != 3 {
		t.Fatalf("ListAccountStreams = %+v, %v", streams, err)
	}
	for i, want := range []db.ListAccountStreamsRow{{VideoID: pub, StreamID: "s-pub"}, {VideoID: priv, StreamID: "s-priv", Private: true}, {VideoID: inClosed, StreamID: "s-closed", Private: true}} {
		if streams[i] != want {
			t.Errorf("stream %d = %+v, want %+v", i, streams[i], want)
		}
	}
	// The mark is on the camera. No camera is marked to begin with.
	if ids, err := q.ListStoppedStreams(ctx); err != nil || len(ids) != 0 || status(held).StreamsStoppedAt.Valid {
		t.Errorf("stopped streams before any freeze = %v, %v", ids, err)
	}
	mark := func(id int32, at pgtype.Timestamptz) {
		t.Helper()
		if err := q.SetCameraStreamStopped(ctx, db.SetCameraStreamStoppedParams{VideoID: id, StoppedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	mark(priv, ts(now))
	mark(paused, ts(now.Add(-time.Hour)))
	mark(unowned, ts(now.Add(-2*time.Hour)))
	if ids, _ := q.ListStoppedStreams(ctx); len(ids) != 3 {
		t.Errorf("stopped streams = %v", ids)
	}
	// The account reads the earliest mark of its own cameras; a marked camera
	// is listed for its account even when it is no longer running.
	if r := status(held); !r.StreamsStoppedAt.Time.Equal(now.Add(-time.Hour)) {
		t.Errorf("streams_stopped_at = %+v", r.StreamsStoppedAt)
	}
	streams, _ = q.ListAccountStreams(ctx, held)
	if len(streams) != 4 || streams[1] != (db.ListAccountStreamsRow{VideoID: priv, StreamID: "s-priv", Private: true, Stopped: true}) ||
		streams[3] != (db.ListAccountStreamsRow{VideoID: paused, StreamID: "s-paused", Private: true, Stopped: true}) || streams[0].Stopped {
		t.Errorf("ListAccountStreams with marks = %+v", streams)
	}
	// One camera as the syncer reads it: where it is, and its account's state.
	cs, err := q.GetCameraStream(ctx, priv)
	if err != nil || cs.AccountID == nil || *cs.AccountID != held || cs.Status != "active" || cs.StreamID.String != "s-priv" || !cs.Private ||
		!cs.BillingStoppedAt.Time.Equal(now) || cs.BillingStatus != "frozen" || cs.ServiceOverride.Valid {
		t.Errorf("GetCameraStream(private) = %+v, %v", cs, err)
	}
	if cs, err := q.GetCameraStream(ctx, inClosed); err != nil || !cs.Private || cs.BillingStoppedAt.Valid {
		t.Errorf("GetCameraStream(private through its location) = %+v, %v", cs, err)
	}
	if cs, err := q.GetCameraStream(ctx, unowned); err != nil || cs.AccountID != nil || cs.BillingStatus != "exempt" || cs.Private || !cs.BillingStoppedAt.Valid {
		t.Errorf("GetCameraStream(no account) = %+v, %v", cs, err)
	}
	if _, err := q.GetCameraStream(ctx, 0); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetCameraStream(unknown) = %v", err)
	}
	// The mark follows the camera to another account.
	exec(t, ctx, tx, `UPDATE videos SET account_id = $2 WHERE video_id = $1`, priv, other)
	if cs, _ := q.GetCameraStream(ctx, priv); *cs.AccountID != other || cs.BillingStatus != "exempt" || !cs.BillingStoppedAt.Valid {
		t.Errorf("GetCameraStream after a move = %+v", cs)
	}
	if got, _ := q.ListAccountStreams(ctx, other); len(got) != 1 || got[0].VideoID != priv || !got[0].Stopped {
		t.Errorf("the new account's streams = %+v", got)
	}
	exec(t, ctx, tx, `UPDATE videos SET account_id = $2 WHERE video_id = $1`, priv, held)
	mark(paused, pgtype.Timestamptz{})
	mark(unowned, pgtype.Timestamptz{})
	mark(priv, pgtype.Timestamptz{})
	if ids, _ := q.ListStoppedStreams(ctx); len(ids) != 0 || status(held).StreamsStoppedAt.Valid {
		t.Errorf("after clearing: %v", ids)
	}
	if r := status(held); r.LocationsUsed != 2 || status(unpaid).LocationsUsed != 0 {
		t.Errorf("locations_used = %d, want 2", r.LocationsUsed)
	}
	if r := status(held); r.CamerasUsed != 5 {
		t.Errorf("cameras_used = %d, want 5", r.CamerasUsed)
	}

	// Every reader's row carries the frozen account's columns...
	plan, err := q.GetAccountPlan(ctx, held)
	if err != nil || plan.BillingStatus != "frozen" || !plan.HoldEndsAt.Valid || plan.GraceEndsAt.Valid || plan.ServiceOverride.Valid {
		t.Errorf("GetAccountPlan = %+v, %v", plan, err)
	}
	src, err := q.GetPlayableVideoSource(ctx, priv)
	if err != nil || !src.Private || src.AccountID == nil || *src.AccountID != held || src.BillingStatus != "frozen" {
		t.Errorf("GetPlayableVideoSource(private) = %+v, %v", src, err)
	}
	owner, err := q.GetVideoArchiveOwner(ctx, inClosed)
	if err != nil || !owner.Private || owner.AccountID == nil || owner.BillingStatus != "frozen" {
		t.Errorf("GetVideoArchiveOwner = %+v, %v", owner, err)
	}
	// ...and a camera with no account reads exempt, not NULL.
	src, err = q.GetPlayableVideoSource(ctx, unowned)
	if err != nil || src.Private || src.AccountID != nil || src.BillingStatus != "exempt" || src.GraceEndsAt.Valid || src.ServiceOverride.Valid {
		t.Errorf("GetPlayableVideoSource(no account) = %+v, %v", src, err)
	}
	if owner, err := q.GetVideoArchiveOwner(ctx, unowned); err != nil || owner.BillingStatus != "exempt" || owner.AccountID != nil {
		t.Errorf("GetVideoArchiveOwner(no account) = %+v, %v", owner, err)
	}
	// The capture list still has every active camera on the streaming
	// server: which of them a freeze skips is plans.Resolve's answer.
	sources, err := q.ListArchiveSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[int32]db.ListArchiveSourcesRow{}
	for _, s := range sources {
		listed[s.VideoID] = s
	}
	for id, private := range map[int32]bool{pub: false, priv: true, inClosed: true} {
		if s, ok := listed[id]; !ok || s.Private != private || s.BillingStatus != "frozen" {
			t.Errorf("archive source %d = %+v (listed %v)", id, s, ok)
		}
	}
	if s := listed[unowned]; s.BillingStatus != "exempt" || s.Private || s.AccountID != nil {
		t.Errorf("archive source with no account = %+v", s)
	}
	cams, err := q.ListCamerasV1(ctx, db.ListCamerasV1Params{AccountID: &held, RowLimit: 50})
	if err != nil || len(cams) != 5 {
		t.Fatalf("ListCamerasV1 = %d rows, %v", len(cams), err)
	}
	for _, c := range cams {
		if c.BillingStatus != "frozen" {
			t.Errorf("camera %d billing = %q", c.VideoID, c.BillingStatus)
		}
	}
	if cams, err := q.ListCamerasV1(ctx, db.ListCamerasV1Params{CameraID: &unowned, RowLimit: 1}); err != nil || len(cams) != 1 || cams[0].BillingStatus != "exempt" {
		t.Errorf("ListCamerasV1(no account) = %+v, %v", cams, err)
	}
	accts, err := q.ListAccountRetention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range accts {
		if a.AccountID == held {
			found = a.BillingStatus == "frozen"
		}
		if a.AccountID == old && (a.BillingStatus != "exempt" || a.Plan.String != "pro") {
			t.Errorf("the old account's retention row = %+v", a)
		}
	}
	if !found {
		t.Error("ListAccountRetention does not carry the frozen account's state")
	}
	rows, err := q.ListCameraRetention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.AccountID == held && r.BillingStatus != "frozen" {
			t.Errorf("camera retention row = %+v", r)
		}
		if r.VideoID == unowned {
			t.Error("a camera with no account has a retention row")
		}
	}
	staff, err := q.ListAccountsStaffV1(ctx, db.ListAccountsStaffV1Params{AccountID: &lapsed, RowLimit: 1})
	if err != nil || len(staff) != 1 || staff[0].BillingStatus != "past_due" || staff[0].BillingSource.String != "invoice" ||
		!staff[0].GraceEndsAt.Time.Equal(grace) || !staff[0].PaidThrough.Time.Equal(now) {
		t.Errorf("ListAccountsStaffV1 = %+v, %v", staff, err)
	}

	// The frozen account's public camera is as public as ever; its private
	// ones were never public.
	if _, err := q.GetPublicVideoSource(ctx, pub); err != nil {
		t.Errorf("public camera of a frozen account: %v", err)
	}
	for _, id := range []int32{priv, inClosed} {
		if _, err := q.GetPublicVideoSource(ctx, id); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("private camera %d has a public source: %v", id, err)
		}
	}

	// Deleting an account keeps its ledger, unowned.
	if _, err := q.DeleteAccount(ctx, other); err != nil {
		t.Fatal(err)
	}
	if n := scalar[int64](t, ctx, tx, `SELECT COUNT(*) FROM billing_events WHERE account_id IS NULL AND actor = 'sam'`); n != 1 {
		t.Errorf("ledger rows left by a deleted account = %d, want 1", n)
	}
}
