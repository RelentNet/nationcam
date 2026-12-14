package sql

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// TestWeatherDayReviewQueries checks the queries the weather-day review
// fixes added (DAN-577) against a real database: ListChangedSiteDays (a day
// with no summary, a row or an alert stored after the summary, nothing
// else, the midnight sample on the day before, each location's own zone),
// the rain coverage columns through PG.WriteDay and back, and
// ViewableCameraAccountAt (the caller's own camera account at a location).
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that
// is rolled back; now() is the transaction's start, so rows written "later"
// carry an explicit recorded_at after it.
func TestWeatherDayReviewQueries(t *testing.T) {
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
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT now()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	chicago, _ := time.LoadLocation("America/Chicago")
	denver, _ := time.LoadLocation("America/Denver")
	const here, there = 940001, 940002
	obs := func(loc int, at, recorded time.Time, rain any) {
		t.Helper()
		exec(`INSERT INTO site_observations (sublocation_id, source, kind, observed_at, recorded_at, status, temp_f, precip_in, precip_interval_s)
			VALUES ($1, 'open-meteo', 'model', $2, $3, 'ok', 50, $4, 900)`, loc, at, recorded, rain)
	}
	d1, _, _ := siteweather.DayBounds("2026-07-01", chicago)
	d2, d2end, _ := siteweather.DayBounds("2026-07-02", chicago)
	d3, _, _ := siteweather.DayBounds("2026-07-03", chicago)
	earlier := now.Add(-time.Hour)
	for i := 1; i <= 96; i++ {
		obs(here, d1.Add(time.Duration(i)*15*time.Minute), earlier, 0.0)
		obs(here, d2.Add(time.Duration(i)*15*time.Minute), earlier, 0.0)
	}
	// Denver: the same instant is another local day near midnight.
	dv, _, _ := siteweather.DayBounds("2026-07-01", denver)
	obs(there, dv.Add(23*time.Hour+30*time.Minute), earlier, nil)

	changed := func() map[string]bool {
		t.Helper()
		rows, err := q.ListChangedSiteDays(ctx, db.ListChangedSiteDaysParams{
			LocationIds: []int32{here, there}, Timezones: []string{"America/Chicago", "America/Denver"}, Since: d1.Add(-48 * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, r := range rows {
			out[r.Day.Time.Format("2006-01-02")+"@"+map[int32]string{here: "here", there: "there"}[r.SublocationID]] = true
		}
		return out
	}
	// Nothing closed yet: every day with rows.
	if got := changed(); len(got) != 3 || !got["2026-07-01@here"] || !got["2026-07-02@here"] || !got["2026-07-01@there"] {
		t.Fatalf("before any close: %v", got)
	}

	// Close both Chicago days; 07-02 with 3 of 24 hours of rain coverage on
	// a station row too, which reads back.
	pg := siteweather.PG{Q: q, DB: tx}
	for _, day := range []string{"2026-07-01", "2026-07-02"} {
		rows, alerts, err := siteweather.Stored(ctx, q, here, d1, d3)
		if err != nil {
			t.Fatal(err)
		}
		d := siteweather.Summarise(rows, alerts, day, chicago)
		if day == "2026-07-02" {
			d.Sources = append(d.Sources, siteweather.DaySource{Source: "nws:KMSY", Kind: "observed", Samples: 24, ExpectedSamples: 24, RainSamples: 3, RainExpected: 24})
		}
		if err := pg.WriteDay(ctx, here, d); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := q.ListSiteDays(ctx, db.ListSiteDaysParams{LocationID: here, FromDay: pgDate("2026-07-02"), ToDay: pgDate("2026-07-02")})
	if err != nil {
		t.Fatal(err)
	}
	var sawStation, sawModel bool
	for _, r := range stored {
		row := siteweather.DayRowOf(r)
		switch row.Source {
		case "nws:KMSY":
			sawStation = row.RainSamples == 3 && row.RainExpected == 24
		case "open-meteo":
			sawModel = row.RainSamples == 96 && row.RainExpected == 96
		}
	}
	if !sawStation || !sawModel {
		t.Errorf("rain coverage did not round trip: %+v", stored)
	}
	if got := changed(); len(got) != 1 || !got["2026-07-01@there"] {
		t.Fatalf("after closing Chicago's two days: %v", got)
	}

	// A reading filled in later for 07-01: that day has changed.
	obs(here, d1.Add(10*time.Hour+7*time.Minute), now.Add(time.Minute), 0.2)
	if got := changed(); len(got) != 2 || !got["2026-07-01@here"] || !got["2026-07-01@there"] {
		t.Errorf("after a late row on 07-01: %v", got)
	}
	// A station's report at local midnight of 07-03 is 07-02's last.
	exec(`INSERT INTO site_observations (sublocation_id, source, kind, observed_at, recorded_at, status, temp_f)
		VALUES ($1, 'nws:KMSY', 'observed', $2, $3, 'ok', 50)`, here, d2end, now.Add(time.Minute))
	if got := changed(); !got["2026-07-02@here"] || got["2026-07-03@here"] {
		t.Errorf("the midnight sample: %v", got)
	}
	// An alert first seen after 07-02 was closed, in force on it from its
	// onset: 07-02 has changed (07-03 has no summary either).
	exec(`DELETE FROM site_observations WHERE sublocation_id = $1 AND source = 'nws:KMSY'`, here)
	if got := changed(); got["2026-07-02@here"] {
		t.Fatalf("07-02 changed with nothing new: %v", got)
	}
	exec(`INSERT INTO site_alerts (sublocation_id, source, alert_id, event, severity, headline, onset, first_seen_at, last_seen_at)
		VALUES ($1, 'nws', 'late', 'Flood Warning', 'Severe', '', $2, $3, $3)`, here, d2.Add(20*time.Hour), now.Add(time.Minute))
	if got := changed(); !got["2026-07-02@here"] {
		t.Errorf("an alert first seen after the close: %v", got)
	}

	// ViewableCameraAccountAt: the lowest account through which a signed-in
	// caller may view a camera at the location; 0 for none.
	one := func(sql string, args ...any) int32 {
		t.Helper()
		var id int32
		if err := tx.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return id
	}
	state := one(`INSERT INTO states (name) VALUES ('Rules State') RETURNING state_id`)
	owner := one(`INSERT INTO accounts (name) VALUES ('Location owner') RETURNING account_id`)
	guest := one(`INSERT INTO accounts (name) VALUES ('Camera owner') RETURNING account_id`)
	pier := one(`INSERT INTO sublocations (name, state_id, account_id) VALUES ('Rules Pier', $1, $2) RETURNING sublocation_id`, state, owner)
	video := one(`INSERT INTO videos (title, src, type, state_id, sublocation_id, account_id, status)
		VALUES ('Guest cam', 'https://example.com/a.m3u8', 'application/x-mpegURL', $1, $2, $3, 'active') RETURNING video_id`, state, pier, guest)
	exec(`INSERT INTO account_members (account_id, user_id, role) VALUES ($1, 'gina', 'admin'), ($2, 'olly', 'admin')`, guest, owner)
	exec(`INSERT INTO account_members (account_id, user_id, role, all_cameras) VALUES ($1, 'rita', 'viewer', false), ($1, 'ron', 'viewer', false)`, guest)
	exec(`INSERT INTO account_member_videos (account_id, user_id, video_id) VALUES ($1, 'rita', $2)`, guest, video)
	for user, want := range map[string]int32{"gina": guest, "rita": guest, "ron": 0, "olly": 0, "zoe": 0} {
		got, err := q.ViewableCameraAccountAt(ctx, db.ViewableCameraAccountAtParams{UserID: user, LocationID: pier})
		if err != nil || got != want {
			t.Errorf("%s: %d (%v), want %d", user, got, err, want)
		}
	}
}

func pgDate(day string) pgtype.Date {
	y, m, d, _ := siteweather.ParseDay(day)
	return pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}
}
