package sql

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/dewarp"
	"github.com/jackc/pgx/v5"
)

// TestVideoProjection checks the DAN-567 column at the SQL level: it is added
// idempotently and defaults to NULL, SetVideoProjection writes and clears it,
// NULL scans to a nil json.RawMessage (JSON null in responses) and a stored
// object comes back as written, and every query that feeds a player or a
// stills fetch returns it.
//
// Set TEST_DATABASE_URL to run it (see TestVideoSlugs). Everything runs in one
// transaction that is rolled back.
func TestVideoProjection(t *testing.T) {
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

	for i := 0; i < 2; i++ { // the schema runs on every boot
		if _, err := tx.Exec(ctx, Schema); err != nil {
			t.Fatalf("apply schema (%d): %v", i, err)
		}
	}
	q := db.New(tx)

	var stateID int32
	if err := tx.QueryRow(ctx,
		`INSERT INTO states (name) VALUES ('Projection State') RETURNING state_id`).Scan(&stateID); err != nil {
		t.Fatalf("insert state: %v", err)
	}
	subID := insertSublocation(t, ctx, tx, stateID, "Quad Place")
	insertVideo := func(title string) int32 {
		t.Helper()
		var id int32
		if err := tx.QueryRow(ctx,
			`INSERT INTO videos (title, src, state_id, sublocation_id, status)
			 VALUES ($1, 'https://s.example/memfs/'||$1||'.m3u8', $2, $3, 'active') RETURNING video_id`,
			title, stateID, subID).Scan(&id); err != nil {
			t.Fatalf("insert video %q: %v", title, err)
		}
		return id
	}
	quad := insertVideo("quad")
	plain := insertVideo("plain")

	// A new row has no projection.
	if src, err := q.GetPlayableVideoSource(ctx, quad); err != nil || src.Projection != nil {
		t.Fatalf("new camera projection = %q, %v; want NULL", src.Projection, err)
	}

	p, err := dewarp.Parse([]byte(`{"profile":"axis-p3807-pve","tilt":-45}`))
	if err != nil {
		t.Fatal(err)
	}
	stored := json.RawMessage(p.Canonical())
	if n, err := q.SetVideoProjection(ctx, db.SetVideoProjectionParams{VideoID: quad, Projection: stored}); err != nil || n != 1 {
		t.Fatalf("SetVideoProjection = %d, %v", n, err)
	}
	if n, err := q.SetVideoProjection(ctx, db.SetVideoProjectionParams{VideoID: -1, Projection: stored}); err != nil || n != 0 {
		t.Errorf("SetVideoProjection on a missing camera = %d, %v; want 0 rows", n, err)
	}

	// same reports whether a returned column is the stored projection (jsonb
	// normalises spacing and key order, so compare parsed).
	same := func(got json.RawMessage) bool {
		g, err := dewarp.Parse(got)
		return err == nil && g != nil && string(g.Canonical()) == string(stored)
	}
	check := func(name string, id int32, got json.RawMessage) {
		t.Helper()
		if id == quad && !same(got) {
			t.Errorf("%s: quad projection = %q, want %s", name, got, stored)
		}
		if id == plain && got != nil {
			t.Errorf("%s: plain projection = %q, want NULL", name, got)
		}
	}

	all, _ := q.ListVideos(ctx)
	for _, v := range all {
		check("ListVideos", v.VideoID, v.Projection)
	}
	byState, _ := q.ListVideosByState(ctx, stateID)
	for _, v := range byState {
		check("ListVideosByState", v.VideoID, v.Projection)
	}
	bySub, _ := q.ListVideosBySublocation(ctx, &subID)
	for _, v := range bySub {
		check("ListVideosBySublocation", v.VideoID, v.Projection)
	}
	byViews, _ := q.ListVideosByViews(ctx)
	for _, v := range byViews {
		check("ListVideosByViews", v.VideoID, v.Projection)
	}
	byCreated, _ := q.ListVideosByCreated(ctx)
	for _, v := range byCreated {
		check("ListVideosByCreated", v.VideoID, v.Projection)
	}
	paged, _ := q.ListVideosPaginated(ctx, db.ListVideosPaginatedParams{Limit: 500})
	for _, v := range paged {
		check("ListVideosPaginated", v.VideoID, v.Projection)
	}
	archive, _ := q.ListArchiveSources(ctx)
	for _, v := range archive {
		check("ListArchiveSources", v.VideoID, v.Projection)
	}
	if len(all) < 2 || len(byState) != 2 || len(bySub) != 2 || len(byViews) < 2 || len(byCreated) < 2 || len(paged) < 2 || len(archive) < 2 {
		t.Errorf("lists are missing the two cameras: %d %d %d %d %d %d %d",
			len(all), len(byState), len(bySub), len(byViews), len(byCreated), len(paged), len(archive))
	}
	var stateSlug, subSlug string
	if err := tx.QueryRow(ctx,
		`SELECT s.slug, sub.slug FROM sublocations sub JOIN states s ON s.state_id = sub.state_id WHERE sub.sublocation_id = $1`,
		subID).Scan(&stateSlug, &subSlug); err != nil {
		t.Fatalf("read slugs: %v", err)
	}
	for _, id := range []int32{quad, plain} {
		byID, err := q.GetVideoByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		check("GetVideoByID", id, byID.Projection)
		bySlug, err := q.GetVideoBySlug(ctx, db.GetVideoBySlugParams{StateSlug: stateSlug, SublocationSlug: subSlug, Slug: byID.Slug})
		if err != nil {
			t.Fatalf("GetVideoBySlug(%s): %v", byID.Slug, err)
		}
		check("GetVideoBySlug", id, bySlug.Projection)
		pub, err := q.GetPublicVideoSource(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		check("GetPublicVideoSource", id, pub.Projection)
		playable, err := q.GetPlayableVideoSource(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		check("GetPlayableVideoSource", id, playable.Projection)
		owner, err := q.GetVideoForOwner(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		check("GetVideoForOwner", id, owner.Projection)
	}

	// Clearing stores NULL again.
	if n, err := q.SetVideoProjection(ctx, db.SetVideoProjectionParams{VideoID: quad}); err != nil || n != 1 {
		t.Fatalf("clear = %d, %v", n, err)
	}
	var isNull bool
	if err := tx.QueryRow(ctx, `SELECT projection IS NULL FROM videos WHERE video_id = $1`, quad).Scan(&isNull); err != nil || !isNull {
		t.Errorf("after clear: projection IS NULL = %v, %v", isNull, err)
	}
}
