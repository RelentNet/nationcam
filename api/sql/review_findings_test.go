package sql

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// TestSeatsAndReviewBlocks checks the review findings of DAN-627 at the SQL
// level: which cameras count against an account's seats, the job's stamp and
// its clearing, the review blocks, and the columns the create paths write.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestSeatsAndReviewBlocks(t *testing.T) {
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
	for i := 0; i < 2; i++ { // idempotent
		if _, err := tx.Exec(ctx, Schema); err != nil {
			t.Fatalf("apply schema (%d): %v", i+1, err)
		}
	}
	q := db.New(tx)
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

	stateID := scalar[int32](t, ctx, tx, `INSERT INTO states (name) VALUES ('Seats State') RETURNING state_id`)
	account := func(name, status string, seats int32) int32 {
		t.Helper()
		id, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: name, CreatedBy: "staff"})
		if err != nil {
			t.Fatalf("create account: %v", err)
		}
		arg := db.SetAccountBillingParams{AccountID: id, BillingStatus: status}
		if seats > 0 {
			arg.CameraSeats = &seats
		}
		if status != "exempt" && status != "unpaid" {
			arg.BillingSource = text("invoice")
		}
		if status == "frozen" {
			arg.HoldEndsAt = pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}
		}
		if _, err := q.SetAccountBilling(ctx, arg); err != nil {
			t.Fatalf("set billing: %v", err)
		}
		return id
	}
	location := func(acct int32, name, visibility string) int32 {
		t.Helper()
		return scalar[int32](t, ctx, tx, `INSERT INTO sublocations (name, state_id, account_id, visibility) VALUES ($1, $2, $3, $4) RETURNING sublocation_id`,
			name, stateID, acct, visibility)
	}
	seq := 0
	camera := func(acct, loc int32, status, visibility string) int32 {
		t.Helper()
		seq++
		return scalar[int32](t, ctx, tx, `INSERT INTO videos (title, src, state_id, sublocation_id, account_id, status, visibility, stream_id, created_at)
			VALUES ($1, 'x', $2, $3, $4, $5, $6, $7, now() - make_interval(hours => $8)) RETURNING video_id`,
			fmt.Sprintf("Cam %d", seq), stateID, loc, acct, status, visibility, fmt.Sprintf("s%d", seq), 1000-seq)
	}

	// Defaults for an account that existed before.
	paid := account("Paid", "active", 2)
	b, err := q.GetAccountBilling(ctx, paid)
	if err != nil || b.AlwaysReview || b.OverSeatsSince.Valid || b.SeatCameras != 0 {
		t.Fatalf("a new account: %+v %v", b, err)
	}

	// ── What counts against the seats ───────────────────────────
	priv, pub := location(paid, "Private Yard", "private"), location(paid, "Public Street", "public")
	a := camera(paid, priv, "active", "private")
	viaLoc := camera(paid, priv, "active", "public") // private through its location
	paused := camera(paid, pub, "paused", "private") // private itself, at a public location
	camera(paid, pub, "active", "public")            // public: never counts
	camera(paid, priv, "pending", "private")
	camera(paid, priv, "rejected", "private")
	camera(paid, priv, "inactive", "private")
	want := []int32{a, viaLoc, paused}
	rows, err := q.ListAccountSeatCameras(ctx, paid)
	if err != nil || !slices.Equal(videoIDs(rows, func(r db.ListAccountSeatCamerasRow) int32 { return r.VideoID }), want) {
		t.Fatalf("seat cameras = %+v %v, want %v (oldest first)", rows, err, want)
	}
	if plan, err := q.GetAccountPlan(ctx, paid); err != nil || plan.SeatCameras != 3 || plan.AlwaysReview {
		t.Errorf("GetAccountPlan: %+v %v", plan, err)
	}
	if b, _ := q.GetAccountBilling(ctx, paid); b.SeatCameras != 3 || !billing.SeatsOfBilling(b).Over() {
		t.Errorf("GetAccountBilling: seat_cameras %d", b.SeatCameras)
	}
	staff, err := q.ListAccountsStaffV1(ctx, db.ListAccountsStaffV1Params{AccountID: &paid, RowLimit: 1})
	if err != nil || len(staff) != 1 || staff[0].SeatCameras != 3 || staff[0].OverSeatsSince.Valid {
		t.Errorf("ListAccountsStaffV1: %+v %v", staff, err)
	}
	// The pure rule and the SQL agree on which are beyond the seats.
	cams := make([]plans.SeatCamera, len(rows))
	for i, r := range rows {
		cams[i] = plans.SeatCamera{ID: r.VideoID, CreatedAt: r.CreatedAt}
	}
	if over := plans.OverSeats(2, cams); !slices.Equal(over, []int32{paused}) {
		t.Errorf("beyond the seats = %v, want the newest (%d)", over, paused)
	}

	// ── The job's stamp ─────────────────────────────────────────
	// Not marked: within its seats; exempt, unpaid, frozen whatever their
	// number; no seats recorded; a person's own account.
	within := account("Within", "active", 5)
	camera(within, location(within, "W", "private"), "active", "private")
	for _, st := range []string{"exempt", "unpaid", "frozen"} {
		id := account("Not counted "+st, st, 1)
		l := location(id, "L "+st, "private")
		camera(id, l, "active", "private")
		camera(id, l, "active", "private")
	}
	noSeats := account("No seats", "active", 0)
	l := location(noSeats, "NS", "private")
	camera(noSeats, l, "active", "private")
	personal, err := q.CreatePersonalAccount(ctx, "seat-person")
	if err != nil {
		t.Fatal(err)
	}
	exec(t, ctx, tx, `UPDATE accounts SET billing_status = 'active', billing_source = 'invoice', camera_seats = 1 WHERE account_id = $1`, personal)
	pl := location(personal, "P", "private")
	camera(personal, pl, "active", "private")
	camera(personal, pl, "active", "private")

	t1 := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	marked, err := q.MarkAccountsOverSeats(ctx, t1)
	if err != nil || !slices.Equal(marked, []int32{paid}) {
		t.Fatalf("MarkAccountsOverSeats = %v %v, want only %d", marked, err, paid)
	}
	// Seen again later: the stamp keeps its first time.
	if again, err := q.MarkAccountsOverSeats(ctx, t1.Add(time.Hour)); err != nil || len(again) != 0 {
		t.Errorf("marked again: %v %v", again, err)
	}
	if b, _ := q.GetAccountBilling(ctx, paid); !b.OverSeatsSince.Time.Equal(t1) {
		t.Errorf("over_seats_since = %v", b.OverSeatsSince)
	}
	if cleared, err := q.ClearAccountsWithinSeats(ctx); err != nil || len(cleared) != 0 {
		t.Errorf("cleared while still over: %v %v", cleared, err)
	}
	for cutoff, want := range map[time.Time][]int32{t1.Add(-time.Second): {}, t1: {paid}, t1.Add(time.Hour): {paid}} {
		if due, err := q.ListAccountsSeatsDue(ctx, cutoff); err != nil || !slices.Equal(due, want) {
			t.Errorf("ListAccountsSeatsDue(%v) = %v %v, want %v", cutoff, due, err, want)
		}
	}
	stream, err := q.GetCameraStream(ctx, paused)
	if err != nil || stream.CameraSeats == nil || *stream.CameraSeats != 2 || !stream.OverSeatsSince.Time.Equal(t1) || stream.Personal || !stream.Private {
		t.Errorf("GetCameraStream: %+v %v", stream, err)
	}
	// A camera with no account still reads.
	orphan := scalar[int32](t, ctx, tx, `INSERT INTO videos (title, src, state_id) VALUES ('Orphan', 'x', $1) RETURNING video_id`, stateID)
	if s, err := q.GetCameraStream(ctx, orphan); err != nil || s.Personal || s.OverSeatsSince.Valid || s.CameraSeats != nil {
		t.Errorf("GetCameraStream of a camera with no account: %+v %v", s, err)
	}
	// Back within: a camera is removed (deleting is the owner's, never the job's).
	exec(t, ctx, tx, `DELETE FROM videos WHERE video_id = $1`, a)
	if cleared, err := q.ClearAccountsWithinSeats(ctx); err != nil || !slices.Equal(cleared, []int32{paid}) {
		t.Fatalf("ClearAccountsWithinSeats = %v %v", cleared, err)
	}
	if b, _ := q.GetAccountBilling(ctx, paid); b.OverSeatsSince.Valid {
		t.Error("the stamp was not cleared")
	}
	// Over, then frozen: seats are not counted for a frozen account, so the
	// stamp goes (its cameras are all off anyway).
	camera(paid, priv, "active", "private")
	if marked, _ := q.MarkAccountsOverSeats(ctx, t1); !slices.Equal(marked, []int32{paid}) {
		t.Fatalf("over again: %v", marked)
	}
	exec(t, ctx, tx, `UPDATE accounts SET billing_status = 'frozen', frozen_at = now(), hold_ends_at = now() + interval '90 days' WHERE account_id = $1`, paid)
	if cleared, _ := q.ClearAccountsWithinSeats(ctx); !slices.Equal(cleared, []int32{paid}) {
		t.Errorf("frozen while over: cleared %v", cleared)
	}
	exec(t, ctx, tx, `UPDATE accounts SET billing_status = 'active', frozen_at = NULL, hold_ends_at = NULL WHERE account_id = $1`, paid)

	// ── The review switch ───────────────────────────────────────
	if n, err := q.SetAccountAlwaysReview(ctx, db.SetAccountAlwaysReviewParams{AccountID: paid, AlwaysReview: true}); err != nil || n != 1 {
		t.Fatalf("SetAccountAlwaysReview: %d %v", n, err)
	}
	if plan, _ := q.GetAccountPlan(ctx, paid); !plan.AlwaysReview {
		t.Error("always_review did not reach GetAccountPlan")
	}
	if b, _ := q.GetAccountBilling(ctx, within); b.AlwaysReview {
		t.Error("always_review leaked to another account")
	}

	// ── Review blocks ───────────────────────────────────────────
	other := account("Other", "active", 5)
	block := func(acct int32, kind, key, note string) error {
		return q.AddReviewBlock(ctx, db.AddReviewBlockParams{AccountID: acct, Kind: kind, MatchKey: key, Note: note, CreatedBy: "staff-1"})
	}
	if err := block(paid, "camera", "cam.example.test/a", "first"); err != nil {
		t.Fatal(err)
	}
	if err := block(paid, "camera", "cam.example.test/a", "second"); err != nil { // again: the newer note
		t.Fatalf("a block recorded twice: %v", err)
	}
	got, err := q.GetReviewBlock(ctx, db.GetReviewBlockParams{AccountID: paid, Kind: "camera", MatchKey: "cam.example.test/a"})
	if err != nil || got.Note != "second" || got.CreatedBy != "staff-1" || got.CreatedAt.IsZero() {
		t.Errorf("GetReviewBlock: %+v %v", got, err)
	}
	for name, arg := range map[string]db.GetReviewBlockParams{
		"another account": {AccountID: other, Kind: "camera", MatchKey: "cam.example.test/a"},
		"another kind":    {AccountID: paid, Kind: "location", MatchKey: "cam.example.test/a"},
		"another key":     {AccountID: paid, Kind: "camera", MatchKey: "cam.example.test/b"},
	} {
		if _, err := q.GetReviewBlock(ctx, arg); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s matched the block: %v", name, err)
		}
	}
	for name, bad := range map[string]func() error{
		"an unknown kind": func() error { return block(paid, "state", "x", "") },
		"an empty key":    func() error { return block(paid, "camera", "", "") },
	} {
		sp, _ := tx.Begin(ctx)
		if err := bad(); err == nil {
			t.Errorf("%s was stored", name)
		}
		sp.Rollback(ctx)
	}

	// The create path writes the key and the reason; staff lists carry them.
	held, err := q.CreateOwnerVideo(ctx, db.CreateOwnerVideoParams{Title: "Held", Src: "x", Type: "application/x-mpegURL", StateID: stateID,
		SublocationID: &priv, AccountID: &paid, OwnerID: "u", CreatedBy: "u", Status: "pending", Visibility: "private",
		SourceKey: "cam.example.test/a", ReviewReason: "turned down before"})
	if err != nil {
		t.Fatalf("CreateOwnerVideo: %v", err)
	}
	list, err := q.ListCamerasV1(ctx, db.ListCamerasV1Params{CameraID: &held, RowLimit: 1})
	if err != nil || len(list) != 1 || list[0].SourceKey != "cam.example.test/a" || list[0].ReviewReason != "turned down before" {
		t.Errorf("ListCamerasV1: %+v %v", list, err)
	}
	heldLoc, err := q.CreateOwnerSublocation(ctx, db.CreateOwnerSublocationParams{Name: "Held Yard", StateID: stateID, OwnerID: "u", AccountID: &paid,
		Status: "pending", Visibility: "private", ReviewReason: "always"})
	if err != nil {
		t.Fatalf("CreateOwnerSublocation: %v", err)
	}
	if locs, err := q.ListLocationsV1(ctx, db.ListLocationsV1Params{LocationID: &heldLoc, RowLimit: 1}); err != nil || len(locs) != 1 || locs[0].ReviewReason != "always" {
		t.Errorf("ListLocationsV1: %+v %v", locs, err)
	}
	if list, _ := q.ListCamerasV1(ctx, db.ListCamerasV1Params{CameraID: &viaLoc, RowLimit: 1}); list[0].SourceKey != "" || list[0].ReviewReason != "" {
		t.Errorf("an existing camera: key %q reason %q", list[0].SourceKey, list[0].ReviewReason)
	}

	// BlockUnreviewedVideo: only a camera that went live unreviewed, with an
	// account and an address.
	autoCam := func(key string, auto bool, acct *int32) int32 {
		t.Helper()
		id, err := q.CreateOwnerVideo(ctx, db.CreateOwnerVideoParams{Title: "Auto " + key, Src: "x", Type: "t", StateID: stateID, SublocationID: &priv,
			AccountID: acct, OwnerID: "u", CreatedBy: "u", Status: "active", Visibility: "private", AutoApproved: auto, SourceKey: key,
			StreamID: text("st-" + key)})
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		return id
	}
	blocked := func(key string) bool {
		_, err := q.GetReviewBlock(ctx, db.GetReviewBlockParams{AccountID: paid, Kind: "camera", MatchKey: key})
		return err == nil
	}
	for key, tc := range map[string]struct {
		auto bool
		acct *int32
		want bool
	}{
		"h/auto":     {true, &paid, true},
		"h/reviewed": {false, &paid, false},
		"h/orphan":   {true, nil, false},
	} {
		id := autoCam(key, tc.auto, tc.acct)
		if err := q.BlockUnreviewedVideo(ctx, db.BlockUnreviewedVideoParams{VideoID: id, Note: "n", CreatedBy: "staff-2"}); err != nil {
			t.Fatalf("BlockUnreviewedVideo: %v", err)
		}
		if blocked(key) != tc.want {
			t.Errorf("%s: blocked = %v, want %v", key, blocked(key), tc.want)
		}
	}
	noKey := autoCam("", true, &paid)
	if err := q.BlockUnreviewedVideo(ctx, db.BlockUnreviewedVideoParams{VideoID: noKey}); err != nil {
		t.Errorf("a camera with no source key: %v", err)
	}

	// The cascade of rejecting an unreviewed location.
	site := location(other, "Site", "private")
	mk := func(status string, auto bool, key string) int32 {
		t.Helper()
		id, err := q.CreateOwnerVideo(ctx, db.CreateOwnerVideoParams{Title: "C " + key, Src: "x", Type: "t", StateID: stateID, SublocationID: &site,
			AccountID: &other, OwnerID: "u", CreatedBy: "u", Status: status, Visibility: "private", AutoApproved: auto, SourceKey: key, StreamID: text("p-" + key)})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	live, pausedAuto, pending := mk("active", true, "s/live"), mk("paused", true, "s/paused"), mk("pending", false, "s/pending")
	reviewed, gone := mk("active", false, "s/reviewed"), mk("rejected", true, "s/gone")
	elsewhere := autoCam("s/elsewhere", true, &paid)
	rej, err := q.RejectUnreviewedVideosInSublocation(ctx, db.RejectUnreviewedVideosInSublocationParams{SublocationID: &site, ReviewNote: "no"})
	if err != nil {
		t.Fatalf("RejectUnreviewedVideosInSublocation: %v", err)
	}
	ids := videoIDs(rej, func(r db.RejectUnreviewedVideosInSublocationRow) int32 { return r.VideoID })
	slices.Sort(ids)
	if !slices.Equal(ids, []int32{live, pausedAuto, pending}) {
		t.Errorf("rejected %v, want %v", ids, []int32{live, pausedAuto, pending})
	}
	for _, r := range rej {
		if r.SourceKey == "" || !r.StreamID.Valid || r.AccountID == nil || *r.AccountID != other {
			t.Errorf("cascade row: %+v", r)
		}
	}
	for id, want := range map[int32]string{live: "rejected", pausedAuto: "rejected", pending: "rejected", reviewed: "active", gone: "rejected", elsewhere: "active"} {
		if got := scalar[string](t, ctx, tx, `SELECT status FROM videos WHERE video_id = $1`, id); got != want {
			t.Errorf("camera %d is %s, want %s", id, got, want)
		}
	}
	if note := scalar[string](t, ctx, tx, `SELECT review_note FROM videos WHERE video_id = $1`, live); note != "no" {
		t.Errorf("review note = %q", note)
	}

	// Blocks go with their account, and with nothing else.
	if err := block(other, "location", "site", ""); err != nil {
		t.Fatal(err)
	}
	exec(t, ctx, tx, `DELETE FROM videos WHERE account_id = $1`, other)
	exec(t, ctx, tx, `DELETE FROM sublocations WHERE account_id = $1`, other)
	if n := scalar[int](t, ctx, tx, `SELECT COUNT(*) FROM account_review_blocks WHERE account_id = $1`, other); n != 1 {
		t.Errorf("deleting cameras and locations removed blocks: %d left", n)
	}
	exec(t, ctx, tx, `DELETE FROM accounts WHERE account_id = $1`, other)
	if n := scalar[int](t, ctx, tx, `SELECT COUNT(*) FROM account_review_blocks WHERE account_id = $1`, other); n != 0 {
		t.Errorf("blocks outlived their account: %d", n)
	}

	// The per-person lock is a statement that runs (its effect is in
	// TestLimitsHoldUnderConcurrency).
	if err := q.LockUser(ctx, "someone"); err != nil {
		t.Errorf("LockUser: %v", err)
	}
}

// TestLimitsHoldUnderConcurrency fires parallel transactions at a real
// database, each on its own connection: twelve company accounts for one
// person (who may have three), and ten cameras for one account (which may
// hold three). It commits, so it works in a schema of its own, dropped at
// the end.
//
// Set TEST_DATABASE_URL to run it.
func TestLimitsHoldUnderConcurrency(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	schema := fmt.Sprintf("nc_race_%d", time.Now().UnixNano())
	connect := func() *pgx.Conn {
		t.Helper()
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			t.Fatalf("dsn: %v", err)
		}
		cfg.RuntimeParams["search_path"] = schema
		c, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		return c
	}
	admin := connect()
	defer admin.Close(context.Background())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	defer admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") //nolint:errcheck
	if _, err := admin.Exec(ctx, Schema); err != nil {
		t.Fatalf("apply schema: %v", err)
	}

	// parallel runs fn on n connections at once, each in its own
	// transaction, committed when fn returns nil.
	parallel := func(n int, fn func(i int, q *db.Queries, tx pgx.Tx) error) []error {
		conns := make([]*pgx.Conn, n)
		for i := range conns {
			conns[i] = connect()
			defer conns[i].Close(context.Background())
		}
		errs := make([]error, n)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range conns {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				tx, err := conns[i].Begin(ctx)
				if err != nil {
					errs[i] = err
					return
				}
				defer tx.Rollback(context.Background()) //nolint:errcheck
				if errs[i] = fn(i, db.New(tx), tx); errs[i] == nil {
					errs[i] = tx.Commit(ctx)
				}
			}()
		}
		close(start)
		wg.Wait()
		return errs
	}
	errLimit := errors.New("limit reached")

	// ── Company accounts, as create-company-account makes them ──
	const limit = 3
	makeAccount := func(user string, lock bool) func(int, *db.Queries, pgx.Tx) error {
		return func(i int, q *db.Queries, tx pgx.Tx) error {
			if lock {
				if err := q.LockUser(ctx, user); err != nil {
					return err
				}
			}
			n, err := q.CountAccountsCreatedBy(ctx, db.CountAccountsCreatedByParams{CreatedBy: user, Since: time.Now().Add(-24 * time.Hour)})
			if err != nil {
				return err
			}
			if n.Idle >= limit || n.Recent >= limit {
				return errLimit
			}
			// The window every parallel caller used to fit through.
			if _, err := tx.Exec(ctx, `SELECT pg_sleep(0.2)`); err != nil {
				return err
			}
			id, err := q.CreateCompanyAccount(ctx, db.CreateCompanyAccountParams{Name: fmt.Sprintf("Co %d", i), CreatedBy: user, BillingStatus: "unpaid"})
			if err != nil {
				return err
			}
			return q.AddAccountMember(ctx, db.AddAccountMemberParams{AccountID: id, UserID: user, Role: "admin", AllCameras: true})
		}
	}
	count := func(user string) int {
		t.Helper()
		var n int
		if err := admin.QueryRow(ctx, `SELECT COUNT(*) FROM accounts WHERE created_by = $1`, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	tally := func(errs []error, refused func(error) bool) (ok, no int) {
		t.Helper()
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case refused(err):
				no++
			default:
				t.Errorf("a parallel transaction failed: %v", err)
			}
		}
		return ok, no
	}
	isLimit := func(err error) bool { return errors.Is(err, errLimit) }

	// Without the lock the limit does not hold: this is the defect, and it
	// shows the test can see it.
	parallel(12, makeAccount("racer-unlocked", false))
	if got := count("racer-unlocked"); got <= limit {
		t.Errorf("without the lock %d accounts were made; expected the race to pass the limit of %d (is the test still racing?)", got, limit)
	}
	// With it, it does.
	ok, no := tally(parallel(12, makeAccount("racer", true)), isLimit)
	if got := count("racer"); got != limit || ok != limit || no != 12-limit {
		t.Fatalf("with the lock: %d accounts made (%d committed, %d refused), want %d", got, ok, no, limit)
	}
	// One person's lock holds up that person only: while a transaction holds
	// it, another connection can take anyone else's and not theirs.
	holder := connect()
	defer holder.Close(context.Background())
	held, err := holder.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.New(held).LockUser(ctx, "apart-a"); err != nil {
		t.Fatalf("LockUser: %v", err)
	}
	try := func(user string) (got bool) {
		t.Helper()
		if err := admin.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended('nc:user:' || $1, 0))`, user).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got {
			if _, err := admin.Exec(ctx, `SELECT pg_advisory_unlock(hashtextextended('nc:user:' || $1, 0))`, user); err != nil {
				t.Fatal(err)
			}
		}
		return got
	}
	if try("apart-a") {
		t.Error("a held person's lock could be taken by another connection")
	}
	if !try("apart-b") {
		t.Error("one person's lock held up another person")
	}
	if err := held.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if !try("apart-a") {
		t.Error("the lock outlived its transaction")
	}

	// ── Cameras, through billing.AddCamera itself ───────────────
	var stateID, acct, loc int32
	if err := admin.QueryRow(ctx, `INSERT INTO states (name) VALUES ('Race State') RETURNING state_id`).Scan(&stateID); err != nil {
		t.Fatal(err)
	}
	if err := admin.QueryRow(ctx, `INSERT INTO accounts (name, created_by) VALUES ('Race Co', 'staff') RETURNING account_id`).Scan(&acct); err != nil {
		t.Fatal(err)
	}
	if err := admin.QueryRow(ctx, `INSERT INTO sublocations (name, state_id, account_id) VALUES ('Race Yard', $1, $2) RETURNING sublocation_id`, stateID, acct).Scan(&loc); err != nil {
		t.Fatal(err)
	}
	base := plans.Limits{MaxCameras: limit, CamerasPerDay: 50}
	errs := parallel(10, func(i int, q *db.Queries, _ pgx.Tx) error {
		_, err := billing.AddCamera(ctx, q, base, time.Now(), billing.NewCamera{
			LocationVisibility: "public", LocationStatus: "approved", SourceAddress: fmt.Sprintf("rtsp://cam.example.test/%d", i),
			Row: db.CreateOwnerVideoParams{Title: fmt.Sprintf("Race Cam %d", i), Src: "x", Type: "application/x-mpegURL", StateID: stateID,
				SublocationID: &loc, AccountID: &acct, OwnerID: "u", CreatedBy: "u",
				StreamID: pgtype.Text{String: fmt.Sprintf("race-%d", i), Valid: true}},
		})
		return err
	})
	ok, no = tally(errs, func(err error) bool {
		var refused *billing.Refused
		return errors.As(err, &refused) && !refused.Forbidden
	})
	var stored int
	if err := admin.QueryRow(ctx, `SELECT COUNT(*) FROM videos WHERE account_id = $1`, acct).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != limit || ok != limit || no != 10-limit {
		t.Fatalf("cameras: %d stored (%d committed, %d refused), want %d", stored, ok, no, limit)
	}
	var keyed int
	if err := admin.QueryRow(ctx, `SELECT COUNT(*) FROM videos WHERE account_id = $1 AND status = 'pending' AND source_key LIKE 'cam.example.test/%'`, acct).Scan(&keyed); err != nil || keyed != limit {
		t.Errorf("stored cameras: %d pending with a source key, want %d (%v)", keyed, limit, err)
	}
}
