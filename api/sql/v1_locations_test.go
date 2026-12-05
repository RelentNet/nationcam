package sql

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// TestListLocationsV1 runs the /api/v1 location query against a real
// database: the account, location and picked-for filters, id order, paging,
// the camera count, and the states list.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestListLocationsV1(t *testing.T) {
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
	a, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: "Locations Co", CreatedBy: "alice"})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	b, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: "Other Co", CreatedBy: "bob"})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	state := one(`INSERT INTO states (name) VALUES ('V1 Loc State') RETURNING state_id`)
	loc := func(name string, account *int32) int32 {
		return one(`INSERT INTO sublocations (name, state_id, account_id, lat, lng, host_since)
		            VALUES ($1, $2, $3, 30.5, -90.5, '2024-05-01') RETURNING sublocation_id`, name, state, account)
	}
	a1, a2, a3 := loc("a1", &a), loc("a2", &a), loc("a3", &a)
	b1 := loc("b1", &b)
	n1 := loc("n1", nil)
	camera := func(title string, sub int32) int32 {
		return one(`INSERT INTO videos (title, src, state_id, sublocation_id, account_id, status)
		            VALUES ($1, 'https://example.test/x.m3u8', $2, $3, $4, 'pending') RETURNING video_id`, title, state, sub, a)
	}
	camera("c1", a2)
	picked := camera("c2", a2)
	if _, err := tx.Exec(ctx, `INSERT INTO account_members (account_id, user_id, role, all_cameras) VALUES ($1, 'victor', 'viewer', false)`, a); err != nil {
		t.Fatalf("add member: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO account_member_videos (account_id, user_id, video_id) VALUES ($1, 'victor', $2)`, a, picked); err != nil {
		t.Fatalf("pick camera: %v", err)
	}

	list := func(arg db.ListLocationsV1Params) []db.ListLocationsV1Row {
		t.Helper()
		if arg.RowLimit == 0 {
			arg.RowLimit = 100
		}
		rows, err := q.ListLocationsV1(ctx, arg)
		if err != nil {
			t.Fatalf("list %+v: %v", arg, err)
		}
		return rows
	}
	expect := func(name string, got []db.ListLocationsV1Row, want ...int32) {
		t.Helper()
		ids := make([]int32, len(got))
		for i, r := range got {
			ids[i] = r.SublocationID
		}
		if !slices.Equal(ids, want) {
			t.Errorf("%s: ids = %v, want %v", name, ids, want)
		}
	}

	all := list(db.ListLocationsV1Params{AccountID: &a})
	expect("account", all, a1, a2, a3)
	expect("other account", list(db.ListLocationsV1Params{AccountID: &b}), b1)
	expect("picked for victor", list(db.ListLocationsV1Params{AccountID: &a, PickedFor: "victor"}), a2)
	expect("picked for a stranger", list(db.ListLocationsV1Params{AccountID: &a, PickedFor: "nobody"}))
	expect("first page", list(db.ListLocationsV1Params{AccountID: &a, RowLimit: 2}), a1, a2)
	expect("second page", list(db.ListLocationsV1Params{AccountID: &a, AfterID: a2, RowLimit: 2}), a3)
	expect("one", list(db.ListLocationsV1Params{LocationID: &a2}), a2)
	expect("one, wrong account", list(db.ListLocationsV1Params{LocationID: &a2, AccountID: &b}))
	expect("one with no account", list(db.ListLocationsV1Params{LocationID: &n1}), n1)
	expect("one, picked", list(db.ListLocationsV1Params{LocationID: &a2, PickedFor: "victor"}), a2)
	expect("one, not picked", list(db.ListLocationsV1Params{LocationID: &a1, PickedFor: "victor"}))

	if all[0].CameraCount != 0 || all[1].CameraCount != 2 {
		t.Errorf("camera counts = %d, %d; want 0, 2", all[0].CameraCount, all[1].CameraCount)
	}
	r := all[1]
	if r.Slug == "" || r.Status != "approved" && r.Status != "pending" || r.Visibility != "public" || r.StateName != "V1 Loc State" ||
		!r.Lat.Valid || r.Lat.Float64 != 30.5 || r.Lng.Float64 != -90.5 || !r.HostSince.Valid || r.HostSince.Time.Format("2006-01-02") != "2024-05-01" ||
		r.AccountID == nil || *r.AccountID != a {
		t.Errorf("columns: %+v", r)
	}

	states, err := q.ListStatesV1(ctx)
	if err != nil {
		t.Fatalf("states: %v", err)
	}
	found := false
	for i, s := range states {
		if s.StateID == state && s.Slug != "" {
			found = true
		}
		if i > 0 && states[i-1].Name > s.Name {
			t.Errorf("states are not in name order: %q before %q", states[i-1].Name, s.Name)
		}
	}
	if !found {
		t.Errorf("the new state is not in the list")
	}
}
