package sql

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// TestListCamerasV1 runs the /api/v1 camera query against a real database:
// the account, camera and picked-for filters, id order, paging, and the
// location columns (empty for a camera without one).
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestListCamerasV1(t *testing.T) {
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
	a, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: "Cameras Co", CreatedBy: "alice"})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	b, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: "Other Co", CreatedBy: "bob"})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	state := one(`INSERT INTO states (name) VALUES ('V1 Test State') RETURNING state_id`)
	loc := one(`INSERT INTO sublocations (name, state_id, account_id, visibility) VALUES ('V1 Pier', $1, $2, 'private') RETURNING sublocation_id`, state, a)
	camera := func(title string, account *int32, sub *int32) int32 {
		return one(`INSERT INTO videos (title, src, state_id, sublocation_id, account_id, stream_id)
		            VALUES ($1, 'https://example.test/x.m3u8', $2, $3, $4, 'stream-' || $1) RETURNING video_id`,
			title, state, sub, account)
	}
	a1 := camera("a1", &a, nil)
	a2 := camera("a2", &a, &loc)
	a3 := camera("a3", &a, nil)
	b1 := camera("b1", &b, nil)
	n1 := camera("n1", nil, nil)

	if _, err := tx.Exec(ctx, `INSERT INTO account_members (account_id, user_id, role, all_cameras) VALUES ($1, 'victor', 'viewer', false)`, a); err != nil {
		t.Fatalf("add member: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO account_member_videos (account_id, user_id, video_id) VALUES ($1, 'victor', $2)`, a, a2); err != nil {
		t.Fatalf("pick camera: %v", err)
	}

	list := func(arg db.ListCamerasV1Params) []db.ListCamerasV1Row {
		t.Helper()
		if arg.RowLimit == 0 {
			arg.RowLimit = 100
		}
		rows, err := q.ListCamerasV1(ctx, arg)
		if err != nil {
			t.Fatalf("list %+v: %v", arg, err)
		}
		return rows
	}
	ids := func(rows []db.ListCamerasV1Row) []int32 {
		out := make([]int32, len(rows))
		for i, r := range rows {
			out[i] = r.VideoID
		}
		return out
	}
	expect := func(name string, got []db.ListCamerasV1Row, want ...int32) {
		t.Helper()
		if !slices.Equal(ids(got), want) {
			t.Errorf("%s: ids = %v, want %v", name, ids(got), want)
		}
	}

	all := list(db.ListCamerasV1Params{AccountID: &a})
	expect("account", all, a1, a2, a3)
	expect("other account", list(db.ListCamerasV1Params{AccountID: &b}), b1)
	expect("picked for victor", list(db.ListCamerasV1Params{AccountID: &a, PickedFor: "victor"}), a2)
	expect("picked for a stranger", list(db.ListCamerasV1Params{AccountID: &a, PickedFor: "nobody"}))
	expect("first page", list(db.ListCamerasV1Params{AccountID: &a, RowLimit: 2}), a1, a2)
	expect("second page", list(db.ListCamerasV1Params{AccountID: &a, AfterID: a2, RowLimit: 2}), a3)
	expect("one camera", list(db.ListCamerasV1Params{CameraID: &a2}), a2)
	expect("one camera, its account", list(db.ListCamerasV1Params{CameraID: &a2, AccountID: &a}), a2)
	expect("one camera, wrong account", list(db.ListCamerasV1Params{CameraID: &a2, AccountID: &b}))
	expect("a camera with no account", list(db.ListCamerasV1Params{CameraID: &n1}), n1)
	expect("a camera with no account, by account", list(db.ListCamerasV1Params{CameraID: &n1, AccountID: &a}))
	expect("one camera, picked", list(db.ListCamerasV1Params{CameraID: &a2, PickedFor: "victor"}), a2)
	expect("one camera, not picked", list(db.ListCamerasV1Params{CameraID: &a1, PickedFor: "victor"}))

	plain, pier := all[0], all[1]
	if plain.SublocationID != nil || plain.SublocationName != "" || plain.SublocationVisibility != "" || plain.Visibility != "public" {
		t.Errorf("camera without a location: %+v", plain)
	}
	if pier.SublocationID == nil || *pier.SublocationID != loc || pier.SublocationName != "V1 Pier" ||
		pier.SublocationSlug == "" || pier.SublocationVisibility != "private" {
		t.Errorf("camera at a location: %+v", pier)
	}
	if pier.Slug == "" || pier.StateName != "V1 Test State" || pier.StateSlug == "" || pier.AccountID == nil || *pier.AccountID != a ||
		!pier.StreamID.Valid || pier.Status != "active" {
		t.Errorf("camera columns: %+v", pier)
	}
}
