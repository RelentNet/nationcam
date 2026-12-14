package sql

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
	"github.com/jackc/pgx/v5"
)

// TestWeatherRecording checks what DAN-587 added to the schema and the
// queries against a real database: the schema applies twice and leaves what
// was stored alone; the CHECKs hold; the recorder's site list never returns
// the location of a camera with no account or of an account with no plan;
// what the recorder stores about a location never touches the location's own
// row; a stored value is never changed (a reading replaces a gap row, NULLs
// are filled, nothing else); alerts keep their first sighting; placements
// have one open row per camera; and deleting the location, the camera and
// the account removes nothing of the record.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestWeatherRecording(t *testing.T) {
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
	store := siteweather.PG{Q: q, DB: tx}

	one := func(sql string, args ...any) int32 {
		t.Helper()
		var id int32
		if err := tx.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return id
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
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

	// ── Who the recorder may record ──────────────────────────────────
	state := one(`INSERT INTO states (name) VALUES ('Weather State') RETURNING state_id`)
	account := func(name string, plan *string, status string) int32 {
		return one(`INSERT INTO accounts (name, created_by, plan, billing_status, billing_source, hold_ends_at)
			VALUES ($1, 'staff', $2, $3, CASE WHEN $3 IN ('exempt', 'unpaid') THEN NULL ELSE 'invoice' END,
			        CASE WHEN $3 = 'frozen' THEN now() + interval '90 days' END) RETURNING account_id`, name, plan, status)
	}
	pro, essential, blank := "pro", "essential", ""
	paying := account("Paying Co", &pro, "active")
	frozen := account("Frozen Co", &essential, "frozen")
	noPlan := account("No Plan Co", nil, "exempt")
	blankPlan := account("Blank Plan Co", nil, "exempt")
	// A plan stored as '' (where the CHECK allows it at all) reads as no plan.
	exec(`SAVEPOINT blank`)
	if _, err := tx.Exec(ctx, `UPDATE accounts SET plan = $2 WHERE account_id = $1`, blankPlan, blank); err != nil {
		exec(`ROLLBACK TO SAVEPOINT blank`)
	}
	personal := one(`INSERT INTO accounts (name, created_by, personal_owner_id) VALUES ('Personal', 'user-1', 'user-1') RETURNING account_id`)

	place := func(name string, lat, lng *float64) int32 {
		return one(`INSERT INTO sublocations (name, state_id, lat, lng) VALUES ($1, $2, $3, $4) RETURNING sublocation_id`, name, state, lat, lng)
	}
	lat, lng := 29.95, -90.07
	site := place("Paying site", &lat, &lng)
	bare := place("Paying, no coordinates", nil, nil)
	publicSite := place("NationCam's own", &lat, &lng)
	freeSite := place("Free personal", &lat, &lng)
	noPlanSite := place("No plan", &lat, &lng)
	blankSite := place("Blank plan", &lat, &lng)
	frozenSite := place("Frozen", &lat, &lng)
	idleSite := place("Paying, no live camera", &lat, &lng)
	cam := func(title string, location *int32, account *int32, status string) int32 {
		return one(`INSERT INTO videos (title, src, state_id, sublocation_id, account_id, status) VALUES ($1, 'x', $2, $3, $4, $5) RETURNING video_id`,
			title, state, location, account, status)
	}
	active := cam("Active", &site, &paying, "active")
	paused := cam("Paused", &site, &paying, "paused")
	cam("Pending", &site, &paying, "pending")
	cam("Rejected", &site, &paying, "rejected")
	cam("Switched off", &site, &paying, "inactive")
	cam("Someone else's public camera here", &site, nil, "active")
	bareCam := cam("No coordinates", &bare, &paying, "active")
	cam("Public", &publicSite, nil, "active")
	cam("Free", &freeSite, &personal, "active")
	cam("No plan", &noPlanSite, &noPlan, "active")
	cam("Blank plan", &blankSite, &blankPlan, "active")
	frozenCam := cam("Frozen", &frozenSite, &frozen, "paused")
	cam("Pending only", &idleSite, &paying, "pending")
	cam("No location", nil, &paying, "active")

	rows, err := q.ListRecorderSites(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int32]db.ListRecorderSitesRow{}
	for _, r := range rows {
		if r.AccountID == nil || !r.AccountPlan.Valid || r.AccountPlan.String == "" {
			t.Errorf("the site list returned a camera with no account or no plan: %+v", r)
		}
		got[r.VideoID] = r
	}
	// The frozen account's camera is returned (it has a plan); leaving it
	// out is plans.Resolve's decision, made by recorderSitesAt.
	if len(got) != 4 || got[active].SublocationID != site || got[paused].SublocationID != site ||
		got[bareCam].SublocationID != bare || got[frozenCam].BillingStatus != "frozen" {
		t.Fatalf("site list = %+v", rows)
	}
	if r := got[active]; !r.Lat.Valid || r.Lat.Float64 != lat || r.Timezone.Valid || r.NwsStationID.Valid || r.NwsStationMi.Valid ||
		*r.AccountID != paying || r.AccountPlan.String != "pro" || r.BillingStatus != "active" || r.LocationAccountID != nil {
		t.Errorf("active camera's row = %+v", r)
	}
	if r := got[bareCam]; r.Lat.Valid || r.Lng.Valid {
		t.Errorf("a location with no coordinates reads %+v", r)
	}
	if rows[0].SublocationID > rows[len(rows)-1].SublocationID {
		t.Error("the site list is not ordered by location")
	}

	// ── The station and the timezone: beside the location, never on it ─
	// A location's own row is not the recorder's to write: updated_at, which
	// public responses carry, must not move.
	exec(`UPDATE sublocations SET account_id = $2 WHERE sublocation_id = $1`, bare, paying)
	exec(`ALTER TABLE sublocations DISABLE TRIGGER trg_sublocations_updated`)
	exec(`UPDATE sublocations SET updated_at = '2020-01-02 03:04:05+00'`)
	exec(`ALTER TABLE sublocations ENABLE TRIGGER trg_sublocations_updated`)
	locations := func() string {
		t.Helper()
		var all string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(string_agg(md5(s::text), ',' ORDER BY sublocation_id), '') FROM sublocations s`).Scan(&all); err != nil {
			t.Fatal(err)
		}
		return all
	}
	untouched := locations()
	if err := store.SetStation(ctx, site, "KNEW", 7.4, "America/Chicago"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStation(ctx, site, "KMSY", 11.2, ""); err != nil { // no timezone given: the stored one stays
		t.Fatal(err)
	}
	if err := store.SetTimezone(ctx, site, "America/Denver"); err != nil { // already has one: unchanged
		t.Fatal(err)
	}
	if err := store.SetTimezone(ctx, bare, "America/New_York"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStation(ctx, bare, "KJFK", 3, ""); err != nil { // a station after a timezone keeps the timezone
		t.Fatal(err)
	}
	var station, zone, bareZone string
	var miles float32
	var lookedUp *time.Time
	if err := tx.QueryRow(ctx, `SELECT nws_station_id, nws_station_mi, timezone, looked_up_at FROM site_weather_meta WHERE sublocation_id = $1`, site).Scan(&station, &miles, &zone, &lookedUp); err != nil {
		t.Fatal(err)
	}
	_ = tx.QueryRow(ctx, `SELECT timezone FROM site_weather_meta WHERE sublocation_id = $1`, bare).Scan(&bareZone)
	if station != "KMSY" || miles < 11.1 || miles > 11.3 || zone != "America/Chicago" || bareZone != "America/New_York" || lookedUp == nil {
		t.Errorf("stored station %q %.1f mi zone %q looked up %v; bare zone %q", station, miles, zone, lookedUp, bareZone)
	}
	// What was stored comes back with the site list, with the location's own account.
	rows, err = q.ListRecorderSites(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		switch r.VideoID {
		case active:
			if r.NwsStationID.String != "KMSY" || r.Timezone.String != "America/Chicago" || !r.NwsStationMi.Valid || r.LocationAccountID != nil {
				t.Errorf("site list after the lookup = %+v", r)
			}
		case bareCam:
			if r.LocationAccountID == nil || *r.LocationAccountID != paying || r.Timezone.String != "America/New_York" {
				t.Errorf("a location with its own account reads %+v", r)
			}
		}
	}

	// ── Samples: written once ────────────────────────────────────────
	at := time.Date(2026, 12, 14, 3, 15, 0, 0, time.UTC)
	f := func(v float64) *float64 { return &v }
	code, interval := int16(61), int32(900)
	reading := siteweather.Reading{
		LocationID: site, AccountID: &paying, Source: siteweather.SourceOpenMeteo, Kind: siteweather.KindModel,
		ObservedAt: at, Status: siteweather.StatusOK, Lat: f(lat), Lng: f(lng),
		TempF: f(60.9), GustMph: f(21.3), PrecipIn: f(0.024), PrecipIntervalS: &interval, WeatherCode: &code,
	}
	if ok, err := store.InsertObservation(ctx, reading); err != nil || !ok {
		t.Fatalf("first insert = %v, %v", ok, err)
	}
	// A second server offers the same sample, with different values, and a
	// gap row for the same moment: neither changes what is stored.
	other := reading
	other.TempF = f(99)
	if ok, err := store.InsertObservation(ctx, other); err != nil || ok {
		t.Errorf("second insert of the same sample = %v, %v; want nothing written", ok, err)
	}
	gap := siteweather.Gap(siteweather.Site{LocationID: site, AccountID: &paying}, siteweather.SourceOpenMeteo, siteweather.KindModel, at, siteweather.ReasonTimeout)
	if ok, err := store.InsertObservation(ctx, gap); err != nil || ok {
		t.Errorf("a gap row over a stored sample = %v, %v; want nothing written", ok, err)
	}
	var temp float32
	var status, source string
	var n int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*), MAX(temp_f), MAX(status) FROM site_observations WHERE sublocation_id = $1 AND source = 'open-meteo'`, site).Scan(&n, &temp, &status); err != nil {
		t.Fatal(err)
	}
	if n != 1 || temp < 60.8 || temp > 61 || status != "ok" {
		t.Errorf("after three writes: %d rows, temp %.1f, status %q", n, temp, status)
	}
	// Another source, and another time, are rows of their own.
	nws := reading
	nws.Source, nws.Kind, nws.DistanceMi = "nws:KNEW", siteweather.KindObserved, f(7.4)
	later := reading
	later.ObservedAt = at.Add(15 * time.Minute)
	glm := siteweather.Reading{LocationID: site, Source: siteweather.SourceGLM, Kind: siteweather.KindObserved, ObservedAt: at,
		Status: siteweather.StatusOK, LightningStatus: "alert", LightningNearestMi: f(2), Strikes10mi: &interval, Strikes30mi: &interval,
		LightningAlertMin: &code, LightningCautionMin: &code}
	gap.ObservedAt = at.Add(30 * time.Minute)
	for _, r := range []siteweather.Reading{nws, later, glm, gap} {
		if ok, err := store.InsertObservation(ctx, r); err != nil || !ok {
			t.Fatalf("insert %s at %s = %v, %v", r.Source, r.ObservedAt, ok, err)
		}
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM site_observations WHERE sublocation_id = $1`, site).Scan(&n); err != nil || n != 5 {
		t.Errorf("%d rows, want 5 (%v)", n, err)
	}
	// A gap row holds its reason and nothing else; recorded_at is filled.
	var reason string
	var recorded time.Time
	var gapTemp *float32
	if err := tx.QueryRow(ctx, `SELECT error, temp_f, recorded_at, source FROM site_observations WHERE status = 'failed' AND sublocation_id = $1`, site).
		Scan(&reason, &gapTemp, &recorded, &source); err != nil || reason != "timeout" || gapTemp != nil || recorded.IsZero() || source != "open-meteo" {
		t.Errorf("gap row: %q %v %v %q (%v)", reason, gapTemp, recorded, source, err)
	}
	gaps, err := store.GapCounts(ctx, at)
	if err != nil || len(gaps) != 1 || gaps[site] != 1 {
		t.Errorf("gap counts = %v, %v", gaps, err)
	}
	if gaps, _ := store.GapCounts(ctx, at.Add(time.Hour)); len(gaps) != 0 {
		t.Errorf("gap counts after the gap = %v", gaps)
	}

	// ── A stored value is never changed; gaps and NULLs are filled ───
	// The gap row at +30 min was written long ago; the step is then fetched.
	gapAt := at.Add(30 * time.Minute)
	exec(`UPDATE site_observations SET recorded_at = '2020-06-01' WHERE sublocation_id = $1 AND source = 'open-meteo' AND observed_at = $2`, site, gapAt)
	fetched := reading
	fetched.ObservedAt, fetched.TempF, fetched.Backfilled = gapAt, f(55.5), true
	if ok, err := store.InsertObservation(ctx, fetched); err != nil || !ok {
		t.Fatalf("a reading over a gap row = %v, %v; want it written", ok, err)
	}
	var backfilled bool
	var gapOwner *int32
	if err := tx.QueryRow(ctx, `SELECT status, error, temp_f, recorded_at, backfilled, kind, account_id FROM site_observations WHERE sublocation_id = $1 AND source = 'open-meteo' AND observed_at = $2`, site, gapAt).
		Scan(&status, &reason, &temp, &recorded, &backfilled, &source, &gapOwner); err != nil {
		t.Fatal(err)
	}
	if status != "ok" || reason != "" || temp < 55.4 || temp > 55.6 || !backfilled || source != "model" || gapOwner == nil || *gapOwner != paying {
		t.Errorf("the gap row was not replaced: status %q error %q temp %.1f backfilled %v kind %q", status, reason, temp, backfilled, source)
	}
	if recorded.Year() == 2020 {
		t.Error("a replaced gap row kept its old recorded_at: the late fill does not show")
	}
	// A gap row over that reading, and over any reading, changes nothing.
	again := gap
	again.ObservedAt = gapAt
	if ok, err := store.InsertObservation(ctx, again); err != nil || ok {
		t.Errorf("a gap row over a reading that replaced one = %v, %v; want nothing written", ok, err)
	}
	if gaps, _ := store.GapCounts(ctx, at); len(gaps) != 0 {
		t.Errorf("gap counts after the fill = %v", gaps)
	}
	// An NWS observation first published without wind or rain, then with
	// them (and a different temperature): the NULLs are filled, the stored
	// temperature and recorded_at stay.
	early := siteweather.Reading{LocationID: site, AccountID: &paying, Source: "nws:KMSY", Kind: siteweather.KindObserved,
		ObservedAt: at, Status: siteweather.StatusOK, TempF: f(61), DistanceMi: f(11.2)}
	if ok, err := store.InsertObservation(ctx, early); err != nil || !ok {
		t.Fatalf("first sighting = %v, %v", ok, err)
	}
	exec(`UPDATE site_observations SET recorded_at = '2020-06-01' WHERE sublocation_id = $1 AND source = 'nws:KMSY'`, site)
	hour := int32(3600)
	full := early
	full.TempF, full.WindMph, full.PrecipIn, full.PrecipIntervalS, full.DistanceMi = f(99), f(12), f(0.1), &hour, f(50)
	if ok, err := store.InsertObservation(ctx, full); err != nil || !ok {
		t.Fatalf("the filled-in observation = %v, %v; want the row changed", ok, err)
	}
	var wind, rain, dist float32
	var precipS int32
	if err := tx.QueryRow(ctx, `SELECT temp_f, wind_mph, precip_in, precip_interval_s, distance_mi, recorded_at, status FROM site_observations WHERE sublocation_id = $1 AND source = 'nws:KMSY'`, site).
		Scan(&temp, &wind, &rain, &precipS, &dist, &recorded, &status); err != nil {
		t.Fatal(err)
	}
	if temp != 61 || dist < 11.1 || dist > 11.3 {
		t.Errorf("a stored value was changed: temp %.1f distance %.1f", temp, dist)
	}
	if wind != 12 || rain < 0.09 || rain > 0.11 || precipS != 3600 || status != "ok" {
		t.Errorf("the NULLs were not filled: wind %.1f rain %.2f over %d s", wind, rain, precipS)
	}
	if recorded.Year() != 2020 {
		t.Error("filling a NULL moved recorded_at")
	}
	// The same again writes nothing, and neither does one with less in it.
	for _, r := range []siteweather.Reading{full, early} {
		if ok, err := store.InsertObservation(ctx, r); err != nil || ok {
			t.Errorf("a second offer of a complete observation = %v, %v; want nothing written", ok, err)
		}
	}
	exec(`DELETE FROM site_observations WHERE source = 'nws:KMSY'`) // (the test's own tidying: the counts below)
	gap.ObservedAt = at.Add(45 * time.Minute)
	if ok, err := store.InsertObservation(ctx, gap); err != nil || !ok {
		t.Fatalf("a gap row = %v, %v", ok, err)
	}
	exec(`DELETE FROM site_observations WHERE sublocation_id = $1 AND observed_at = $2`, site, gapAt)

	// ── CHECKs ───────────────────────────────────────────────────────
	const ins = `INSERT INTO site_observations (sublocation_id, source, kind, observed_at, status, error, lightning_status) VALUES ($1, 'x', $2, now(), $3, $4, $5)`
	refused("a kind that does not exist", ins, site, "guess", "ok", "", nil)
	refused("a status that does not exist", ins, site, "model", "maybe", "", nil)
	refused("a failed row with no reason", ins, site, "model", "failed", "", nil)
	refused("a lightning status that does not exist", ins, site, "observed", "ok", "", "storm")
	refused("no source", `INSERT INTO site_observations (sublocation_id, kind, observed_at) VALUES ($1, 'model', now())`, site)
	refused("no time", `INSERT INTO site_observations (sublocation_id, source, kind) VALUES ($1, 'x', 'model')`, site)
	exec(ins, site, "reanalysis", "ok", "", "clear") // and the values that do exist are taken

	// ── Alerts keep their first sighting ─────────────────────────────
	onset, ends := at.Add(-time.Hour), at.Add(6*time.Hour)
	alert := siteweather.Alert{ID: "urn:oid:2.49.0.1.840.0.1", Event: "Flood Watch", Severity: "Severe", Headline: "Flood Watch until 9 AM", Onset: &onset, Ends: &ends}
	for _, seen := range []time.Time{at, at.Add(15 * time.Minute), at.Add(30 * time.Minute), at.Add(15 * time.Minute)} {
		if err := store.UpsertAlert(ctx, site, alert, seen); err != nil {
			t.Fatal(err)
		}
	}
	extended := alert
	newEnd := ends.Add(3 * time.Hour)
	extended.Ends = &newEnd
	if err := store.UpsertAlert(ctx, site, extended, at.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	noEnd := alert
	noEnd.Ends = nil
	if err := store.UpsertAlert(ctx, site, noEnd, at.Add(25*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var first, last, storedEnds time.Time
	if err := tx.QueryRow(ctx, `SELECT COUNT(*), MIN(first_seen_at), MAX(last_seen_at), MAX(ends), MAX(source) FROM site_alerts WHERE sublocation_id = $1`, site).
		Scan(&n, &first, &last, &storedEnds, &source); err != nil {
		t.Fatal(err)
	}
	if n != 1 || !first.Equal(at) || !last.Equal(at.Add(30*time.Minute)) || !storedEnds.Equal(newEnd) || source != "nws" {
		t.Errorf("alert: %d rows, first %s last %s ends %s source %q", n, first, last, storedEnds, source)
	}

	// ── Placements: one open row per camera, closed and never removed ─
	move := func(closing []int32, opening ...siteweather.Placement) error {
		return store.MovePlacements(ctx, closing, opening, at)
	}
	if err := move(nil, siteweather.Placement{CameraID: active, LocationID: site, From: at}); err != nil {
		t.Fatal(err)
	}
	// A second server opening it again, at the same or another time, adds nothing.
	for _, from := range []time.Time{at, at.Add(time.Minute)} {
		if err := move(nil, siteweather.Placement{CameraID: active, LocationID: idleSite, From: from}); err != nil {
			t.Fatalf("opening an open placement again: %v", err)
		}
	}
	open, err := store.OpenPlacements(ctx)
	if err != nil || len(open) != 1 || open[0].CameraID != active || open[0].LocationID != site || !open[0].From.Equal(at) {
		t.Fatalf("open placements = %+v, %v", open, err)
	}
	moved := at.Add(time.Hour)
	if err := store.MovePlacements(ctx, []int32{active}, []siteweather.Placement{{CameraID: active, LocationID: idleSite, From: moved}}, moved); err != nil {
		t.Fatal(err)
	}
	open, _ = store.OpenPlacements(ctx)
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM camera_placements WHERE video_id = $1`, active).Scan(&n); err != nil || n != 2 ||
		len(open) != 1 || open[0].LocationID != idleSite {
		t.Errorf("after a move: %d rows, open %+v (%v)", n, open, err)
	}
	var closedAt time.Time
	if err := tx.QueryRow(ctx, `SELECT to_at FROM camera_placements WHERE video_id = $1 AND sublocation_id = $2`, active, site).Scan(&closedAt); err != nil || !closedAt.Equal(moved) {
		t.Errorf("the old placement closed at %s (%v)", closedAt, err)
	}

	// Nothing the recorder's store did touched a location's own row.
	if locations() != untouched {
		t.Error("the recorder's writes changed a row of sublocations (updated_at moves with it)")
	}

	// ── The schema again: nothing stored is touched ──────────────────
	exec(`INSERT INTO site_days (sublocation_id, day, source, timezone, samples, expected_samples) VALUES ($1, '2026-12-13', 'open-meteo', 'America/Chicago', 96, 96)`, site)
	exec(`UPDATE accounts SET weather_day_rules = '{"rain_in":0.25}' WHERE account_id = $1`, paying)
	counts := func() [4]int {
		var c [4]int
		for i, table := range []string{"site_observations", "site_alerts", "camera_placements", "site_days"} {
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM `+table).Scan(&c[i]); err != nil {
				t.Fatal(err)
			}
		}
		return c
	}
	before := counts()
	if _, err := tx.Exec(ctx, Schema); err != nil {
		t.Fatalf("apply schema a second time: %v", err)
	}
	var rules string
	if err := tx.QueryRow(ctx, `SELECT nws_station_id, timezone FROM site_weather_meta WHERE sublocation_id = $1`, site).Scan(&station, &zone); err != nil {
		t.Fatal(err)
	}
	_ = tx.QueryRow(ctx, `SELECT weather_day_rules::text FROM accounts WHERE account_id = $1`, paying).Scan(&rules)
	if counts() != before || before != [4]int{6, 1, 2, 1} || station != "KMSY" || zone != "America/Chicago" || rules != `{"rain_in": 0.25}` {
		t.Errorf("after the schema ran again: %v (before %v), station %q zone %q rules %q", counts(), before, station, zone, rules)
	}
	// A location the recorder never looked up has no row, sublocations has
	// none of the recorder's columns, and every other account reads NULL.
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM site_weather_meta WHERE sublocation_id = $1`, publicSite).Scan(&n); err != nil || n != 0 {
		t.Errorf("an untouched location has %d rows of recorder data (%v)", n, err)
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'sublocations' AND column_name IN ('timezone', 'nws_station_id', 'nws_station_mi')`).Scan(&n); err != nil || n != 0 {
		t.Errorf("sublocations has %d of the recorder's columns (%v)", n, err)
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM accounts WHERE account_id = $1 AND weather_day_rules IS NULL`, noPlan).Scan(&n); err != nil || n != 1 {
		t.Errorf("an untouched account does not read NULL (%v)", err)
	}

	// ── The record outlives the camera, the location and the account ─
	exec(`DELETE FROM videos WHERE sublocation_id IN ($1, $2) OR account_id = $3`, site, idleSite, paying)
	exec(`DELETE FROM sublocations WHERE sublocation_id IN ($1, $2)`, site, idleSite)
	exec(`DELETE FROM accounts WHERE account_id = $1`, paying)
	if counts() != before {
		t.Errorf("deleting the camera, the location and the account changed the record: %v, want %v", counts(), before)
	}
	var owner *int32
	if err := tx.QueryRow(ctx, `SELECT account_id FROM site_observations WHERE sublocation_id = $1 AND source = 'open-meteo' AND status = 'ok' LIMIT 1`, site).Scan(&owner); err != nil || owner == nil || *owner != paying {
		t.Errorf("the owner at the time is gone from the record: %v (%v)", owner, err)
	}
}

// TestPlacementMoveIsOneTransaction: a camera that moved has its old row
// closed and its new one opened together. When the new row cannot be opened
// the old one stays open, so the next pass can do both.
//
// Unlike the test above this one cannot run inside one transaction (a
// rollback there would undo the close whoever made it): as in production the
// queries and the transaction are on different connections. It works in a
// schema of its own, holding only this table, which it drops when it ends.
// Set TEST_DATABASE_URL to run it.
func TestPlacementMoveIsOneTransaction(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("placement_move_test_%d", time.Now().UnixNano())
	connect := func() *pgx.Conn {
		t.Helper()
		c, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		t.Cleanup(func() { _ = c.Close(ctx) })
		return c
	}
	conn := connect()
	if _, err := conn.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`); err != nil {
			t.Errorf("drop schema: %v", err)
		}
	})
	other := connect()
	for _, c := range []*pgx.Conn{conn, other} {
		if _, err := c.Exec(ctx, `SET search_path TO `+schema); err != nil {
			t.Fatal(err)
		}
	}
	for _, sql := range []string{
		// As in schema.sql.
		`CREATE TABLE camera_placements (
		   video_id INTEGER NOT NULL, sublocation_id INTEGER NOT NULL,
		   from_at TIMESTAMPTZ NOT NULL, to_at TIMESTAMPTZ, PRIMARY KEY (video_id, from_at))`,
		`CREATE UNIQUE INDEX ON camera_placements (video_id) WHERE to_at IS NULL`,
		`CREATE FUNCTION refuse_placement() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$ LANGUAGE plpgsql`,
		`CREATE TRIGGER refuse_placement BEFORE INSERT ON camera_placements FOR EACH ROW WHEN (NEW.sublocation_id = -1) EXECUTE FUNCTION refuse_placement()`,
	} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	store := siteweather.PG{Q: db.New(conn), DB: other}
	at := time.Date(2026, 12, 14, 3, 15, 0, 0, time.UTC)
	if err := store.MovePlacements(ctx, nil, []siteweather.Placement{{CameraID: 1, LocationID: 10, From: at}, {CameraID: 2, LocationID: 10, From: at}}, at); err != nil {
		t.Fatal(err)
	}

	// Camera 1 moves, camera 2 leaves, and camera 1's new row is refused.
	moved := at.Add(time.Hour)
	if err := store.MovePlacements(ctx, []int32{1, 2}, []siteweather.Placement{{CameraID: 1, LocationID: -1, From: moved}}, moved); err == nil {
		t.Fatal("a move whose new row is refused reported no error")
	}
	open, err := store.OpenPlacements(ctx)
	if err != nil || len(open) != 2 || open[0].LocationID != 10 || open[1].LocationID != 10 {
		t.Fatalf("a failed move changed the placements: open %+v (%v)", open, err)
	}

	// The same move with a row that can be opened: all of it.
	if err := store.MovePlacements(ctx, []int32{1, 2}, []siteweather.Placement{{CameraID: 1, LocationID: 20, From: moved}}, moved); err != nil {
		t.Fatal(err)
	}
	open, err = store.OpenPlacements(ctx)
	var rows int
	_ = conn.QueryRow(ctx, `SELECT COUNT(*) FROM camera_placements`).Scan(&rows)
	if err != nil || len(open) != 1 || open[0].CameraID != 1 || open[0].LocationID != 20 || !open[0].From.Equal(moved) || rows != 3 {
		t.Errorf("after the move: open %+v, %d rows (%v)", open, rows, err)
	}
}
