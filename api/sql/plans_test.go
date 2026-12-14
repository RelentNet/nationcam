package sql

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// TestPlansAndRetention checks what DAN-586 added to the schema and the
// queries against a real database: the schema applies twice (it runs on every
// boot) and keeps what was stored, rows written the way the previous image
// writes them are valid and read as "no plan", the CHECKs refuse unknown
// plans and rules, and the retention query hands each account-owned camera
// its account's plan and the right project end date.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestPlansAndRetention(t *testing.T) {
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

	one := func(sql string, args ...any) int32 {
		t.Helper()
		var id int32
		if err := tx.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return id
	}
	// refused runs a statement that must fail, inside a savepoint so the
	// transaction survives it.
	refused := func(what, sql string, args ...any) {
		t.Helper()
		sp, _ := tx.Begin(ctx)
		_, err := sp.Exec(ctx, sql, args...)
		_ = sp.Rollback(ctx)
		if err == nil {
			t.Errorf("%s: accepted, want a CHECK violation", what)
		}
	}
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }
	date := func(s string) pgtype.Date {
		if s == "" {
			return pgtype.Date{}
		}
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return pgtype.Date{Time: d, Valid: true}
	}
	day := func(d pgtype.Date) string {
		if !d.Valid {
			return ""
		}
		return d.Time.Format(time.DateOnly)
	}

	// Rows written the way the previous image writes them: no new column
	// named. They are valid and read as no plan, no override, no end date.
	state := one(`INSERT INTO states (name) VALUES ('Plans State') RETURNING state_id`)
	none := one(`INSERT INTO accounts (name, created_by) VALUES ('No Plan Co', 'staff') RETURNING account_id`)
	loc := one(`INSERT INTO sublocations (name, state_id, account_id) VALUES ('Old Site', $1, $2) RETURNING sublocation_id`, state, none)
	got, err := q.GetAccountPlan(ctx, none)
	if err != nil || got.Plan.Valid || got.PhotoRetention.Valid || got.ProjectEndDate.Valid {
		t.Fatalf("a row from the previous image = %+v, %v", got, err)
	}
	var locEnd pgtype.Date
	if err := tx.QueryRow(ctx, `SELECT project_end_date FROM sublocations WHERE sublocation_id = $1`, loc).Scan(&locEnd); err != nil || locEnd.Valid {
		t.Fatalf("location end date = %+v, %v", locEnd, err)
	}

	// Every plan and every rule the code knows is accepted; NULL clears.
	for _, plan := range []string{"essential", "pro", "premium", ""} {
		for _, rule := range []string{"standard", "project_plus_1y", "3y", "permanent", ""} {
			n, err := q.SetAccountPlan(ctx, db.SetAccountPlanParams{AccountID: none, Plan: text(plan), PhotoRetention: text(rule), ProjectEndDate: date("2027-03-31")})
			if err != nil || n != 1 {
				t.Fatalf("SetAccountPlan(%q, %q) = %d, %v", plan, rule, n, err)
			}
			got, err := q.GetAccountPlan(ctx, none)
			if err != nil || got.Plan.String != plan || got.Plan.Valid != (plan != "") ||
				got.PhotoRetention.String != rule || got.PhotoRetention.Valid != (rule != "") || day(got.ProjectEndDate) != "2027-03-31" {
				t.Fatalf("after SetAccountPlan(%q, %q): %+v, %v", plan, rule, got, err)
			}
		}
	}
	if n, _ := q.SetAccountPlan(ctx, db.SetAccountPlanParams{AccountID: -1, Plan: text("pro")}); n != 0 {
		t.Errorf("SetAccountPlan on an unknown account = %d rows", n)
	}
	if _, err := q.GetAccountPlan(ctx, -1); err != pgx.ErrNoRows {
		t.Errorf("GetAccountPlan on an unknown account: %v", err)
	}

	// The CHECKs.
	refused("an unknown plan", `UPDATE accounts SET plan = 'gold' WHERE account_id = $1`, none)
	refused("an empty plan", `UPDATE accounts SET plan = '' WHERE account_id = $1`, none)
	refused("a plan in capitals", `UPDATE accounts SET plan = 'Pro' WHERE account_id = $1`, none)
	refused("an unknown retention rule", `UPDATE accounts SET photo_retention = '10y' WHERE account_id = $1`, none)
	refused("an empty retention rule", `UPDATE accounts SET photo_retention = '' WHERE account_id = $1`, none)
	refused("an unknown plan on insert", `INSERT INTO accounts (name, plan) VALUES ('Bad', 'free')`)
	sp, _ := tx.Begin(ctx)
	if _, err := db.New(sp).SetAccountPlan(ctx, db.SetAccountPlanParams{AccountID: none, Plan: text("gold")}); err == nil {
		t.Error("SetAccountPlan accepted an unknown plan")
	}
	_ = sp.Rollback(ctx)

	// The retention query: one row per camera that has an account, whatever
	// its status; the end date is the location's, else the account's.
	if _, err := q.SetAccountPlan(ctx, db.SetAccountPlanParams{AccountID: none}); err != nil {
		t.Fatal(err)
	}
	essential := one(`INSERT INTO accounts (name, created_by, plan, project_end_date) VALUES ('Essential Co', 'staff', 'essential', '2027-01-31') RETURNING account_id`)
	pro := one(`INSERT INTO accounts (name, created_by, plan, photo_retention) VALUES ('Pro Co', 'staff', 'pro', 'permanent') RETURNING account_id`)
	siteA := one(`INSERT INTO sublocations (name, state_id, account_id, project_end_date) VALUES ('Site A', $1, $2, '2026-06-30') RETURNING sublocation_id`, state, essential)
	siteB := one(`INSERT INTO sublocations (name, state_id, account_id) VALUES ('Site B', $1, $2) RETURNING sublocation_id`, state, essential)
	cam := func(title string, account, sub *int32, status string) int32 {
		return one(`INSERT INTO videos (title, src, state_id, account_id, sublocation_id, status) VALUES ($1, 'x', $2, $3, $4, $5) RETURNING video_id`,
			title, state, account, sub, status)
	}
	noAccount := cam("Public cam", nil, nil, "active")
	noPlan := cam("No plan cam", &none, &loc, "active")
	atA := cam("Site A cam", &essential, &siteA, "active")
	atB := cam("Site B cam", &essential, &siteB, "paused")
	loose := cam("No site cam", &essential, nil, "rejected")
	proCam := cam("Pro cam", &pro, nil, "inactive")

	rows, err := q.ListCameraRetention(ctx)
	if err != nil {
		t.Fatalf("ListCameraRetention: %v", err)
	}
	type policy struct {
		account         int32
		plan, rule, end string
	}
	seen := map[int32]policy{}
	for _, r := range rows {
		seen[r.VideoID] = policy{r.AccountID, r.Plan.String, r.PhotoRetention.String, day(r.ProjectEndDate)}
	}
	for id, want := range map[int32]policy{
		noPlan: {none, "", "", ""},
		atA:    {essential, "essential", "", "2026-06-30"}, // the location's date wins
		atB:    {essential, "essential", "", "2027-01-31"}, // the account's date
		loose:  {essential, "essential", "", "2027-01-31"},
		proCam: {pro, "pro", "permanent", ""},
	} {
		if seen[id] != want {
			t.Errorf("camera %d: %+v, want %+v", id, seen[id], want)
		}
	}
	if _, listed := seen[noAccount]; listed {
		t.Error("a camera with no account is in the retention list")
	}

	// The storage area (DAN-585). Every account is in the account retention
	// list, with or without a camera, with its own end date (not a
	// location's).
	empty := one(`INSERT INTO accounts (name, created_by, plan) VALUES ('No cameras yet', 'staff', 'premium') RETURNING account_id`)
	accounts, err := q.ListAccountRetention(ctx)
	if err != nil {
		t.Fatalf("ListAccountRetention: %v", err)
	}
	type accountPolicy struct{ plan, rule, end string }
	seenAccounts := map[int32]accountPolicy{}
	for _, a := range accounts {
		seenAccounts[a.AccountID] = accountPolicy{a.Plan.String, a.PhotoRetention.String, day(a.ProjectEndDate)}
	}
	for id, want := range map[int32]accountPolicy{
		none:      {"", "", ""},
		essential: {"essential", "", "2027-01-31"},
		pro:       {"pro", "permanent", ""},
		empty:     {"premium", "", ""},
	} {
		if got, ok := seenAccounts[id]; !ok || got != want {
			t.Errorf("account %d in the retention list: %+v (listed %v), want %+v", id, got, ok, want)
		}
	}
	// Where a camera's frames are: its account, or none; and whether it is
	// private. No row for an id that is not a camera.
	for id, want := range map[int32]*int32{noAccount: nil, atA: &essential, proCam: &pro} {
		owner, err := q.GetVideoArchiveOwner(ctx, id)
		if err != nil || owner.Private || (owner.AccountID == nil) != (want == nil) || (want != nil && *owner.AccountID != *want) {
			t.Errorf("GetVideoArchiveOwner(%d) = %+v, %v", id, owner, err)
		}
	}
	if _, err := q.GetVideoArchiveOwner(ctx, -1); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetVideoArchiveOwner of no camera: %v", err)
	}
	// A location move reads each camera's owner first, then moves them all.
	siteC := one(`INSERT INTO sublocations (name, state_id, account_id) VALUES ('Site C', $1, $2) RETURNING sublocation_id`, state, essential)
	own := cam("Site C cam", &essential, &siteC, "active")
	mixed := cam("Moved in from another account", &pro, &siteC, "active")
	owners, err := q.ListSublocationVideoOwners(ctx, &siteC)
	if err != nil || len(owners) != 2 || owners[0].VideoID != own || *owners[0].AccountID != essential || owners[1].VideoID != mixed || *owners[1].AccountID != pro {
		t.Fatalf("ListSublocationVideoOwners = %+v, %v", owners, err)
	}
	if err := q.AssignSublocationVideosAccount(ctx, db.AssignSublocationVideosAccountParams{SublocationID: &siteC, AccountID: &empty}); err != nil {
		t.Fatal(err)
	}
	if owner, err := q.GetVideoArchiveOwner(ctx, mixed); err != nil || *owner.AccountID != empty {
		t.Errorf("after the move: %+v, %v", owner, err)
	}
	// An account that is deleted leaves its cameras with no account: their
	// frames stay in its old area and it drops out of the account list.
	doomed := one(`INSERT INTO accounts (name, created_by, plan) VALUES ('Leaving', 'staff', 'pro') RETURNING account_id`)
	orphaned := cam("Leaving cam", &doomed, nil, "active")
	if _, err := tx.Exec(ctx, `DELETE FROM accounts WHERE account_id = $1`, doomed); err != nil {
		t.Fatal(err)
	}
	if owner, err := q.GetVideoArchiveOwner(ctx, orphaned); err != nil || owner.AccountID != nil {
		t.Errorf("a deleted account's camera: %+v, %v", owner, err)
	}
	accounts, _ = q.ListAccountRetention(ctx)
	for _, a := range accounts {
		if a.AccountID == doomed {
			t.Error("a deleted account is still in the retention list")
		}
	}

	// A location's own date: set, read back through the v1 location query,
	// cleared.
	if n, err := q.SetSublocationProjectEnd(ctx, db.SetSublocationProjectEndParams{SublocationID: siteB, ProjectEndDate: date("2028-02-29")}); err != nil || n != 1 {
		t.Fatalf("SetSublocationProjectEnd = %d, %v", n, err)
	}
	locs, err := q.ListLocationsV1(ctx, db.ListLocationsV1Params{LocationID: &siteB, RowLimit: 1})
	if err != nil || len(locs) != 1 || day(locs[0].ProjectEndDate) != "2028-02-29" {
		t.Fatalf("ListLocationsV1 = %+v, %v", locs, err)
	}
	if n, err := q.SetSublocationProjectEnd(ctx, db.SetSublocationProjectEndParams{SublocationID: siteB}); err != nil || n != 1 {
		t.Fatalf("clear = %d, %v", n, err)
	}
	if locs, _ = q.ListLocationsV1(ctx, db.ListLocationsV1Params{LocationID: &siteB, RowLimit: 1}); locs[0].ProjectEndDate.Valid {
		t.Error("the location's end date was not cleared")
	}
	if n, _ := q.SetSublocationProjectEnd(ctx, db.SetSublocationProjectEndParams{SublocationID: -1}); n != 0 {
		t.Errorf("SetSublocationProjectEnd on an unknown location = %d rows", n)
	}

	// The staff account list carries the three columns.
	staff, err := q.ListAccountsStaffV1(ctx, db.ListAccountsStaffV1Params{AccountID: &pro, RowLimit: 1})
	if err != nil || len(staff) != 1 || staff[0].Plan.String != "pro" || staff[0].PhotoRetention.String != "permanent" || staff[0].ProjectEndDate.Valid {
		t.Fatalf("ListAccountsStaffV1 = %+v, %v", staff, err)
	}
	// The older account query still reads, with the same columns as before.
	if a, err := q.GetAccount(ctx, pro); err != nil || a.Name != "Pro Co" {
		t.Fatalf("GetAccount = %+v, %v", a, err)
	}

	// The schema runs on every boot: applying it again changes nothing that
	// was stored, and the CHECKs are still there.
	if _, err := tx.Exec(ctx, Schema); err != nil {
		t.Fatalf("apply schema a second time: %v", err)
	}
	if got, err := q.GetAccountPlan(ctx, essential); err != nil || got.Plan.String != "essential" || day(got.ProjectEndDate) != "2027-01-31" {
		t.Fatalf("after the second apply: %+v, %v", got, err)
	}
	if got, err := q.GetAccountPlan(ctx, pro); err != nil || got.PhotoRetention.String != "permanent" {
		t.Fatalf("after the second apply: %+v, %v", got, err)
	}
	var siteAEnd pgtype.Date
	if err := tx.QueryRow(ctx, `SELECT project_end_date FROM sublocations WHERE sublocation_id = $1`, siteA).Scan(&siteAEnd); err != nil || day(siteAEnd) != "2026-06-30" {
		t.Fatalf("location end date after the second apply = %v, %v", siteAEnd, err)
	}
	refused("an unknown plan after the second apply", `UPDATE accounts SET plan = 'gold' WHERE account_id = $1`, none)
	refused("an unknown rule after the second apply", `UPDATE accounts SET photo_retention = 'forever' WHERE account_id = $1`, none)
	var checks int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM pg_constraint WHERE conname IN ('accounts_plan_check', 'accounts_photo_retention_check') AND connamespace = current_schema()::regnamespace`).Scan(&checks); err != nil || checks != 2 {
		t.Errorf("plan CHECK constraints = %d, %v; want exactly 2", checks, err)
	}
}
