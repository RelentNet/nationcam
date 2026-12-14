package sql

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// TestGapFillReads checks the two reads the weather gap fill (DAN-577 step
// 5) makes against a real database: a location's camera stays, open and
// closed, and when the recorder first stored anything for it, never counting
// a row filled in later; and that a filled-in row is a row of its own beside
// the recorded one, which it never changes.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestGapFillReads(t *testing.T) {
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
	store := siteweather.PG{Q: db.New(tx), DB: tx}
	const loc = int32(950001)
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	// Nothing yet.
	if _, ok, err := store.FirstRecorded(ctx, loc); err != nil || ok {
		t.Fatalf("first recorded of an empty location: %v %v", ok, err)
	}
	if stays, err := store.LocationStays(ctx, loc); err != nil || len(stays) != 0 {
		t.Fatalf("stays of an empty location: %+v %v", stays, err)
	}

	// A filled-in row earlier than anything recorded does not count.
	insert := func(r siteweather.Reading) bool {
		t.Helper()
		written, err := store.InsertObservation(ctx, r)
		if err != nil {
			t.Fatalf("insert %+v: %v", r, err)
		}
		return written
	}
	temp := func(v float64) *float64 { return &v }
	insert(siteweather.Reading{LocationID: loc, Source: siteweather.SourceBackfillModel, Kind: siteweather.KindModel,
		ObservedAt: at.Add(-time.Hour), Status: siteweather.StatusOK, Backfilled: true, TempF: temp(40)})
	insert(siteweather.Gap(siteweather.Site{LocationID: loc}, siteweather.SourceOpenMeteo, siteweather.KindModel, at, siteweather.ReasonTimeout))
	insert(siteweather.Reading{LocationID: loc, Source: siteweather.SourceOpenMeteo, Kind: siteweather.KindModel,
		ObservedAt: at.Add(15 * time.Minute), Status: siteweather.StatusOK, TempF: temp(50)})
	if first, ok, err := store.FirstRecorded(ctx, loc); err != nil || !ok || !first.Equal(at) {
		t.Fatalf("first recorded = %v %v %v, want the gap row at %v", first, ok, err, at)
	}

	// A filled-in row for the same step as a recorded gap row is its own
	// row; the gap row stays a gap.
	if !insert(siteweather.Reading{LocationID: loc, Source: siteweather.SourceBackfillModel, Kind: siteweather.KindModel,
		ObservedAt: at, Status: siteweather.StatusOK, Backfilled: true, TempF: temp(48)}) {
		t.Fatal("the filled-in row was not written")
	}
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM site_observations WHERE sublocation_id = $1 AND source = 'open-meteo' AND observed_at = $2`,
		loc, at).Scan(&status); err != nil || status != "failed" {
		t.Fatalf("recorded gap row: %q %v", status, err)
	}

	// Stays, oldest first, the open one with no end.
	closed := at.Add(24 * time.Hour)
	for _, sql := range []string{
		`INSERT INTO camera_placements (video_id, sublocation_id, from_at, to_at) VALUES (950101, 950001, '2026-12-10T12:00:00Z', '2026-12-11T12:00:00Z')`,
		`INSERT INTO camera_placements (video_id, sublocation_id, from_at) VALUES (950101, 950001, '2026-12-12T12:00:00Z')`,
		`INSERT INTO camera_placements (video_id, sublocation_id, from_at) VALUES (950102, 950002, '2026-12-09T12:00:00Z')`,
	} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	stays, err := store.LocationStays(ctx, loc)
	if err != nil || len(stays) != 2 || !stays[0].From.Equal(at) || stays[0].To == nil || !stays[0].To.Equal(closed) ||
		stays[1].To != nil || stays[1].LocationID != loc {
		t.Fatalf("stays = %+v %v", stays, err)
	}

	// The samples read back carry their account: the owner at the time,
	// which a filled-in row near them takes.
	owner := int32(3)
	insert(siteweather.Reading{LocationID: loc, AccountID: &owner, Source: siteweather.SourceOpenMeteo, Kind: siteweather.KindModel,
		ObservedAt: at.Add(30 * time.Minute), Status: siteweather.StatusOK, TempF: temp(51)})
	rows, _, err := store.Stored(ctx, loc, at, at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var got *int32
	for _, r := range rows {
		if r.Source == siteweather.SourceOpenMeteo && r.ObservedAt.Equal(at.Add(30*time.Minute)) {
			got = r.AccountID
		}
	}
	if got == nil || *got != owner {
		t.Fatalf("account read back = %v, want %d", got, owner)
	}
}

// TestGapFillLock checks that two servers cannot both hold the lock of the
// fill after boot, and that releasing it lets the other take it. Two
// connections, no table.
func TestGapFillLock(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conns := make([]*pgx.Conn, 2)
	for i := range conns {
		c, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		defer c.Close(ctx)
		conns[i] = c
	}
	a, b := siteweather.PG{Q: db.New(conns[0]), DB: conns[0]}, siteweather.PG{Q: db.New(conns[1]), DB: conns[1]}
	release, ok, err := a.TryFillLock(ctx)
	if err != nil || !ok {
		t.Fatalf("first server: %v %v", ok, err)
	}
	if _, ok, err := b.TryFillLock(ctx); err != nil || ok {
		t.Fatalf("second server while the first fills: %v %v", ok, err)
	}
	release()
	release2, ok, err := b.TryFillLock(ctx)
	if err != nil || !ok {
		t.Fatalf("second server after the first: %v %v", ok, err)
	}
	release2()
}
