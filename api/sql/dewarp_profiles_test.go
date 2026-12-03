package sql

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/dewarp"
	"github.com/jackc/pgx/v5"
)

// TestSchemaSeedsBuiltins reads the dewarp_profiles seed out of schema.sql
// and checks it is, number for number, the fallback compiled into
// internal/dewarp. They are two copies of one profile: the row is what runs,
// the built-in is what runs when the row is missing, and a camera must not
// change shape when one takes over from the other. Needs no database.
func TestSchemaSeedsBuiltins(t *testing.T) {
	m := regexp.MustCompile(`(?s)INSERT INTO dewarp_profiles\s*\(([^)]*)\)\s*VALUES\s*(.*?)\s*ON CONFLICT \(slug\) DO NOTHING;`).FindStringSubmatch(Schema)
	if m == nil {
		t.Fatal("schema.sql has no dewarp_profiles seed")
	}
	cols := strings.Split(strings.Join(strings.Fields(m[1]), ""), ",")
	rows := regexp.MustCompile(`(?s)\(('[^']*'\s*,.*?)\)\s*(?:,|$)`).FindAllStringSubmatch(m[2], -1)
	seeded := map[string]dewarp.Profile{}
	for _, row := range rows {
		// Values: two quoted strings (which may hold commas), then numbers.
		quoted := regexp.MustCompile(`'([^']*)'`).FindAllStringSubmatch(row[1], -1)
		rest := strings.Split(regexp.MustCompile(`'[^']*'\s*,`).ReplaceAllString(row[1], ""), ",")
		if len(quoted) != 2 || len(rest) != len(cols)-2 {
			t.Fatalf("cannot read seed row %q", row[1])
		}
		obj := map[string]any{cols[0]: quoted[0][1], cols[1]: quoted[1][1]}
		for i, v := range rest {
			n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil {
				t.Fatalf("seed value %q for %s: %v", v, cols[i+2], err)
			}
			obj[cols[i+2]] = n
		}
		raw, _ := json.Marshal(obj)
		p, err := dewarp.ParseProfile(raw) // also: every column present, all in range
		if err != nil {
			t.Fatalf("seed row %s: %v", raw, err)
		}
		seeded[p.Slug] = p
	}
	builtins := dewarp.Builtins()
	if len(seeded) != len(builtins) {
		t.Errorf("schema.sql seeds %d profiles, internal/dewarp has %d built in", len(seeded), len(builtins))
	}
	for _, b := range builtins {
		if got, ok := seeded[b.Slug]; !ok || got != b {
			t.Errorf("seed for %s = %+v\nbuilt-in      %+v", b.Slug, got, b)
		}
	}
}

// TestDewarpProfiles checks the table at the SQL level: the seed arrives and
// survives a second boot without undoing an edit, float columns round-trip
// exactly, create refuses a taken slug, and delete refuses a profile a camera
// still names.
//
// Set TEST_DATABASE_URL to run it (see TestVideoSlugs). Everything runs in one
// transaction that is rolled back.
func TestDewarpProfiles(t *testing.T) {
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
	// Start from the seed whatever the database held.
	if _, err := tx.Exec(ctx, `DELETE FROM dewarp_profiles`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, Schema); err != nil {
		t.Fatalf("apply schema again: %v", err)
	}

	toProfile := func(r db.DewarpProfile) dewarp.Profile {
		return dewarp.Profile{Slug: r.Slug, Label: r.Label, Sensors: int(r.Sensors), PanelAspect: r.PanelAspect,
			Spacing: r.Spacing, Focal: r.Focal, K1: r.K1, K2: r.K2, SensorPitch: r.SensorPitch,
			CenterY: r.CenterY, Blend: r.Blend, HFov: r.Hfov, VFov: r.Vfov, VShift: r.Vshift}
	}
	rows, err := q.ListDewarpProfiles(ctx)
	if err != nil || len(rows) != 1 || toProfile(rows[0]) != dewarp.Builtins()[0] {
		t.Fatalf("seeded rows = %+v, %v; want exactly the built-in", rows, err)
	}

	// An edit survives the next boot's seed.
	edit := db.UpdateDewarpProfileParams{Slug: rows[0].Slug, Label: "Edited", Sensors: 4, PanelAspect: 16.0 / 9.0,
		Spacing: 44.5, Focal: 1.1, K1: 0.07, K2: -0.08, SensorPitch: 2, CenterY: 0.5, Blend: 3, Hfov: 170, Vfov: 85, Vshift: 1}
	if _, err := q.UpdateDewarpProfile(ctx, edit); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := tx.Exec(ctx, Schema); err != nil {
		t.Fatalf("apply schema a third time: %v", err)
	}
	rows, _ = q.ListDewarpProfiles(ctx)
	if len(rows) != 1 || rows[0].Label != "Edited" || rows[0].Spacing != 44.5 || rows[0].PanelAspect != 16.0/9.0 {
		t.Errorf("after re-seeding, row = %+v; the edit must survive", rows)
	}
	if _, err := q.UpdateDewarpProfile(ctx, db.UpdateDewarpProfileParams{Slug: "ghost", Label: "x"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("update of a missing slug = %v, want ErrNoRows", err)
	}

	// Create; a taken slug inserts nothing.
	acme := db.CreateDewarpProfileParams{Slug: "acme-quad", Label: "Acme", Sensors: 3, PanelAspect: 1.5, Spacing: 40,
		Focal: 1, CenterY: 0.5, Hfov: 120, Vfov: 60}
	if _, err := q.CreateDewarpProfile(ctx, acme); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := q.CreateDewarpProfile(ctx, acme); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("duplicate create = %v, want ErrNoRows", err)
	}

	// A camera that names the profile blocks its delete, whatever its status.
	var stateID int32
	if err := tx.QueryRow(ctx, `INSERT INTO states (name) VALUES ('Profile State') RETURNING state_id`).Scan(&stateID); err != nil {
		t.Fatalf("insert state: %v", err)
	}
	var videoID int32
	if err := tx.QueryRow(ctx,
		`INSERT INTO videos (title, src, state_id, status, projection)
		 VALUES ('acme cam', 'https://s.example/memfs/acme.m3u8', $1, 'pending', '{"profile":"acme-quad","tilt":3}') RETURNING video_id`,
		stateID).Scan(&videoID); err != nil {
		t.Fatalf("insert video: %v", err)
	}
	if n, err := q.CountVideosUsingDewarpProfile(ctx, "acme-quad"); err != nil || n != 1 {
		t.Errorf("CountVideosUsingDewarpProfile = %d, %v; want 1", n, err)
	}
	counts, err := q.CountVideosByDewarpProfile(ctx)
	found := false
	for _, c := range counts {
		found = found || (c.Slug == "acme-quad" && c.Cameras == 1)
	}
	if err != nil || !found {
		t.Errorf("CountVideosByDewarpProfile = %+v, %v", counts, err)
	}
	if n, err := q.DeleteDewarpProfile(ctx, "acme-quad"); err != nil || n != 0 {
		t.Errorf("delete of a profile in use = %d, %v; want 0 rows", n, err)
	}
	if n, err := q.SetVideoProjection(ctx, db.SetVideoProjectionParams{VideoID: videoID, Projection: nil}); err != nil || n != 1 {
		t.Fatalf("clear projection = %d, %v", n, err)
	}
	if n, err := q.DeleteDewarpProfile(ctx, "acme-quad"); err != nil || n != 1 {
		t.Errorf("delete of an unused profile = %d, %v; want 1 row", n, err)
	}
	if n, err := q.DeleteDewarpProfile(ctx, "acme-quad"); err != nil || n != 0 {
		t.Errorf("second delete = %d, %v; want 0 rows", n, err)
	}
}
