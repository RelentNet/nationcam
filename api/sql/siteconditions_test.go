package sql

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// TestSiteConditionsQueries checks the two reads behind
// list-account-site-conditions (DAN-588) against a real database: the newest
// good sample of each source per location inside the window, never a gap row
// and never one filled in later, only for the locations asked about; and the
// alerts still in force.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestSiteConditionsQueries(t *testing.T) {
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

	now := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	ago := func(m int) time.Time { return now.Add(-time.Duration(m) * time.Minute) }
	obs := func(loc int, source, kind string, at time.Time, status string, backfilled bool, temp any) {
		reason := ""
		if status == "failed" {
			reason = "timeout"
		}
		exec(`INSERT INTO site_observations (sublocation_id, source, kind, observed_at, status, error, backfilled, temp_f)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, loc, source, kind, at, status, reason, backfilled, temp)
	}
	// Location ids need no row: the tables have no foreign key.
	const a, b, c = 910001, 910002, 910003
	obs(a, "open-meteo", "model", ago(40), "ok", false, 60.0)
	obs(a, "open-meteo", "model", ago(25), "ok", false, 64.5)
	obs(a, "open-meteo", "model", ago(10), "failed", false, nil)    // a gap is not a reading
	obs(a, "backfill:open-meteo", "model", ago(5), "ok", true, 1.0) // filled in later
	obs(a, "nws:KMSY", "observed", ago(50), "ok", false, 63.0)
	obs(a, "nws:KMSY", "observed", ago(200), "ok", false, 50.0)
	obs(b, "open-meteo", "model", ago(200), "ok", false, 70.0) // outside the window
	obs(c, "open-meteo", "model", ago(10), "ok", false, 99.0)  // not asked about
	exec(`INSERT INTO site_observations (sublocation_id, source, kind, observed_at, lightning_status, lightning_nearest_mi, strikes_10mi, strikes_30mi)
		VALUES ($1, 'goes-glm', 'observed', $2, 'caution', 18.5, 0, 4)`, a, ago(10))

	rows, err := q.ListLatestSiteObservations(ctx, db.ListLatestSiteObservationsParams{
		LocationIds: []int32{a, b}, Since: ago(90), Until: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]db.ListLatestSiteObservationsRow{}
	for _, r := range rows {
		if _, dup := got[r.Source]; dup || r.SublocationID != a {
			t.Errorf("unexpected row %+v", r)
		}
		got[r.Source] = r
	}
	if len(got) != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	if r := got["open-meteo"]; !r.ObservedAt.Equal(ago(25)) || r.TempF.Float32 != 64.5 || r.Kind != "model" {
		t.Errorf("model row = %+v", r)
	}
	if r := got["nws:KMSY"]; !r.ObservedAt.Equal(ago(50)) || r.TempF.Float32 != 63 {
		t.Errorf("station row = %+v", r)
	}
	if r := got["goes-glm"]; r.LightningStatus.String != "caution" || r.Strikes30mi == nil || *r.Strikes30mi != 4 || r.TempF.Valid {
		t.Errorf("lightning row = %+v", r)
	}
	// A row after "until" (a clock ahead of ours) is not the latest reading.
	if rows, _ := q.ListLatestSiteObservations(ctx, db.ListLatestSiteObservationsParams{LocationIds: []int32{a}, Since: ago(90), Until: ago(30)}); len(rows) != 2 {
		t.Errorf("until: %+v", rows)
	}
	if rows, err := q.ListLatestSiteObservations(ctx, db.ListLatestSiteObservationsParams{LocationIds: []int32{}, Since: ago(90), Until: now}); err != nil || len(rows) != 0 {
		t.Errorf("no locations: %v %+v", err, rows)
	}

	alert := func(loc int, id string, lastSeen time.Time, ends any) {
		exec(`INSERT INTO site_alerts (sublocation_id, alert_id, event, severity, ends, first_seen_at, last_seen_at)
			VALUES ($1, $2, 'Heat Advisory', 'Moderate', $3, $4, $4)`, loc, id, ends, lastSeen)
	}
	alert(a, "in-force", ago(5), now.Add(time.Hour))
	alert(a, "open-ended", ago(20), nil)
	alert(a, "ended", ago(5), ago(1))
	alert(a, "not-seen-lately", ago(120), now.Add(time.Hour))
	alert(c, "elsewhere", ago(5), nil)
	counts, err := q.CountSiteAlertsInForce(ctx, db.CountSiteAlertsInForceParams{LocationIds: []int32{a, b}, SeenSince: ago(35), At: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 1 || counts[0].SublocationID != a || counts[0].Alerts != 2 {
		t.Errorf("alerts in force = %+v", counts)
	}
}
