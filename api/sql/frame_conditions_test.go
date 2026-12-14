package sql

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// TestFrameConditionsQueries checks the reads behind a frame's conditions
// (DAN-577 step 3) against a real database: a camera's placements in order;
// every stored sample of the given locations inside a span, gap rows and
// samples filled in later included, both ends inclusive, and no other
// location's; the alerts that could have been in force in a span; and
// whether a location has coordinates.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestFrameConditionsQueries(t *testing.T) {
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 10, h, m, 0, 0, time.UTC) }
	// Ids need no row: these tables have no foreign key.
	const a, b, cam = 920001, 920002, 930001

	// Placements, inserted out of order.
	exec(`INSERT INTO camera_placements (video_id, sublocation_id, from_at, to_at) VALUES ($1, $2, $3, NULL)`, cam, b, at(12, 0))
	exec(`INSERT INTO camera_placements (video_id, sublocation_id, from_at, to_at) VALUES ($1, $2, $3, $4)`, cam, a, at(6, 0), at(12, 0))
	exec(`INSERT INTO camera_placements (video_id, sublocation_id, from_at, to_at) VALUES ($1, $2, $3, NULL)`, cam+1, a, at(1, 0))
	stays, err := q.ListCameraPlacements(ctx, cam)
	if err != nil {
		t.Fatal(err)
	}
	if len(stays) != 2 || stays[0].SublocationID != a || !stays[0].ToAt.Valid || stays[1].SublocationID != b || stays[1].ToAt.Valid {
		t.Errorf("placements = %+v", stays)
	}
	if none, err := q.ListCameraPlacements(ctx, cam+2); err != nil || len(none) != 0 {
		t.Errorf("a camera never recorded: %v %v", none, err)
	}

	obs := func(loc int, source string, when time.Time, status string, backfilled bool, temp any) {
		reason := ""
		if status == "failed" {
			reason = "timeout"
		}
		exec(`INSERT INTO site_observations (sublocation_id, source, kind, observed_at, status, error, backfilled, temp_f, precip_in, precip_interval_s)
			VALUES ($1, $2, 'model', $3, $4, $5, $6, $7, 0.05, 900)`, loc, source, when, status, reason, backfilled, temp)
	}
	obs(a, "open-meteo", at(9, 59), "ok", false, 1.0) // just before the span
	obs(a, "open-meteo", at(10, 0), "ok", false, 60.0)
	obs(a, "open-meteo", at(10, 15), "failed", false, nil)
	obs(a, "backfill:open-meteo", at(10, 15), "ok", true, 61.0)
	obs(a, "nws:KMSY", at(10, 53), "ok", false, 59.0)
	obs(a, "open-meteo", at(11, 0), "ok", false, 62.0)
	obs(a, "open-meteo", at(11, 1), "ok", false, 2.0) // just after
	obs(b, "open-meteo", at(10, 30), "ok", false, 70.0)
	obs(b+1, "open-meteo", at(10, 30), "ok", false, 99.0) // not asked about

	rows, err := q.ListSiteObservationsBetween(ctx, db.ListSiteObservationsBetweenParams{
		LocationIds: []int32{a, b}, Since: at(10, 0), Until: at(11, 0)})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows {
		got = append(got, r.Source+"@"+r.ObservedAt.UTC().Format("15:04")+"/"+r.Status)
		if r.SublocationID != a && r.SublocationID != b {
			t.Errorf("another location's sample: %+v", r)
		}
		if r.Status == "failed" && (r.TempF.Valid || r.Error != "timeout") {
			t.Errorf("gap row = %+v", r)
		}
		if r.Source == "backfill:open-meteo" && !r.Backfilled {
			t.Errorf("backfilled flag lost: %+v", r)
		}
		if r.Status == "ok" && (r.PrecipIntervalS == nil || *r.PrecipIntervalS != 900) {
			t.Errorf("precip interval = %v", r.PrecipIntervalS)
		}
	}
	want := []string{"open-meteo@10:00/ok", "backfill:open-meteo@10:15/ok", "open-meteo@10:15/failed", "nws:KMSY@10:53/ok", "open-meteo@11:00/ok", "open-meteo@10:30/ok"}
	if len(got) != len(want) {
		t.Fatalf("samples = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sample %d = %s, want %s (all: %v)", i, got[i], want[i], got)
		}
	}

	alert := func(loc int, id string, onset any, first, last time.Time) {
		exec(`INSERT INTO site_alerts (sublocation_id, alert_id, event, severity, onset, ends, first_seen_at, last_seen_at)
			VALUES ($1, $2, 'Flood Advisory', 'Minor', $3, NULL, $4, $5)`, loc, id, onset, first, last)
	}
	alert(a, "over-before", nil, at(6, 0), at(9, 30))          // last seen before the span
	alert(a, "during", nil, at(9, 0), at(10, 30))              // seen into the span
	alert(a, "onset-first", at(10, 40), at(11, 30), at(12, 0)) // first seen after the span, in force from its onset
	alert(a, "later", nil, at(11, 30), at(12, 0))              // begins after the span
	alert(b+1, "elsewhere", nil, at(9, 0), at(12, 0))
	alerts, err := q.ListSiteAlertsBetween(ctx, db.ListSiteAlertsBetweenParams{
		LocationIds: []int32{a, b}, Until: at(11, 0), SeenSince: at(10, 0)})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, r := range alerts {
		ids[r.AlertID] = true
	}
	if len(alerts) != 2 || !ids["during"] || !ids["onset-first"] {
		t.Errorf("alerts = %+v", alerts)
	}

	// Coordinates.
	var state int32
	if err := tx.QueryRow(ctx, `INSERT INTO states (name) VALUES ('Frame Conditions Test') RETURNING state_id`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	var with, without int32
	if err := tx.QueryRow(ctx, `INSERT INTO sublocations (name, state_id, lat, lng) VALUES ('fc with', $1, 29.9, -90.1) RETURNING sublocation_id`, state).Scan(&with); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO sublocations (name, state_id, lat) VALUES ('fc without', $1, 29.9) RETURNING sublocation_id`, state).Scan(&without); err != nil {
		t.Fatal(err)
	}
	if has, err := q.SublocationHasCoordinates(ctx, with); err != nil || !has {
		t.Errorf("with coordinates: %v %v", has, err)
	}
	if has, err := q.SublocationHasCoordinates(ctx, without); err != nil || has {
		t.Errorf("with a latitude only: %v %v", has, err)
	}
	if _, err := q.SublocationHasCoordinates(ctx, 99999999); err != pgx.ErrNoRows {
		t.Errorf("no such location: %v", err)
	}
}
