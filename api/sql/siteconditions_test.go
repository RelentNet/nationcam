package sql

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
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
	inForce := func(ids ...int32) map[int32]int32 {
		t.Helper()
		counts, err := q.CountSiteAlertsInForce(ctx, db.CountSiteAlertsInForceParams{LocationIds: ids, SeenSince: ago(35), CheckedSince: ago(35), At: now})
		if err != nil {
			t.Fatal(err)
		}
		out := map[int32]int32{}
		for _, r := range counts {
			out[r.SublocationID] = r.Alerts
		}
		return out
	}
	// Nothing says the alerts were ever fetched: no row for anyone, whatever
	// is in site_alerts and whatever else the recorder knows of the location.
	store := siteweather.PG{Q: q}
	if err := store.SetStation(ctx, a, "KMSY", 4, "America/Chicago"); err != nil {
		t.Fatal(err)
	}
	if got := inForce(a, b); len(got) != 0 {
		t.Errorf("alerts never fetched: %v, want no rows (unknown)", got)
	}
	// Fetched on the last pass: a has its two, b a known zero; c was fetched
	// too but is not asked about.
	for _, loc := range []int32{a, b, c} {
		if err := store.SetAlertsChecked(ctx, loc, ago(5)); err != nil {
			t.Fatal(err)
		}
	}
	if got := inForce(a, b); len(got) != 2 || got[a] != 2 || got[b] != 0 {
		t.Errorf("alerts in force = %v, want %d:2 and %d:0", got, a, b)
	}
	// An earlier time never moves the check back; a later one moves it on.
	if err := store.SetAlertsChecked(ctx, a, ago(50)); err != nil {
		t.Fatal(err)
	}
	var checked time.Time
	var station string
	if err := tx.QueryRow(ctx, `SELECT alerts_checked_at, nws_station_id FROM site_weather_meta WHERE sublocation_id = $1`, a).Scan(&checked, &station); err != nil {
		t.Fatal(err)
	}
	if !checked.Equal(ago(5)) || station != "KMSY" {
		t.Errorf("alerts_checked_at = %v station %q, want %v and the station kept", checked, station, ago(5))
	}
	// The last successful fetch is too long ago: unknown again, though the
	// alert rows are the same.
	exec(`UPDATE site_weather_meta SET alerts_checked_at = $2 WHERE sublocation_id = $1`, a, ago(36))
	if got := inForce(a, b); len(got) != 1 || got[b] != 0 {
		t.Errorf("a fetched 36 minutes ago: %v, want only %d:0", got, b)
	}
	// A check stamped after "at" (a clock ahead of ours) is not one.
	exec(`UPDATE site_weather_meta SET alerts_checked_at = $2 WHERE sublocation_id = $1`, b, now.Add(time.Minute))
	if got := inForce(a, b); len(got) != 0 {
		t.Errorf("a check from the future counted: %v", got)
	}
}

// TestCanViewACameraAt checks the rule that lets a caller read the site
// conditions of a public location through a camera that stands there: a
// token of the camera's account, or a member of it who may view that camera.
func TestCanViewACameraAt(t *testing.T) {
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
	state := one(`INSERT INTO states (name) VALUES ('Camera State') RETURNING state_id`)
	owner := one(`INSERT INTO accounts (name) VALUES ('Location owner') RETURNING account_id`)
	guest := one(`INSERT INTO accounts (name) VALUES ('Camera owner') RETURNING account_id`)
	stranger := one(`INSERT INTO accounts (name) VALUES ('Stranger') RETURNING account_id`)
	here := one(`INSERT INTO sublocations (name, state_id, account_id) VALUES ('Shared Pier', $1, $2) RETURNING sublocation_id`, state, owner)
	empty := one(`INSERT INTO sublocations (name, state_id) VALUES ('Empty Pier', $1) RETURNING sublocation_id`, state)
	video := func(title string, account *int32, loc int32) int32 {
		return one(`INSERT INTO videos (title, src, type, state_id, sublocation_id, account_id, status)
			VALUES ($1, 'https://example.com/a.m3u8', 'application/x-mpegURL', $2, $3, $4, 'active') RETURNING video_id`, title, state, loc, account)
	}
	picked := video("Guest one", &guest, here)
	video("Guest two", &guest, here)
	video("Nobody's", nil, here)
	for _, m := range [][3]any{{guest, "gina", "admin"}, {guest, "vic", "viewer"}, {stranger, "sam", "admin"}} {
		if _, err := tx.Exec(ctx, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1, $2, $3)`, m[0], m[1], m[2]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO account_members (account_id, user_id, role, all_cameras) VALUES ($1, 'rita', 'viewer', false), ($1, 'ron', 'viewer', false)`, guest); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO account_member_videos (account_id, user_id, video_id) VALUES ($1, 'rita', $2)`, guest, picked); err != nil {
		t.Fatal(err)
	}

	can := func(loc int32, token *int32, user string) bool {
		t.Helper()
		ok, err := q.CanViewACameraAt(ctx, db.CanViewACameraAtParams{LocationID: loc, TokenAccount: token, UserID: user})
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for who, want := range map[string]bool{
		"gina": true,  // an admin of the camera's account
		"vic":  true,  // a viewer of all its cameras
		"rita": true,  // a restricted viewer, a camera here was picked for her
		"ron":  false, // a restricted viewer with no pick here
		"sam":  false, // a member of an account with no camera here
		"zoe":  false, // no account at all
		"":     false, // nobody
	} {
		if got := can(here, nil, who); got != want {
			t.Errorf("user %q at the shared location: %v, want %v", who, got, want)
		}
		if can(empty, nil, who) {
			t.Errorf("user %q at a location with no camera: true", who)
		}
	}
	if !can(here, &guest, "") {
		t.Errorf("the camera account's token: false")
	}
	if can(here, &stranger, "") || can(here, &owner, "") || can(empty, &guest, "") {
		t.Errorf("a token with no camera at the location was let in")
	}
	// A camera with no account lets nobody in, a NULL token account included.
	if _, err := tx.Exec(ctx, `DELETE FROM videos WHERE account_id IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if can(here, nil, "gina") || can(here, &guest, "") || can(here, nil, "") {
		t.Errorf("a camera of no account let someone in")
	}
}
