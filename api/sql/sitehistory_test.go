package sql

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// TestSiteHistoryQueries checks the reads and the one write behind the
// history and weather-day operations (DAN-577 step 4) against a real
// database: the observation page (open start, closed end, gap rows
// included, keyset paging, the source filter), the alert history page, a
// closed day written through PG.WriteDay that is never made poorer and
// reads back as what Summarise answered, and the account's rules column.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that
// is rolled back.
func TestSiteHistoryQueries(t *testing.T) {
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

	tz, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	const loc, other = 920001, 920002
	// 2026-11-01 is the day the clocks go back in Chicago: 25 hours.
	dayFrom, dayTo, _ := siteweather.DayBounds("2026-11-01", tz)
	obs := func(l int, source, kind string, at time.Time, status string, precip, gust any) {
		t.Helper()
		reason := ""
		if status == "failed" {
			reason = "timeout"
		}
		exec(`INSERT INTO site_observations (sublocation_id, source, kind, observed_at, status, error, temp_f, precip_in, precip_interval_s, gust_mph)
			VALUES ($1, $2, $3, $4, $5, $6, CASE WHEN $5 = 'ok' THEN 50 END, $7, CASE WHEN $5 = 'ok' THEN 900 END, $8)`,
			l, source, kind, at, status, reason, precip, gust)
	}
	// Every quarter hour of the 25-hour day, the one at its start (which
	// closes the day before) and one past its end.
	n := 0
	for at := dayFrom; !at.After(dayTo.Add(15 * time.Minute)); at = at.Add(15 * time.Minute) {
		switch {
		case n == 10:
			obs(loc, "open-meteo", "model", at, "failed", nil, nil)
		case n == 20 || n == 21:
			obs(loc, "open-meteo", "model", at, "ok", 0.05, 34.0)
		default:
			obs(loc, "open-meteo", "model", at, "ok", 0.0, 12.0)
		}
		n++
	}
	obs(loc, "nws:KMSY", "observed", dayFrom.Add(time.Hour), "ok", nil, 20.0)
	obs(other, "open-meteo", "model", dayFrom.Add(time.Hour), "ok", 3.0, 90.0)

	// ── The observation page ──
	page := func(arg db.ListSiteObservationsPageParams) []db.ListSiteObservationsPageRow {
		t.Helper()
		rows, err := q.ListSiteObservationsPage(ctx, arg)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	all := page(db.ListSiteObservationsPageParams{LocationID: loc, Since: dayFrom, Until: dayTo, RowLimit: 1000})
	if len(all) != 101 { // 100 quarter hours of the model, one station sample
		t.Fatalf("a 25-hour day returned %d rows, want 101", len(all))
	}
	if !all[0].ObservedAt.After(dayFrom) || all[len(all)-1].ObservedAt.After(dayTo) {
		t.Errorf("the span is not (from, to]: %v .. %v", all[0].ObservedAt, all[len(all)-1].ObservedAt)
	}
	gaps := 0
	for _, r := range all {
		if r.SublocationID != loc {
			t.Fatalf("another location's row: %+v", r)
		}
		if r.Status == "failed" {
			gaps++
		}
	}
	if gaps != 1 {
		t.Errorf("gap rows = %d, want 1", gaps)
	}
	// Keyset pages of 7 walk the same rows once, in the same order.
	var walked []db.ListSiteObservationsPageRow
	arg := db.ListSiteObservationsPageParams{LocationID: loc, Since: dayFrom, Until: dayTo, RowLimit: 7}
	for i := 0; i < 100; i++ {
		rows := page(arg)
		walked = append(walked, rows...)
		if len(rows) < 7 {
			break
		}
		last := rows[len(rows)-1]
		arg.AfterAt, arg.AfterSource = pgtype.Timestamptz{Time: last.ObservedAt, Valid: true}, last.Source
	}
	if len(walked) != len(all) {
		t.Fatalf("paging walked %d rows, want %d", len(walked), len(all))
	}
	for i := range all {
		if !walked[i].ObservedAt.Equal(all[i].ObservedAt) || walked[i].Source != all[i].Source {
			t.Fatalf("paging row %d differs", i)
		}
	}
	if rows := page(db.ListSiteObservationsPageParams{LocationID: loc, Since: dayFrom, Until: dayTo, RowLimit: 1000,
		Source: pgtype.Text{String: "nws:KMSY", Valid: true}}); len(rows) != 1 || rows[0].Source != "nws:KMSY" {
		t.Errorf("source filter = %d rows", len(rows))
	}

	// ── The alert history page ──
	alert := func(id string, first, last time.Time, onset any) {
		exec(`INSERT INTO site_alerts (sublocation_id, alert_id, event, severity, onset, first_seen_at, last_seen_at)
			VALUES ($1, $2, 'Severe Thunderstorm Warning', 'Severe', $3, $4, $5)`, loc, id, onset, first, last)
	}
	base := dayFrom.Add(6 * time.Hour)
	alert("a1", base, base.Add(time.Hour), nil)
	alert("a2", base.Add(2*time.Hour), base.Add(3*time.Hour), nil)
	alert("a3", base.Add(2*time.Hour), base.Add(2*time.Hour), nil)       // same first_seen as a2: the id breaks the tie
	alert("old", base.Add(-72*time.Hour), base.Add(-71*time.Hour), nil)  // ended before the span
	alert("future", base.Add(48*time.Hour), base.Add(49*time.Hour), nil) // begins after the span
	// First seen after the span ends, but its onset was inside it.
	alert("early", base.Add(30*time.Hour), base.Add(31*time.Hour), base.Add(4*time.Hour))
	exec(`INSERT INTO site_alerts (sublocation_id, alert_id, event, severity, first_seen_at, last_seen_at) VALUES ($1, 'x', 'Flood Watch', 'Severe', $2, $2)`, other, base)

	hist := func(arg db.ListSiteAlertHistoryParams) []db.SiteAlert {
		t.Helper()
		rows, err := q.ListSiteAlertHistory(ctx, arg)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	got := hist(db.ListSiteAlertHistoryParams{LocationID: loc, Since: dayFrom, Until: dayTo, RowLimit: 50})
	ids := []string{}
	for _, r := range got {
		ids = append(ids, r.AlertID)
	}
	// "early" was first seen after the day, but its onset was inside it, so it
	// had begun; it sorts by when it was first seen.
	if want := []string{"early", "a3", "a2", "a1"}; len(ids) != 4 || ids[0] != want[0] || ids[1] != want[1] || ids[2] != want[2] || ids[3] != want[3] {
		t.Errorf("alert history = %v, want %v (newest first, the id breaking a tie)", ids, want)
	}
	// The onset counts as having begun: a span that ends before it was first
	// seen still lists an alert whose onset falls inside.
	wide := hist(db.ListSiteAlertHistoryParams{LocationID: loc, Since: base.Add(3*time.Hour + time.Minute), Until: base.Add(5 * time.Hour), RowLimit: 50})
	if len(wide) != 1 || wide[0].AlertID != "early" {
		t.Errorf("onset inside the span: %+v", wide)
	}
	p1 := hist(db.ListSiteAlertHistoryParams{LocationID: loc, Since: dayFrom, Until: dayTo, RowLimit: 2})
	p2 := hist(db.ListSiteAlertHistoryParams{LocationID: loc, Since: dayFrom, Until: dayTo, RowLimit: 2,
		BeforeSeen: pgtype.Timestamptz{Time: p1[1].FirstSeenAt, Valid: true}, BeforeID: p1[1].AlertID})
	if len(p1) != 2 || len(p2) != 2 || p1[1].AlertID != "a3" || p2[0].AlertID != "a2" || p2[1].AlertID != "a1" {
		t.Errorf("alert paging: %v then %v", p1, p2)
	}

	// ── A closed day ──
	readings, spans, err := siteweather.Stored(ctx, q, loc, dayFrom, dayTo)
	if err != nil {
		t.Fatal(err)
	}
	day := siteweather.Summarise(readings, spans, "2026-11-01", tz)
	model := day.Primary()
	if model == nil || model.Source != "open-meteo" || model.ExpectedSamples != 100 || model.Samples != 99 {
		t.Fatalf("summary of the 25-hour day = %+v", model)
	}
	if model.RainIn == nil || *model.RainIn != 0.1 || model.RainHours == nil || *model.RainHours != 0.5 || *model.MaxGustMph != 34 {
		t.Errorf("figures = rain %v in over %v h, gust %v", deref(model.RainIn), deref(model.RainHours), deref(model.MaxGustMph))
	}
	if len(day.Alerts) != 1 {
		t.Errorf("alerts of the day = %+v", day.Alerts)
	}
	pg := siteweather.PG{Q: q, DB: tx}
	if err := pg.WriteDay(ctx, loc, day); err != nil {
		t.Fatal(err)
	}
	if err := pg.WriteDay(ctx, loc, day); err != nil { // the same day again: nothing changes
		t.Fatal(err)
	}
	readDay := func() siteweather.Day {
		t.Helper()
		rows, err := q.ListSiteDays(ctx, db.ListSiteDaysParams{LocationID: loc,
			FromDay: pgtype.Date{Time: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Valid: true},
			ToDay:   pgtype.Date{Time: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Valid: true}})
		if err != nil {
			t.Fatal(err)
		}
		var dr []siteweather.DayRow
		for _, r := range rows {
			dr = append(dr, siteweather.DayRowOf(r))
		}
		return siteweather.DayOfRows("2026-11-01", tz, dr)
	}
	back := readDay()
	if len(back.Sources) != len(day.Sources) {
		t.Fatalf("read back %d sources, wrote %d", len(back.Sources), len(day.Sources))
	}
	for i := range day.Sources {
		w, g := day.Sources[i], back.Sources[i]
		if w.Source != g.Source || w.Samples != g.Samples || w.ExpectedSamples != g.ExpectedSamples ||
			deref(w.RainIn) != deref(g.RainIn) || deref(w.MaxGustMph) != deref(g.MaxGustMph) || deref(w.MinTempF) != deref(g.MinTempF) {
			t.Errorf("source %d: wrote %+v, read %+v", i, w, g)
		}
	}
	if len(back.Alerts) != 1 || back.Alerts[0].Event != "Severe Thunderstorm Warning" {
		t.Errorf("alerts read back = %+v", back.Alerts)
	}
	// A pass that saw fewer samples never makes the closed day poorer.
	poorer := siteweather.Summarise(readings[:40], spans, "2026-11-01", tz)
	if err := pg.WriteDay(ctx, loc, poorer); err != nil {
		t.Fatal(err)
	}
	if p := readDay().Primary(); p == nil || p.Samples != 99 {
		t.Errorf("a poorer pass replaced the closed day: %+v", p)
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM site_days WHERE sublocation_id = $1`, loc).Scan(&count); err != nil || count != 2 {
		t.Errorf("site_days rows = %d (%v), want 2 (the model and the station)", count, err)
	}

	// ── The account's rules ──
	var account int32
	if err := tx.QueryRow(ctx, `INSERT INTO accounts (name, created_by) VALUES ('Rules test', 'test') RETURNING account_id`).Scan(&account); err != nil {
		t.Fatal(err)
	}
	if raw, err := q.GetAccountWeatherDayRules(ctx, account); err != nil || raw != nil {
		t.Errorf("a new account's rules = %s (%v), want NULL", raw, err)
	}
	if n, err := q.SetAccountWeatherDayRules(ctx, db.SetAccountWeatherDayRulesParams{AccountID: account, Rules: json.RawMessage(`{"rain_in":0.25}`)}); err != nil || n != 1 {
		t.Fatalf("set: %d %v", n, err)
	}
	if raw, _ := q.GetAccountWeatherDayRules(ctx, account); string(raw) != `{"rain_in": 0.25}` {
		t.Errorf("rules read back = %s", raw)
	}
	if n, _ := q.SetAccountWeatherDayRules(ctx, db.SetAccountWeatherDayRulesParams{AccountID: account, Rules: nil}); n != 1 {
		t.Errorf("clearing the rules changed %d rows", n)
	}
	if raw, _ := q.GetAccountWeatherDayRules(ctx, account); raw != nil {
		t.Errorf("cleared rules = %s, want NULL", raw)
	}
	if n, _ := q.SetAccountWeatherDayRules(ctx, db.SetAccountWeatherDayRulesParams{AccountID: 0, Rules: nil}); n != 0 {
		t.Errorf("no such account: %d rows", n)
	}
	if _, err := q.GetAccountWeatherDayRules(ctx, 0); err != pgx.ErrNoRows {
		t.Errorf("no such account: %v, want no rows", err)
	}

	// Nothing here deleted a sample.
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM site_observations WHERE sublocation_id IN ($1, $2)`, loc, other).Scan(&count); err != nil || count != 104 {
		t.Errorf("site_observations rows = %d (%v), want 104", count, err)
	}
}

func deref(v *float64) float64 {
	if v == nil {
		return -1
	}
	return *v
}
