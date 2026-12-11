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

// TestStaffQueriesV1 runs what the /api/v1 staff operations added against a
// real database: the status filter and the staff columns on the camera and
// location queries, the paged account list with its counts, the staff state
// list, and deleting a state by id.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestStaffQueriesV1(t *testing.T) {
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
	a, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: "Zed Staff Co", CreatedBy: "staff"})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	b, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: "Abe Staff Co", CreatedBy: "staff"})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	if err := q.AddAccountMember(ctx, db.AddAccountMemberParams{AccountID: a, UserID: "alice", Role: "admin", AllCameras: true}); err != nil {
		t.Fatalf("add member: %v", err)
	}
	state := one(`INSERT INTO states (name, about, upcoming) VALUES ('V1 Staff State', 'About it', true) RETURNING state_id`)
	pendingLoc := one(`INSERT INTO sublocations (name, state_id, account_id, status, owner_id, about, logo_url, noaa_station_id)
	                   VALUES ('Staff Pending', $1, $2, 'pending', 'alice', 'Copy', '/logos/x.png', 'none') RETURNING sublocation_id`, state, a)
	approvedLoc := one(`INSERT INTO sublocations (name, state_id, visibility) VALUES ('Staff Approved', $1, 'private') RETURNING sublocation_id`, state)
	camera := func(title, status string, sub *int32, account *int32) int32 {
		return one(`INSERT INTO videos (title, src, state_id, sublocation_id, account_id, status, owner_id)
		            VALUES ($1, 'https://example.test/x.m3u8', $2, $3, $4, $5, 'alice') RETURNING video_id`, title, state, sub, account, status)
	}
	c1 := camera("s1", "pending", &pendingLoc, &a)
	c2 := camera("s2", "active", &approvedLoc, nil)
	c3 := camera("s3", "pending", nil, &a)
	if _, err := q.SetVideoProjection(ctx, db.SetVideoProjectionParams{VideoID: c2, Projection: []byte(`{"profile":"axis-p3807-pve"}`)}); err != nil {
		t.Fatalf("projection: %v", err)
	}

	// Cameras: the status filter, and the staff columns.
	pending := pgtype.Text{String: "pending", Valid: true}
	cams, err := q.ListCamerasV1(ctx, db.ListCamerasV1Params{Status: pending, AfterID: c1 - 1, RowLimit: 100})
	if err != nil {
		t.Fatalf("pending cameras: %v", err)
	}
	ids := []int32{}
	for _, c := range cams {
		ids = append(ids, c.VideoID)
	}
	if !slices.Equal(ids, []int32{c1, c3}) {
		t.Errorf("pending cameras = %v, want %v", ids, []int32{c1, c3})
	}
	if c := cams[0]; c.SublocationStatus != "pending" || c.OwnerID != "alice" || c.Projection != nil {
		t.Errorf("camera columns: %+v", c)
	}
	if c := cams[1]; c.SublocationStatus != "" || c.SublocationVisibility != "" {
		t.Errorf("a camera with no location: %+v", c)
	}
	cams, err = q.ListCamerasV1(ctx, db.ListCamerasV1Params{CameraID: &c2, RowLimit: 1})
	if err != nil || len(cams) != 1 {
		t.Fatalf("one camera: %v %v", cams, err)
	}
	if c := cams[0]; string(c.Projection) != `{"profile": "axis-p3807-pve"}` && string(c.Projection) != `{"profile":"axis-p3807-pve"}` ||
		c.SublocationStatus != "approved" || c.SublocationVisibility != "private" {
		t.Errorf("camera with a projection: %+v (%s)", c, c.Projection)
	}

	// Locations: the status filter, and the staff columns.
	locs, err := q.ListLocationsV1(ctx, db.ListLocationsV1Params{Status: pending, AfterID: pendingLoc - 1, RowLimit: 100})
	if err != nil || len(locs) != 1 || locs[0].SublocationID != pendingLoc {
		t.Fatalf("pending locations: %+v %v", locs, err)
	}
	if l := locs[0]; l.OwnerID != "alice" || l.About != "Copy" || l.LogoUrl != "/logos/x.png" || l.HeroKind != "video" ||
		l.NoaaStationID != "none" || l.UsgsSiteID != "" {
		t.Errorf("location columns: %+v", l)
	}

	// Accounts: by id (not by name), paged, with counts.
	accounts, err := q.ListAccountsStaffV1(ctx, db.ListAccountsStaffV1Params{AfterID: a - 1, RowLimit: 100})
	if err != nil || len(accounts) != 2 || accounts[0].AccountID != a || accounts[1].AccountID != b {
		t.Fatalf("accounts: %+v %v", accounts, err)
	}
	if r := accounts[0]; r.MemberCount != 1 || r.SublocationCount != 1 || r.VideoCount != 2 || r.PersonalOwnerID.Valid || r.ApiAccess {
		t.Errorf("account counts: %+v", r)
	}
	if page, _ := q.ListAccountsStaffV1(ctx, db.ListAccountsStaffV1Params{AfterID: a - 1, RowLimit: 1}); len(page) != 1 || page[0].AccountID != a {
		t.Errorf("first page: %+v", page)
	}
	if page, _ := q.ListAccountsStaffV1(ctx, db.ListAccountsStaffV1Params{AfterID: a, RowLimit: 100}); len(page) != 1 || page[0].AccountID != b {
		t.Errorf("second page: %+v", page)
	}
	if only, _ := q.ListAccountsStaffV1(ctx, db.ListAccountsStaffV1Params{AccountID: &b, RowLimit: 1}); len(only) != 1 || only[0].Name != "Abe Staff Co" {
		t.Errorf("one account: %+v", only)
	}

	// States: every location and camera counted, whatever its status.
	states, err := q.ListStatesStaffV1(ctx, &state)
	if err != nil || len(states) != 1 {
		t.Fatalf("one state: %+v %v", states, err)
	}
	if s := states[0]; s.LocationCount != 2 || s.CameraCount != 3 || s.About != "About it" || !s.Upcoming || s.Slug == "" || s.HeroKind != "video" {
		t.Errorf("state: %+v", s)
	}
	all, err := q.ListStatesStaffV1(ctx, nil)
	if err != nil || len(all) == 0 {
		t.Fatalf("states: %v", err)
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].Name > all[i].Name {
			t.Errorf("states are not in name order: %q before %q", all[i-1].Name, all[i].Name)
		}
	}

	// Deleting a state takes its locations and cameras with it.
	if n, err := q.DeleteStateByID(ctx, state); err != nil || n != 1 {
		t.Fatalf("delete state: %d %v", n, err)
	}
	if n, _ := q.DeleteStateByID(ctx, state); n != 0 {
		t.Errorf("deleting twice removed %d rows", n)
	}
	if left, _ := q.ListCamerasV1(ctx, db.ListCamerasV1Params{CameraID: &c1, RowLimit: 1}); len(left) != 0 {
		t.Errorf("a camera outlived its state")
	}
}
