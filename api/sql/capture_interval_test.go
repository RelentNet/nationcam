package sql

import (
	"context"
	"os"
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// TestCaptureInterval checks what DAN-208 added to the schema and the
// queries against a real database: a camera written the way the previous
// image writes it is valid and reads 15, the CHECK takes 1, 5 and 15 and
// nothing else, the archive's source list and the v1 camera query carry the
// stored interval with the account's plan (which is what the effective
// interval is worked out from), and the schema applies a second time without
// touching what was stored.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestCaptureInterval(t *testing.T) {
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
	refused := func(what, sql string, args ...any) {
		t.Helper()
		sp, _ := tx.Begin(ctx)
		_, err := sp.Exec(ctx, sql, args...)
		_ = sp.Rollback(ctx)
		if err == nil {
			t.Errorf("%s: accepted, want a violation", what)
		}
	}
	stored := func(id int32) int16 {
		t.Helper()
		var m int16
		if err := tx.QueryRow(ctx, `SELECT capture_interval_minutes FROM videos WHERE video_id = $1`, id).Scan(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	state := one(`INSERT INTO states (name) VALUES ('Capture State') RETURNING state_id`)
	pro := one(`INSERT INTO accounts (name, created_by, plan) VALUES ('Pro Co', 'staff', 'pro') RETURNING account_id`)
	none := one(`INSERT INTO accounts (name, created_by) VALUES ('No Plan Co', 'staff') RETURNING account_id`)
	// Written the way the previous image writes a camera: the column is not
	// named.
	cam := func(title string, account *int32, status string) int32 {
		return one(`INSERT INTO videos (title, src, state_id, account_id, status) VALUES ($1, 'x', $2, $3, $4) RETURNING video_id`,
			title, state, account, status)
	}
	public := cam("Public cam", nil, "active")
	proCam := cam("Pro cam", &pro, "active")
	noPlan := cam("No plan cam", &none, "active")
	paused := cam("Paused pro cam", &pro, "paused")
	for _, id := range []int32{public, proCam, noPlan, paused} {
		if got := stored(id); got != 15 {
			t.Fatalf("camera %d from the previous image reads %d, want 15", id, got)
		}
	}

	// The CHECK: 1, 5 and 15 through the query, nothing else by any road.
	for _, m := range []int16{1, 5, 15} {
		n, err := q.SetVideoCaptureInterval(ctx, db.SetVideoCaptureIntervalParams{VideoID: proCam, CaptureIntervalMinutes: m})
		if err != nil || n != 1 || stored(proCam) != m {
			t.Fatalf("SetVideoCaptureInterval(%d) = %d, %v; stored %d", m, n, err, stored(proCam))
		}
	}
	if n, err := q.SetVideoCaptureInterval(ctx, db.SetVideoCaptureIntervalParams{VideoID: -1, CaptureIntervalMinutes: 1}); err != nil || n != 0 {
		t.Errorf("SetVideoCaptureInterval on an unknown camera = %d, %v", n, err)
	}
	for _, m := range []int{0, 2, 10, 30, 60, -1} {
		refused("an interval that is not 1, 5 or 15", `UPDATE videos SET capture_interval_minutes = $2 WHERE video_id = $1`, proCam, m)
		sp, _ := tx.Begin(ctx)
		if _, err := db.New(sp).SetVideoCaptureInterval(ctx, db.SetVideoCaptureIntervalParams{VideoID: proCam, CaptureIntervalMinutes: int16(m)}); err == nil {
			t.Errorf("SetVideoCaptureInterval accepted %d", m)
		}
		_ = sp.Rollback(ctx)
	}
	refused("NULL", `UPDATE videos SET capture_interval_minutes = NULL WHERE video_id = $1`, proCam)
	refused("a bad interval on insert", `INSERT INTO videos (title, src, state_id, capture_interval_minutes) VALUES ('Bad', 'x', $1, 2)`, state)

	// The database stores what it is told: whether the plan allows it is the
	// API's gate. A camera with no account, and one whose account has no
	// plan, can hold 1; the job reads the plan beside it and captures at 15.
	for id, m := range map[int32]int16{proCam: 1, noPlan: 1, public: 5, paused: 1} {
		if _, err := q.SetVideoCaptureInterval(ctx, db.SetVideoCaptureIntervalParams{VideoID: id, CaptureIntervalMinutes: m}); err != nil {
			t.Fatal(err)
		}
	}
	type source struct {
		account int32
		minutes int16
		plan    string
	}
	sources, err := q.ListArchiveSources(ctx)
	if err != nil {
		t.Fatalf("ListArchiveSources: %v", err)
	}
	seen := map[int32]source{}
	for _, s := range sources {
		src := source{minutes: s.CaptureIntervalMinutes, plan: s.AccountPlan.String}
		if s.AccountID != nil {
			src.account = *s.AccountID
		}
		if s.AccountPlan.Valid != (s.AccountPlan.String != "") {
			t.Errorf("camera %d: plan = %+v", s.VideoID, s.AccountPlan)
		}
		seen[s.VideoID] = src
	}
	for id, want := range map[int32]source{
		public: {0, 5, ""},
		proCam: {pro, 1, "pro"},
		noPlan: {none, 1, ""},
	} {
		if seen[id] != want {
			t.Errorf("archive source %d = %+v, want %+v", id, seen[id], want)
		}
	}
	if _, listed := seen[paused]; listed {
		t.Error("a paused camera is in the archive's source list")
	}

	// The v1 camera query carries the same two facts, for any status.
	for id, want := range map[int32]source{
		public: {0, 5, ""}, proCam: {pro, 1, "pro"}, noPlan: {none, 1, ""}, paused: {pro, 1, "pro"},
	} {
		rows, err := q.ListCamerasV1(ctx, db.ListCamerasV1Params{CameraID: &id, RowLimit: 1})
		if err != nil || len(rows) != 1 {
			t.Fatalf("ListCamerasV1(%d) = %d rows, %v", id, len(rows), err)
		}
		if r := rows[0]; r.CaptureIntervalMinutes != want.minutes || r.AccountPlan.String != want.plan || r.AccountPlan.Valid != (want.plan != "") {
			t.Errorf("v1 camera %d: interval %d, plan %+v; want %+v", id, r.CaptureIntervalMinutes, r.AccountPlan, want)
		}
	}
	// Losing the plan rewrites nothing on the camera.
	if _, err := tx.Exec(ctx, `UPDATE accounts SET plan = NULL WHERE account_id = $1`, pro); err != nil {
		t.Fatal(err)
	}
	rows, err := q.ListCamerasV1(ctx, db.ListCamerasV1Params{CameraID: &proCam, RowLimit: 1})
	if err != nil || len(rows) != 1 || rows[0].CaptureIntervalMinutes != 1 || rows[0].AccountPlan.Valid {
		t.Fatalf("after the plan was removed: %+v, %v", rows, err)
	}
	// Nor does deleting the account (ON DELETE SET NULL on the camera).
	if _, err := tx.Exec(ctx, `DELETE FROM accounts WHERE account_id = $1`, none); err != nil {
		t.Fatal(err)
	}
	if got := stored(noPlan); got != 1 {
		t.Errorf("after its account was deleted the camera stores %d", got)
	}

	// The schema runs on every boot: a second apply keeps what was stored
	// and leaves exactly one CHECK.
	if _, err := tx.Exec(ctx, Schema); err != nil {
		t.Fatalf("apply schema a second time: %v", err)
	}
	for id, want := range map[int32]int16{public: 5, proCam: 1, noPlan: 1, paused: 1} {
		if got := stored(id); got != want {
			t.Errorf("camera %d after the second apply stores %d, want %d", id, got, want)
		}
	}
	refused("a bad interval after the second apply", `UPDATE videos SET capture_interval_minutes = 3 WHERE video_id = $1`, proCam)
	var checks int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM pg_constraint WHERE conname = 'videos_capture_interval_check' AND connamespace = current_schema()::regnamespace`).Scan(&checks); err != nil || checks != 1 {
		t.Errorf("capture interval CHECK constraints = %d, %v; want exactly 1", checks, err)
	}
}
