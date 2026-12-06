package sql

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// TestPublicCatalogueV1 runs the two /api/v1 catalogue queries against a real
// database and holds them to the unversioned public queries: the same
// cameras and locations, in the same orders, with the same counts. What is
// public is decided in those queries; these two must never show more.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestPublicCatalogueV1(t *testing.T) {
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
	state := one(`INSERT INTO states (name, tourism_name) VALUES ('Catalogue State', 'Visit It') RETURNING state_id`)
	other := one(`INSERT INTO states (name) VALUES ('Catalogue Other') RETURNING state_id`)
	loc := func(name, status, visibility string) int32 {
		return one(`INSERT INTO sublocations (name, state_id, status, visibility, lat, lng)
		            VALUES ($1, $2, $3, $4, 29.5, -90.5) RETURNING sublocation_id`, name, state, status, visibility)
	}
	open := loc("Cat Open", "approved", "public")
	empty := loc("Cat Empty", "approved", "public")
	private := loc("Cat Private", "approved", "private")
	pending := loc("Cat Pending", "pending", "public")
	rejected := loc("Cat Rejected", "rejected", "public")

	cam := func(title string, st int32, sub *int32, status, visibility string, views int, age string) int32 {
		return one(`INSERT INTO videos (title, src, state_id, sublocation_id, status, visibility, view_count, created_at)
		            VALUES ($1, 'https://s.example/memfs/'||$1||'.m3u8', $2, $3, $4, $5, $6, now() - $7::interval) RETURNING video_id`,
			title, st, sub, status, visibility, views, age)
	}
	b := cam("cat-b", state, &open, "active", "public", 5, "3 days")
	a := cam("cat-a", state, &open, "paused", "public", 90, "1 day")
	c := cam("cat-c", state, nil, "active", "public", 40, "2 days")
	elsewhere := cam("cat-d", other, nil, "active", "public", 1, "5 days")
	hidden := []int32{
		cam("cat-pending", state, &open, "pending", "public", 0, "1 hour"),
		cam("cat-rejected", state, &open, "rejected", "public", 0, "1 hour"),
		cam("cat-inactive", state, &open, "inactive", "public", 0, "1 hour"),
		cam("cat-private", state, &open, "active", "private", 0, "1 hour"),
		cam("cat-in-private", state, &private, "active", "public", 0, "1 hour"),
		cam("cat-in-pending", state, &pending, "active", "public", 0, "1 hour"),
		cam("cat-in-rejected", state, &rejected, "active", "public", 0, "1 hour"),
	}

	ours := func(rows []db.ListPublicCamerasV1Row) []int32 {
		var ids []int32
		for _, r := range rows {
			if r.StateID == state || r.StateID == other {
				ids = append(ids, r.VideoID)
			}
		}
		return ids
	}
	list := func(arg db.ListPublicCamerasV1Params) []db.ListPublicCamerasV1Row {
		t.Helper()
		if arg.RowLimit == 0 {
			arg.RowLimit = 100000
		}
		rows, err := q.ListPublicCamerasV1(ctx, arg)
		if err != nil {
			t.Fatalf("ListPublicCamerasV1(%+v): %v", arg, err)
		}
		return rows
	}

	// By name: exactly ListVideos, hidden ones absent.
	byName := list(db.ListPublicCamerasV1Params{Sort: "name"})
	if got := ours(byName); !slices.Equal(got, []int32{a, b, c, elsewhere}) {
		t.Errorf("by name = %v, want %v", got, []int32{a, b, c, elsewhere})
	}
	for _, r := range byName {
		if slices.Contains(hidden, r.VideoID) {
			t.Errorf("ListPublicCamerasV1 shows hidden camera %d (%s)", r.VideoID, r.Title)
		}
	}
	legacy, _ := q.ListVideos(ctx)
	if got, want := videoIDs(byName, func(r db.ListPublicCamerasV1Row) int32 { return r.VideoID }),
		videoIDs(legacy, func(r db.ListVideosRow) int32 { return r.VideoID }); !slices.Equal(got, want) {
		t.Errorf("by name = %v, ListVideos = %v", got, want)
	}
	// The other orders: the same as the unversioned ranked lists.
	byViews, _ := q.ListVideosByViews(ctx)
	if got, want := videoIDs(list(db.ListPublicCamerasV1Params{Sort: "popular"}), func(r db.ListPublicCamerasV1Row) int32 { return r.VideoID }),
		videoIDs(byViews, func(r db.ListVideosByViewsRow) int32 { return r.VideoID }); !slices.Equal(got, want) {
		t.Errorf("popular = %v, ListVideosByViews = %v", got, want)
	}
	if got := ours(list(db.ListPublicCamerasV1Params{Sort: "popular", StateID: &state})); !slices.Equal(got, []int32{a, c, b}) {
		t.Errorf("popular in the state = %v, want %v", got, []int32{a, c, b})
	}
	byCreated, _ := q.ListVideosByCreated(ctx)
	if got, want := videoIDs(list(db.ListPublicCamerasV1Params{Sort: "newest"}), func(r db.ListPublicCamerasV1Row) int32 { return r.VideoID }),
		videoIDs(byCreated, func(r db.ListVideosByCreatedRow) int32 { return r.VideoID }); !slices.Equal(got, want) {
		t.Errorf("newest = %v, ListVideosByCreated = %v", got, want)
	}
	if got := ours(list(db.ListPublicCamerasV1Params{Sort: "newest", StateID: &state})); !slices.Equal(got, []int32{a, c, b}) {
		t.Errorf("newest in the state = %v, want %v", got, []int32{a, c, b})
	}

	// Filters.
	if got := ours(list(db.ListPublicCamerasV1Params{Sort: "name", LocationID: &open})); !slices.Equal(got, []int32{a, b}) {
		t.Errorf("at the open location = %v, want %v", got, []int32{a, b})
	}
	for name, id := range map[string]int32{"private": private, "pending": pending, "rejected": rejected} {
		if rows := list(db.ListPublicCamerasV1Params{Sort: "name", LocationID: &id}); len(rows) != 0 {
			t.Errorf("at the %s location: %d cameras, want 0", name, len(rows))
		}
	}
	// Paging.
	page := list(db.ListPublicCamerasV1Params{Sort: "name", StateID: &state, RowLimit: 2, RowOffset: 1})
	if got := ours(page); !slices.Equal(got, []int32{b, c}) {
		t.Errorf("second and third in the state = %v, want %v", got, []int32{b, c})
	}
	// The row is the per-camera row: slugs and the view count are there.
	if r := byName[slices.IndexFunc(byName, func(r db.ListPublicCamerasV1Row) bool { return r.VideoID == a })]; r.StateSlug != "catalogue-state" ||
		r.SublocationSlug != "cat-open" || r.ViewCount != 90 || r.Status != "paused" {
		t.Errorf("row = %+v", r)
	}
	single, err := q.GetVideoBySlug(ctx, db.GetVideoBySlugParams{StateSlug: "catalogue-state", SublocationSlug: "cat-open", Slug: "cat-a"})
	if err != nil || db.ListPublicCamerasV1Row(single).VideoID != a {
		t.Errorf("GetVideoBySlug = %+v, %v", single, err)
	}

	// ── Locations ──
	locs, err := q.ListPublicLocationsV1(ctx, db.ListPublicLocationsV1Params{StateID: &state})
	if err != nil {
		t.Fatalf("ListPublicLocationsV1: %v", err)
	}
	old, _ := q.ListSublocationsByState(ctx, state)
	if len(locs) != 2 || len(old) != 2 {
		t.Fatalf("locations: v1 %d, unversioned %d, want 2 and 2", len(locs), len(old))
	}
	for i, l := range locs {
		o := old[i]
		if l.SublocationID != o.SublocationID || l.CameraCount != o.VideoCount || l.FirstSrc != o.FirstSrc || l.StateTourismName != o.StateTourismName {
			t.Errorf("location %d: v1 %+v, unversioned %+v", i, l, o)
		}
	}
	if locs[0].SublocationID != empty || locs[0].FirstCameraID != 0 || locs[0].CameraCount != 0 {
		t.Errorf("the empty location = %+v", locs[0])
	}
	// The first camera is the first running public one: the paused camera
	// (cat-a) and the hidden ones do not count.
	if l := locs[1]; l.SublocationID != open || l.FirstCameraID != b || l.CameraCount != 1 || l.StateSlug != "catalogue-state" || !l.Lat.Valid {
		t.Errorf("the open location = %+v (first camera want %d)", l, b)
	}
	bySlug := func(slug string) []db.ListPublicLocationsV1Row {
		rows, err := q.ListPublicLocationsV1(ctx, db.ListPublicLocationsV1Params{Slug: pgtype.Text{String: slug, Valid: true}})
		if err != nil {
			t.Fatalf("ListPublicLocationsV1(%s): %v", slug, err)
		}
		return rows
	}
	if rows := bySlug("cat-open"); len(rows) != 1 || rows[0].SublocationID != open {
		t.Errorf("by slug = %+v", rows)
	}
	for _, slug := range []string{"cat-private", "cat-pending", "cat-rejected", "cat-nowhere"} {
		if rows := bySlug(slug); len(rows) != 0 {
			t.Errorf("%s is listed: %+v", slug, rows)
		}
		if _, err := q.GetSublocationBySlug(ctx, slug); err == nil {
			t.Errorf("GetSublocationBySlug(%s) found it; the v1 query and it should agree", slug)
		}
	}
}
