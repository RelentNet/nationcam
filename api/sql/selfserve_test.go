package sql

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// TestAutoApprovedPrivateReachesNoPublicSurface is the safety net under the
// review rule (DAN-627): a paying account's private location and camera are
// stored approved/active with no review, so nothing but their visibility
// keeps them off the public site. It inserts them exactly as the API does
// (the rows plans.Creation answers, through the queries the API uses), then
// runs every public query and asserts they never appear, while a member of
// the account can play the camera at once and a non-member cannot.
//
// It also checks what goes with the rule: the staff visibility switch needs
// confirm_unreviewed for such a row and clears the flag, an unreviewed
// location licenses no embed host, the "new private cameras" filter, the
// account-creation counts, and that rows from before have the flag off.
//
// Set TEST_DATABASE_URL to run it (see TestVideoSlugs). Everything runs in one
// transaction that is rolled back.
func TestAutoApprovedPrivateReachesNoPublicSurface(t *testing.T) {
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
			t.Fatalf("apply schema (pass %d): %v", i+1, err)
		}
	}
	q := db.New(tx)

	stateID := scalar[int32](t, ctx, tx, `INSERT INTO states (name) VALUES ('Selfserve State') RETURNING state_id`)

	// A reviewed public place with a public camera, from before: the control.
	openSub := insertSublocation(t, ctx, tx, stateID, "Open Yard")
	pub := scalar[int32](t, ctx, tx,
		`INSERT INTO videos (title, src, state_id, sublocation_id, status)
		 VALUES ('pub', 'https://s.example/memfs/pub.m3u8', $1, $2, 'active') RETURNING video_id`, stateID, openSub)
	if scalar[bool](t, ctx, tx, `SELECT auto_approved FROM videos WHERE video_id = $1`, pub) ||
		scalar[bool](t, ctx, tx, `SELECT auto_approved FROM sublocations WHERE sublocation_id = $1`, openSub) {
		t.Fatal("a row from before is auto_approved")
	}

	// ── A company account a customer makes, and the creation counts ──
	since := time.Now().Add(-24 * time.Hour)
	acct, err := q.CreateCompanyAccount(ctx, db.CreateCompanyAccountParams{Name: "Acme Builders", CreatedBy: "m1", BillingStatus: plans.StatusUnpaid})
	if err != nil {
		t.Fatalf("CreateCompanyAccount: %v", err)
	}
	if got := scalar[string](t, ctx, tx, `SELECT billing_status FROM accounts WHERE account_id = $1`, acct); got != plans.StatusUnpaid {
		t.Errorf("billing_status = %q, want unpaid", got)
	}
	exemptAcct, err := q.CreateCompanyAccount(ctx, db.CreateCompanyAccountParams{Name: "No Plan Co", CreatedBy: "m1", BillingStatus: plans.StatusExempt})
	if err != nil {
		t.Fatalf("CreateCompanyAccount (exempt): %v", err)
	}
	// Someone's personal account and another person's company never count.
	exec(t, ctx, tx, `INSERT INTO accounts (name, personal_owner_id, created_by) VALUES ('Personal', 'm1', 'm1')`)
	if _, err := q.CreateCompanyAccount(ctx, db.CreateCompanyAccountParams{Name: "Other", CreatedBy: "m2", BillingStatus: plans.StatusUnpaid}); err != nil {
		t.Fatal(err)
	}
	counts := func() db.CountAccountsCreatedByRow {
		t.Helper()
		n, err := q.CountAccountsCreatedBy(ctx, db.CountAccountsCreatedByParams{CreatedBy: "m1", Since: since})
		if err != nil {
			t.Fatalf("CountAccountsCreatedBy: %v", err)
		}
		return n
	}
	if n := counts(); n.Idle != 2 || n.Recent != 2 {
		t.Errorf("counts = %+v, want 2 idle (one unpaid, one exempt with no plan) and 2 recent", n)
	}
	// Staff mark it paid by invoice, on a plan: no longer idle, still recent.
	exec(t, ctx, tx, `UPDATE accounts SET plan = 'pro', billing_status = 'active', billing_source = 'invoice', camera_seats = 2 WHERE account_id = $1`, acct)
	exec(t, ctx, tx, `UPDATE accounts SET plan = 'essential' WHERE account_id = $1`, exemptAcct)
	if n := counts(); n.Idle != 0 || n.Recent != 2 {
		t.Errorf("counts after payment = %+v, want 0 idle and 2 recent", n)
	}
	if n, err := q.CountAccountsCreatedBy(ctx, db.CountAccountsCreatedByParams{CreatedBy: "m1", Since: time.Now().Add(time.Hour)}); err != nil || n.Recent != 0 {
		t.Errorf("recent since the future = %+v, %v", n, err)
	}
	plan, err := q.GetAccountPlan(ctx, acct)
	if err != nil || plan.Personal || plan.CameraSeats == nil || *plan.CameraSeats != 2 {
		t.Fatalf("GetAccountPlan = %+v, %v", plan, err)
	}
	if err := q.AddAccountMember(ctx, db.AddAccountMemberParams{AccountID: acct, UserID: "m1", Role: "admin", AllCameras: true}); err != nil {
		t.Fatal(err)
	}

	// ── The rows the review rule stores, through the API's own queries ──
	rule := plans.Creating(plans.Account{HasAccount: true, Plan: &plan.Plan.String, Status: plan.BillingStatus}, plan.Personal, plan.CameraSeats,
		plans.Limits{MaxCameras: 10, CamerasPerDay: 5}, time.Now())
	if !rule.Paid || rule.Limits.MaxCameras != 2 {
		t.Fatalf("rule = %+v", rule)
	}
	locRow, refusal := rule.Location("")
	if refusal != "" {
		t.Fatal(refusal)
	}
	autoSub, err := q.CreateOwnerSublocation(ctx, db.CreateOwnerSublocationParams{
		Name: "Tower Crane", StateID: stateID, OwnerID: "m1", AccountID: &acct, HostUrl: "https://unreviewed.example",
		Status: locRow.Status, Visibility: locRow.Visibility, AutoApproved: locRow.AutoApproved,
	})
	if err != nil {
		t.Fatalf("CreateOwnerSublocation: %v", err)
	}
	doomedSub, err := q.CreateOwnerSublocation(ctx, db.CreateOwnerSublocationParams{
		Name: "Doomed Site", StateID: stateID, OwnerID: "m1", AccountID: &acct,
		Status: locRow.Status, Visibility: locRow.Visibility, AutoApproved: locRow.AutoApproved,
	})
	if err != nil {
		t.Fatal(err)
	}
	camRow := rule.Camera(locRow.Visibility, locRow.Status)
	newCam := func(title string, sub int32) int32 {
		t.Helper()
		id, err := q.CreateOwnerVideo(ctx, db.CreateOwnerVideoParams{
			Title: title, Src: "https://s.example/memfs/" + title + ".m3u8", Type: "application/x-mpegURL",
			StateID: stateID, SublocationID: &sub, OwnerID: "m1", AccountID: &acct, CreatedBy: "m1",
			StreamID: pgtype.Text{String: title, Valid: true},
			Status:   camRow.Status, Visibility: camRow.Visibility, AutoApproved: camRow.AutoApproved,
		})
		if err != nil {
			t.Fatalf("CreateOwnerVideo %q: %v", title, err)
		}
		return id
	}
	auto := newCam("crane-cam", autoSub)
	orphan := newCam("orphan-cam", doomedSub)
	// A camera's location is ON DELETE SET NULL: the camera must be private
	// on its own setting, or losing its location would publish it.
	exec(t, ctx, tx, `DELETE FROM sublocations WHERE sublocation_id = $1`, doomedSub)
	if got := scalar[*int32](t, ctx, tx, `SELECT sublocation_id FROM videos WHERE video_id = $1`, orphan); got != nil {
		t.Fatalf("orphan still has location %d", *got)
	}

	for _, id := range []int32{auto, orphan} {
		var status, vis string
		var flag bool
		if err := tx.QueryRow(ctx, `SELECT status, visibility, auto_approved FROM videos WHERE video_id = $1`, id).Scan(&status, &vis, &flag); err != nil {
			t.Fatal(err)
		}
		if status != "active" || vis != "private" || !flag {
			t.Errorf("camera %d stored as %s/%s/auto=%v, want active/private/true", id, status, vis, flag)
		}
	}
	{
		var status, vis string
		var flag bool
		if err := tx.QueryRow(ctx, `SELECT status, visibility, auto_approved FROM sublocations WHERE sublocation_id = $1`, autoSub).Scan(&status, &vis, &flag); err != nil {
			t.Fatal(err)
		}
		if status != "approved" || vis != "private" || !flag {
			t.Errorf("location stored as %s/%s/auto=%v, want approved/private/true", status, vis, flag)
		}
	}

	// Things that point at the unreviewed rows: an event at the location, one
	// naming the camera, a published note about the camera.
	soon := time.Now().Add(24 * time.Hour)
	hiddenEvent := scalar[int32](t, ctx, tx, `INSERT INTO events (title, starts_at, sublocation_id, video_id) VALUES ('topping out', $1, $2, $3) RETURNING event_id`, soon, autoSub, auto)
	postID := scalar[int32](t, ctx, tx,
		`INSERT INTO posts (title, slug, video_id, status, published_at) VALUES ('Crane note', 'crane-note-dan627', $1, 'published', now()) RETURNING post_id`, auto)
	orphanPost := scalar[int32](t, ctx, tx,
		`INSERT INTO posts (title, slug, video_id, status, published_at) VALUES ('Orphan note', 'orphan-note-dan627', $1, 'published', now()) RETURNING post_id`, orphan)

	slugOf := func(id int32) string {
		return scalar[string](t, ctx, tx, `SELECT slug FROM videos WHERE video_id = $1`, id)
	}

	// publicSurfaces runs every public query and fails for each one that
	// shows a camera in hiddenCams (or, with hiddenLoc, the unreviewed place),
	// or that lost the control camera.
	publicSurfaces := func(stage string, hiddenCams []int32, hiddenLoc bool) {
		t.Helper()
		check := func(name string, ids []int32) {
			t.Helper()
			for _, id := range hiddenCams {
				if slices.Contains(ids, id) {
					t.Errorf("%s: %s shows unreviewed camera %d", stage, name, id)
				}
			}
			if !slices.Contains(ids, pub) {
				t.Errorf("%s: %s lost the public camera", stage, name)
			}
		}
		all, _ := q.ListVideos(ctx)
		check("ListVideos (the list, the sitemap, search)", videoIDs(all, func(r db.ListVideosRow) int32 { return r.VideoID }))
		byState, _ := q.ListVideosByState(ctx, stateID)
		check("ListVideosByState", videoIDs(byState, func(r db.ListVideosByStateRow) int32 { return r.VideoID }))
		byViews, _ := q.ListVideosByViews(ctx)
		check("ListVideosByViews (popular)", videoIDs(byViews, func(r db.ListVideosByViewsRow) int32 { return r.VideoID }))
		byCreated, _ := q.ListVideosByCreated(ctx)
		check("ListVideosByCreated (newest)", videoIDs(byCreated, func(r db.ListVideosByCreatedRow) int32 { return r.VideoID }))
		// Related to the public camera's neighbours, and to an unscoped camera of the state.
		for _, sub := range []*int32{&openSub, nil} {
			related, _ := q.ListRelatedVideos(ctx, db.ListRelatedVideosParams{VideoID: -1, SublocationID: sub, StateID: stateID})
			check("ListRelatedVideos", videoIDs(related, func(r db.ListRelatedVideosRow) int32 { return r.VideoID }))
		}
		for _, sort := range []string{"", "popular", "newest"} {
			rows, err := q.ListPublicCamerasV1(ctx, db.ListPublicCamerasV1Params{StateID: &stateID, Sort: sort, RowLimit: 1000})
			if err != nil {
				t.Fatalf("ListPublicCamerasV1: %v", err)
			}
			check("ListPublicCamerasV1 sort="+sort, videoIDs(rows, func(r db.ListPublicCamerasV1Row) int32 { return r.VideoID }))
		}
		for _, id := range hiddenCams {
			for _, subSlug := range []string{"tower-crane", ""} {
				if _, err := q.GetVideoBySlug(ctx, db.GetVideoBySlugParams{StateSlug: "selfserve-state", SublocationSlug: subSlug, Slug: slugOf(id)}); !errors.Is(err, pgx.ErrNoRows) {
					t.Errorf("%s: GetVideoBySlug(%d, %q) = %v, want no row (page, embed, frames, snapshot.jpg, stream.m3u8)", stage, id, subSlug, err)
				}
			}
			if _, err := q.GetPublicVideoSource(ctx, id); !errors.Is(err, pgx.ErrNoRows) {
				t.Errorf("%s: GetPublicVideoSource(%d) = %v, want no row (the public poster)", stage, id, err)
			}
			if p, err := q.GetVideoArchiveOwner(ctx, id); err != nil || !p.Private {
				t.Errorf("%s: GetVideoArchiveOwner(%d) = %+v, %v; /snapshots must 404 for it", stage, id, p, err)
			}
			// An event (staff write those) at a hidden place is not listed;
			// at a public place it is, without naming the hidden camera.
			rows, _ := q.ListUpcomingEventsByVideo(ctx, db.ListUpcomingEventsByVideoParams{VideoID: &id, Limit: 3})
			if hiddenLoc && len(rows) != 0 {
				t.Errorf("%s: ListUpcomingEventsByVideo(%d) = %d rows", stage, id, len(rows))
			}
			for _, e := range rows {
				if e.VideoTitle != "" || e.VideoSlug != "" {
					t.Errorf("%s: ListUpcomingEventsByVideo names unreviewed camera %d: %+v", stage, id, e)
				}
			}
		}
		if hiddenLoc {
			if rows, _ := q.ListVideosBySublocation(ctx, &autoSub); len(rows) != 0 {
				t.Errorf("%s: ListVideosBySublocation(unreviewed place) = %d rows", stage, len(rows))
			}
			if _, err := q.GetSublocationBySlug(ctx, "tower-crane"); !errors.Is(err, pgx.ErrNoRows) {
				t.Errorf("%s: GetSublocationBySlug = %v, want no row (weather, conditions, lightning, alerts)", stage, err)
			}
			slug := pgtype.Text{String: "tower-crane", Valid: true}
			if rows, _ := q.ListPublicLocationsV1(ctx, db.ListPublicLocationsV1Params{Slug: slug}); len(rows) != 0 {
				t.Errorf("%s: ListPublicLocationsV1(slug) = %d rows", stage, len(rows))
			}
			if rows, _ := q.ListUpcomingEventsBySublocation(ctx, db.ListUpcomingEventsBySublocationParams{SublocationID: autoSub, Limit: 3}); len(rows) != 0 {
				t.Errorf("%s: ListUpcomingEventsBySublocation = %d rows", stage, len(rows))
			}
			events, _ := q.ListUpcomingEvents(ctx)
			for _, e := range events {
				if e.EventID == hiddenEvent {
					t.Errorf("%s: ListUpcomingEvents shows the event at the unreviewed place", stage)
				}
			}
			hosts, _ := q.ListLicensedHostURLs(ctx)
			if slices.Contains(hosts, "https://unreviewed.example") {
				t.Errorf("%s: an unreviewed location's host_url is a licensed embed host", stage)
			}
		}
		if slices.Contains(hiddenCams, auto) {
			events, _ := q.ListUpcomingEvents(ctx)
			for _, e := range events {
				if e.EventID == hiddenEvent && (e.VideoTitle != "" || e.VideoSlug != "") {
					t.Errorf("%s: ListUpcomingEvents names the unreviewed camera: %+v", stage, e)
				}
			}
		}
		// Counts and first_src never count an unreviewed camera.
		subs, _ := q.ListSublocationsByState(ctx, stateID)
		for _, s := range subs {
			if hiddenLoc && s.SublocationID == autoSub {
				t.Errorf("%s: ListSublocationsByState shows the unreviewed place", stage)
			}
			if s.SublocationID == openSub && (s.VideoCount != 1 || s.FirstSrc != "https://s.example/memfs/pub.m3u8") {
				t.Errorf("%s: open place count %d first_src %q", stage, s.VideoCount, s.FirstSrc)
			}
		}
		locs, _ := q.ListPublicLocationsV1(ctx, db.ListPublicLocationsV1Params{StateID: &stateID})
		for _, l := range locs {
			if hiddenLoc && l.SublocationID == autoSub {
				t.Errorf("%s: ListPublicLocationsV1 shows the unreviewed place", stage)
			}
			if l.SublocationID == autoSub && slices.Contains(hiddenCams, auto) && (l.CameraCount != 0 || l.FirstSrc != "" || l.FirstCameraID != 0) {
				t.Errorf("%s: the place counts or shows its unreviewed camera: %+v", stage, l)
			}
		}
		if len(hiddenCams) == 2 {
			if st, err := q.GetStateBySlug(ctx, "selfserve-state"); err != nil || st.VideoCount != 1 {
				t.Errorf("%s: GetStateBySlug video_count = %d, %v; want 1", stage, st.VideoCount, err)
			}
			states, _ := q.ListStates(ctx)
			for _, s := range states {
				if s.StateID == stateID && s.VideoCount != 1 {
					t.Errorf("%s: ListStates video_count = %d, want 1", stage, s.VideoCount)
				}
			}
		}
		posts, _ := q.ListPublishedPosts(ctx, db.ListPublishedPostsParams{Limit: 1000, Offset: 0})
		for _, p := range posts {
			named := p.VideoSlug != "" || p.VideoTitle != "" || p.SublocationSlug != ""
			if named && ((p.PostID == postID && slices.Contains(hiddenCams, auto)) || (p.PostID == orphanPost && slices.Contains(hiddenCams, orphan))) {
				t.Errorf("%s: ListPublishedPosts names an unreviewed camera: %+v", stage, p)
			}
		}
		for slug, cam := range map[string]int32{"crane-note-dan627": auto, "orphan-note-dan627": orphan} {
			if p, err := q.GetPublishedPostBySlug(ctx, slug); err != nil {
				t.Errorf("%s: GetPublishedPostBySlug(%s): %v", stage, slug, err)
			} else if slices.Contains(hiddenCams, cam) && (p.VideoSlug != "" || p.VideoTitle != "" || p.SublocationSlug != "") {
				t.Errorf("%s: GetPublishedPostBySlug names an unreviewed camera: %+v", stage, p)
			}
		}
	}
	publicSurfaces("as created", []int32{auto, orphan}, true)

	// ── Its members watch it at once; nobody else does ──
	for _, id := range []int32{auto, orphan} {
		src, err := q.GetPlayableVideoSource(ctx, id)
		if err != nil || !src.Private {
			t.Errorf("GetPlayableVideoSource(%d) = %+v, %v; want a playable private camera", id, src, err)
		}
		if m, err := q.GetMemberVideoAccess(ctx, db.GetMemberVideoAccessParams{VideoID: id, UserID: "m1"}); err != nil || m.Role != "admin" {
			t.Errorf("member access to %d = %+v, %v", id, m, err)
		}
		if _, err := q.GetMemberVideoAccess(ctx, db.GetMemberVideoAccessParams{VideoID: id, UserID: "stranger"}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("a non-member's access to %d = %v, want no row", id, err)
		}
	}
	// And it is photographed like any private camera.
	sources, _ := q.ListArchiveSources(ctx)
	captured := videoIDs(sources, func(r db.ListArchiveSourcesRow) int32 { return r.VideoID })
	if !slices.Contains(captured, auto) || !slices.Contains(captured, orphan) {
		t.Errorf("ListArchiveSources = %v, want the two private cameras in it", captured)
	}

	// ── Staff see what went live unreviewed ──
	unreviewed, err := q.ListCamerasV1(ctx, db.ListCamerasV1Params{Unreviewed: true, RowLimit: 100})
	if err != nil {
		t.Fatalf("ListCamerasV1: %v", err)
	}
	if got := videoIDs(unreviewed, func(r db.ListCamerasV1Row) int32 { return r.VideoID }); !slices.Equal(got, []int32{auto, orphan}) {
		t.Errorf("unreviewed cameras = %v, want %v", got, []int32{auto, orphan})
	}
	everyCam, _ := q.ListCamerasV1(ctx, db.ListCamerasV1Params{RowLimit: 100})
	for _, c := range everyCam {
		if c.AutoApproved != (c.VideoID == auto || c.VideoID == orphan) {
			t.Errorf("ListCamerasV1 auto_approved wrong for %d", c.VideoID)
		}
	}
	locs, _ := q.ListLocationsV1(ctx, db.ListLocationsV1Params{RowLimit: 100})
	for _, l := range locs {
		if l.AutoApproved != (l.SublocationID == autoSub) {
			t.Errorf("ListLocationsV1 auto_approved wrong for %d", l.SublocationID)
		}
	}
	if owner, err := q.GetSublocationForOwner(ctx, autoSub); err != nil || owner.Visibility != "private" || owner.Status != "approved" {
		t.Errorf("GetSublocationForOwner = %+v, %v", owner, err)
	}

	// ── Going public is the review: it must be confirmed, per row ──
	if n, err := q.SetVideoVisibility(ctx, db.SetVideoVisibilityParams{VideoID: auto, Visibility: "public"}); err != nil || n != 0 {
		t.Errorf("unconfirmed SetVideoVisibility(public) = %d, %v; want 0 rows", n, err)
	}
	if flag, err := q.IsVideoUnreviewed(ctx, auto); err != nil || !flag {
		t.Errorf("IsVideoUnreviewed = %v, %v", flag, err)
	}
	if _, err := q.IsVideoUnreviewed(ctx, -1); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("IsVideoUnreviewed(missing) = %v", err)
	}
	if n, err := q.SetSublocationVisibility(ctx, db.SetSublocationVisibilityParams{SublocationID: autoSub, Visibility: "public"}); err != nil || n != 0 {
		t.Errorf("unconfirmed SetSublocationVisibility(public) = %d, %v; want 0 rows", n, err)
	}
	// Private to private needs nothing and keeps the flag.
	if n, _ := q.SetVideoVisibility(ctx, db.SetVideoVisibilityParams{VideoID: auto, Visibility: "private"}); n != 1 {
		t.Errorf("SetVideoVisibility(private) on an unreviewed camera = %d rows", n)
	}
	if flag, _ := q.IsVideoUnreviewed(ctx, auto); !flag {
		t.Error("setting private cleared the flag")
	}
	publicSurfaces("after two unconfirmed attempts", []int32{auto, orphan}, true)

	// The location is confirmed public: it shows, its camera still does not.
	if n, err := q.SetSublocationVisibility(ctx, db.SetSublocationVisibilityParams{SublocationID: autoSub, Visibility: "public", ConfirmUnreviewed: true}); err != nil || n != 1 {
		t.Fatalf("confirmed SetSublocationVisibility = %d, %v", n, err)
	}
	if flag, _ := q.IsSublocationUnreviewed(ctx, autoSub); flag {
		t.Error("the location is still unreviewed after a confirmed publish")
	}
	publicSurfaces("location public, camera not", []int32{auto, orphan}, false)
	if hosts, _ := q.ListLicensedHostURLs(ctx); !slices.Contains(hosts, "https://unreviewed.example") {
		t.Error("a reviewed, public location's host is not licensed")
	}

	// The camera is confirmed too: now, and only now, it is public.
	if n, err := q.SetVideoVisibility(ctx, db.SetVideoVisibilityParams{VideoID: auto, Visibility: "public", ConfirmUnreviewed: true}); err != nil || n != 1 {
		t.Fatalf("confirmed SetVideoVisibility = %d, %v", n, err)
	}
	if flag, _ := q.IsVideoUnreviewed(ctx, auto); flag {
		t.Error("the camera is still unreviewed after a confirmed publish")
	}
	all, _ := q.ListVideos(ctx)
	ids := videoIDs(all, func(r db.ListVideosRow) int32 { return r.VideoID })
	if !slices.Contains(ids, auto) || slices.Contains(ids, orphan) {
		t.Errorf("after review ListVideos = %v, want %d in it and %d not", ids, auto, orphan)
	}
	publicSurfaces("one camera reviewed", []int32{orphan}, false)
	// A reviewed row needs no confirmation again.
	if n, _ := q.SetVideoVisibility(ctx, db.SetVideoVisibilityParams{VideoID: auto, Visibility: "private"}); n != 1 {
		t.Error("could not make a reviewed camera private")
	}
	if n, _ := q.SetVideoVisibility(ctx, db.SetVideoVisibilityParams{VideoID: auto, Visibility: "public"}); n != 1 {
		t.Error("a reviewed camera needed confirm_unreviewed again")
	}

	// ── Invitations waiting on an account ──
	mk := func(hash string, expires time.Time) int32 {
		t.Helper()
		id, err := q.CreateInvite(ctx, db.CreateInviteParams{AccountID: acct, TokenHash: hash, Role: "viewer", AllCameras: true,
			VideoIds: []int32{}, CreatedBy: "m1", ExpiresAt: expires})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	mk("hash-live", time.Now().Add(time.Hour))
	mk("hash-expired", time.Now().Add(-time.Hour))
	used := mk("hash-used", time.Now().Add(time.Hour))
	if _, err := q.MarkInviteAccepted(ctx, db.MarkInviteAcceptedParams{InviteID: used, AcceptedBy: "m9"}); err != nil {
		t.Fatal(err)
	}
	if n, err := q.CountPendingInvites(ctx, acct); err != nil || n != 1 {
		t.Errorf("CountPendingInvites = %d, %v; want 1", n, err)
	}
}
