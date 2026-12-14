package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// The review findings on seats, limits and the review rule (DAN-627).

// cameraAt adds a camera read from the given address.
func (s *selfServe) cameraAt(t *testing.T, who map[string]string, account, location int32, name, rtsp string) (Camera, int, ErrorBody) {
	t.Helper()
	rec := call(t, s.h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/cameras", account), who,
		map[string]any{"name": name, "rtsp_url": rtsp, "location_id": location})
	if rec.Code != http.StatusCreated {
		return Camera{}, rec.Code, decodeError(t, rec)
	}
	if strings.Contains(rec.Body.String(), "review_reason") || strings.Contains(rec.Body.String(), "source_key") {
		t.Errorf("a member was shown the review reason or the source key: %s", rec.Body.String())
	}
	return decode[Camera](t, rec.Body.Bytes()), rec.Code, ErrorBody{}
}

func (s *selfServe) staffBilling(t *testing.T, account int32, body map[string]any) StaffBilling {
	t.Helper()
	path, method := fmt.Sprintf("/v1/staff/accounts/%d/billing", account), http.MethodGet
	if body != nil {
		method = http.MethodPatch
	}
	rec := call(t, s.h, method, path, staff(), body)
	if rec.Code != 200 {
		t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
	}
	return decode[StaffBilling](t, rec.Body.Bytes())
}

// ── Finding 3: seats ─────────────────────────────────────────────────

// An account that pays for fewer cameras than it has private ones in service
// is over its seats: it is told so, can add and resume nothing, staff can
// find it, and after the grace its newest private cameras are stopped until
// the seats cover them again. (Seats used to be checked only when a camera
// was added, so lowering them changed nothing.)
func TestOverSeats(t *testing.T) {
	s := newSelfServe(t, true)
	acct := s.company(t, "carol", "Acme Builders")
	s.paidByInvoice(t, acct.ID, plans.Pro, 3)
	s.store.members[acct.ID]["vic"] = "viewer"
	carol, vic := as("carol"), as("vic")
	loc, _, _ := s.location(t, carol, acct.ID, map[string]any{"name": "Yard"})
	var cams []Camera
	for i := 1; i <= 3; i++ {
		c, code, e := s.cameraAt(t, carol, acct.ID, loc.ID, fmt.Sprintf("Cam %d", i), fmt.Sprintf("rtsp://cam.example.com/s%d", i))
		if code != 201 || c.Status != "active" {
			t.Fatalf("camera %d: %d %+v", i, code, e)
		}
		// The fake stamps every camera "now"; make their ages differ.
		s.store.camera(c.ID).CreatedAt = s.now.Add(time.Duration(i-10) * time.Hour)
		cams = append(cams, c)
	}
	billingPath := fmt.Sprintf("/v1/accounts/%d/billing", acct.ID)
	read := func(who map[string]string) AccountBilling {
		t.Helper()
		rec := call(t, s.h, http.MethodGet, billingPath, who, nil)
		if rec.Code != 200 {
			t.Fatalf("billing: %d %s", rec.Code, rec.Body.String())
		}
		return decode[AccountBilling](t, rec.Body.Bytes())
	}
	if b := read(carol); b.OverSeats != nil {
		t.Fatalf("three cameras on three seats: %+v", b.OverSeats)
	}

	// The account now pays for two.
	s.staffBilling(t, acct.ID, map[string]any{"camera_seats": 2})
	const msg = "You are paying for 2 cameras and have 3. Remove cameras or add seats."
	b := read(carol)
	if b.OverSeats == nil || *b.OverSeats != (OverSeats{Seats: 2, Cameras: 3, Message: msg}) || !strings.HasSuffix(b.Message, msg) {
		t.Fatalf("over seats, as its admin sees it: %+v, message %q", b.OverSeats, b.Message)
	}
	if b := read(vic); b.OverSeats != nil || strings.Contains(b.Message, "paying for") {
		t.Errorf("a viewer was shown the seats: %+v %q", b.OverSeats, b.Message)
	}
	if sb := s.staffBilling(t, acct.ID, nil); sb.OverSeats == nil || sb.OverSeats.Message != msg {
		t.Errorf("staff billing: %+v", sb.OverSeats)
	}

	// The list of accounts says it too, to its admins only (the dashboard's
	// banner is drawn from it).
	for who, wantOver := range map[string]bool{"carol": true, "vic": false} {
		list := decode[struct{ Data []Account }](t, call(t, s.h, http.MethodGet, "/v1/accounts", as(who), nil).Body.Bytes())
		for _, a := range list.Data {
			if a.ID != acct.ID {
				continue
			}
			if got := a.Billing.OverSeats; (got != nil) != wantOver || (got != nil && *got != (OverSeats{Seats: 2, Cameras: 3, Message: msg})) {
				t.Errorf("%s's account list: over_seats %+v", who, got)
			}
		}
	}

	// Nothing can be added, and nothing is started for the attempt.
	before := s.streamCalls()
	if _, code, e := s.cameraAt(t, carol, acct.ID, loc.ID, "Fourth", "rtsp://cam.example.com/s4"); code != http.StatusTooManyRequests || e.Message != msg {
		t.Errorf("adding a camera while over seats: %d %+v", code, e)
	}
	if _, code, e := s.cameraAt(t, staff(), acct.ID, loc.ID, "By staff", "rtsp://cam.example.com/s5"); code != http.StatusTooManyRequests || e.Message != msg {
		t.Errorf("staff adding a camera while over seats: %d %+v", code, e)
	}
	if got := s.streamCalls(); !slices.Equal(got, before) {
		t.Errorf("a refused camera reached the streaming server: %v", got[len(before):])
	}
	// A camera can be paused (it still holds its seat), not resumed.
	camPath := fmt.Sprintf("/v1/cameras/%d", cams[0].ID)
	want(t, call(t, s.h, http.MethodPost, camPath+"/pause", carol, nil), 200, "pause while over seats")
	rec := call(t, s.h, http.MethodPost, camPath+"/resume", carol, nil)
	if e := decodeError(t, rec); rec.Code != http.StatusForbidden || e.Message != msg {
		t.Errorf("resume while over seats: %d %+v", rec.Code, e)
	}
	if got := s.streamCalls(); slices.Contains(got, "start "+s.store.camera(cams[0].ID).StreamID.String) {
		t.Errorf("a refused resume started the stream: %v", got)
	}
	if read(carol).OverSeats == nil {
		t.Error("pausing a camera took the account back within its seats")
	}

	// Staff find it in the accounts list.
	list := decode[struct{ Data []StaffAccount }](t, call(t, s.h, http.MethodGet, "/v1/staff/accounts?over_seats=true", staff(), nil).Body.Bytes())
	if len(list.Data) != 1 || list.Data[0].ID != acct.ID || !list.Data[0].OverSeats || list.Data[0].SeatCameras != 3 {
		t.Errorf("accounts over their seats: %+v", list.Data)
	}
	all := decode[struct{ Data []StaffAccount }](t, call(t, s.h, http.MethodGet, "/v1/staff/accounts", staff(), nil).Body.Bytes())
	for _, a := range all.Data {
		if a.OverSeats != (a.ID == acct.ID) {
			t.Errorf("account %d over_seats = %v", a.ID, a.OverSeats)
		}
	}

	// A public camera does not count against the seats.
	s.store.mu.Lock()
	c2 := s.store.camera(cams[1].ID)
	c2.Visibility, c2.SublocationVisibility = "public", "public"
	s.store.mu.Unlock()
	if b := read(carol); b.OverSeats != nil {
		t.Errorf("two private cameras and a public one on two seats: %+v", b.OverSeats)
	}
	want(t, call(t, s.h, http.MethodPost, camPath+"/resume", carol, nil), 200, "resume within seats")
	s.store.mu.Lock()
	c2.Visibility, c2.SublocationVisibility = "private", "private"
	s.store.mu.Unlock()

	// The hourly job stamped the account when it first saw it over (the job
	// is tested in internal/billing); the grace is 14 days from then.
	since := s.now.Add(-13 * 24 * time.Hour)
	s.store.setBilling(acct.ID, func(b *db.GetAccountBillingRow) { b.OverSeatsSince = pgtype.Timestamptz{Time: since, Valid: true} })
	b = read(carol)
	if b.OverSeats == nil || b.OverSeats.Since == nil || !b.OverSeats.Since.Equal(since) || !b.OverSeats.StopsAt.Equal(plans.SeatGraceEnd(since)) {
		t.Fatalf("with the stamp: %+v", b.OverSeats)
	}
	// Within the grace nothing is stopped, whatever settles the streams.
	before = s.streamCalls()
	billing.Syncer{Store: s.store, Streams: s.store.fs, Now: func() time.Time { return *s.now }}.Account(context.Background(), acct.ID)
	if got := s.streamCalls(); !slices.Equal(got, before) {
		t.Errorf("within the grace: %v", got[len(before):])
	}
	// Past it: the newest private camera, and only it, is stopped.
	*s.now = since.Add(plans.SeatGraceDays*24*time.Hour + time.Minute)
	newest := s.store.camera(cams[2].ID).StreamID.String
	before = s.streamCalls()
	s.staffBilling(t, acct.ID, map[string]any{"override": map[string]any{"note": ""}}) // any staff edit settles the streams
	if got := s.streamCalls()[len(before):]; !slices.Equal(got, []string{"stop " + newest}) {
		t.Fatalf("past the grace: %v", got)
	}
	if !s.store.stopped[cams[2].ID].Valid || s.store.camera(cams[2].ID).Status != "active" || len(s.store.cameras) != 3 {
		t.Errorf("the camera beyond the seats: stopped %v, status %s, cameras %d", s.store.stopped[cams[2].ID], s.store.camera(cams[2].ID).Status, len(s.store.cameras))
	}
	// A third seat again: it is started at once, and the account is within
	// its seats.
	before = s.streamCalls()
	sb := s.staffBilling(t, acct.ID, map[string]any{"camera_seats": 3})
	if got := s.streamCalls()[len(before):]; !slices.Equal(got, []string{"start " + newest}) || sb.OverSeats != nil {
		t.Errorf("seats added: %v, over %+v", got, sb.OverSeats)
	}
	if s.store.stopped[cams[2].ID].Valid {
		t.Error("the camera is still marked stopped by billing")
	}
}

// Seats bind only an account that is served on a bill: every account that
// existed before is exempt and is never over, whatever number is recorded.
func TestSeatsLeaveOtherAccountsAlone(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	seedLocations(store)
	one := int32(1)
	for name, set := range map[string]func(b *db.GetAccountBillingRow){
		"exempt, as every old account": func(b *db.GetAccountBillingRow) {},
		"exempt with seats recorded":   func(b *db.GetAccountBillingRow) { b.CameraSeats = &one },
		"frozen": func(b *db.GetAccountBillingRow) {
			b.BillingStatus, b.BillingSource, b.CameraSeats = plans.StatusFrozen, pgText("invoice"), &one
			b.HoldEndsAt = pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}
		},
		"active with no seats": func(b *db.GetAccountBillingRow) {
			b.BillingStatus, b.BillingSource = plans.StatusActive, pgText("invoice")
		},
	} {
		store.billing = nil
		store.setBilling(1, set)
		store.mu.Lock()
		for i := range store.cameras {
			store.cameras[i].Visibility, store.cameras[i].Status = "private", "active"
		}
		store.mu.Unlock()
		rec := call(t, h, http.MethodGet, "/v1/accounts/1/billing", as("alice"), nil)
		if b := decode[AccountBilling](t, rec.Body.Bytes()); rec.Code != 200 || b.OverSeats != nil {
			t.Errorf("%s: %d over_seats %+v", name, rec.Code, b.OverSeats)
		}
		list := decode[struct{ Data []StaffAccount }](t, call(t, h, http.MethodGet, "/v1/staff/accounts?over_seats=true", staff(), nil).Body.Bytes())
		if len(list.Data) != 0 {
			t.Errorf("%s: listed as over its seats: %+v", name, list.Data)
		}
	}
}

// ── Finding 4: limits under parallel calls ───────────────────────────

// barrier parks every caller until n of them have arrived, or until `wait`
// after the first: the way to make calls that are in flight together really
// overlap. It opens once and is then a no-op.
func barrier(n int, wait time.Duration) func() {
	var mu sync.Mutex
	var once sync.Once
	arrived, open := 0, make(chan struct{})
	release := func() { once.Do(func() { close(open) }) }
	return func() {
		mu.Lock()
		arrived++
		if arrived == 1 {
			time.AfterFunc(wait, release)
		}
		if arrived >= n {
			release()
		}
		mu.Unlock()
		<-open
	}
}

// Eight company accounts asked for at the same moment by one person: three
// are made. Each call used to count before any of them had inserted, so all
// eight passed the limit.
func TestCompanyAccountLimitHoldsUnderParallelCalls(t *testing.T) {
	const calls = 8
	store := newFakeStore()
	store.personal = map[int32]bool{}
	store.onCount = barrier(calls, 300*time.Millisecond)
	h := routerFor(t, Deps{Store: store, Tx: lockingTx(store), Limits: Limits{MaxCameras: 10, CamerasPerDay: 5}})

	codes := make([]int, calls)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = call(t, h, http.MethodPost, "/v1/accounts", as("carol"), map[string]any{"name": fmt.Sprintf("Co %d", i)}).Code
		}()
	}
	wg.Wait()
	made, refused := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusCreated:
			made++
		case http.StatusTooManyRequests:
			refused++
		}
	}
	if made != maxIdleCompanyAccounts || refused != calls-maxIdleCompanyAccounts || len(store.made) != maxIdleCompanyAccounts {
		t.Fatalf("made %d (stored %d), refused %d of %d parallel calls; the limit is %d: %v",
			made, len(store.made), refused, calls, maxIdleCompanyAccounts, codes)
	}
	// Another person is not held up by her lock.
	if rec := call(t, h, http.MethodPost, "/v1/accounts", as("dave"), map[string]any{"name": "Dave's"}); rec.Code != http.StatusCreated {
		t.Errorf("another person: %d %s", rec.Code, rec.Body.String())
	}
}

// The same for an account's cameras: eight added at the same moment to an
// account that may hold three. The count and the insert were not under one
// lock either, so every one of them was stored. The streams of the refused
// ones are taken down again.
func TestCameraLimitHoldsUnderParallelCalls(t *testing.T) {
	const calls, limit = 8, 3
	store := newFakeStore()
	seedLocations(store)
	store.fs = &fakeStreams{}
	store.onCount = barrier(calls, 300*time.Millisecond)
	h := routerFor(t, Deps{Store: store, Tx: lockingTx(store), Streams: store.fs, PlaybackURL: testPlaybackURL,
		Limits: Limits{MaxCameras: limit, CamerasPerDay: 50}})

	codes := make([]int, calls)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = call(t, h, http.MethodPost, "/v1/accounts/1/cameras", as("alice"),
				map[string]any{"name": fmt.Sprintf("Cam %d", i), "rtsp_url": fmt.Sprintf("rtsp://cam.example.com/s%d", i), "location_id": 7}).Code
		}()
	}
	wg.Wait()
	made := 0
	for _, c := range codes {
		if c == http.StatusCreated {
			made++
		} else if c != http.StatusTooManyRequests {
			t.Errorf("a parallel call answered %d", c)
		}
	}
	if made != limit || len(store.cameras) != limit {
		t.Fatalf("made %d cameras (stored %d) from %d parallel calls; the limit is %d: %v", made, len(store.cameras), calls, limit, codes)
	}
	creates, deletes := 0, 0
	for _, c := range store.fs.calls {
		switch {
		case strings.HasPrefix(c, "create "):
			creates++
		case strings.HasPrefix(c, "delete "):
			deletes++
		}
	}
	if creates-deletes != limit {
		t.Errorf("streams left running: %d created, %d taken down, %d cameras", creates, deletes, limit)
	}
	for _, c := range store.cameras {
		if slices.Contains(store.fs.calls, "delete "+c.StreamID.String) {
			t.Errorf("camera %d was stored and its stream taken down", c.VideoID)
		}
	}
}

// ── Finding 5: a rejection that sticks ───────────────────────────────

func (s *selfServe) reviewQueue(t *testing.T) (locs []StaffLocation, cams []StaffCamera) {
	t.Helper()
	rec := call(t, s.h, http.MethodGet, "/v1/review-queue", staff(), nil)
	if rec.Code != 200 {
		t.Fatalf("review queue: %d %s", rec.Code, rec.Body.String())
	}
	q := decode[struct {
		Locations []StaffLocation `json:"locations"`
		Cameras   []StaffCamera   `json:"cameras"`
	}](t, rec.Body.Bytes())
	return q.Locations, q.Cameras
}

// Staff turn down a camera that went live with no review. The account used
// to be able to delete it and add it again, live again with no review; now
// the same address comes back pending, with the reason shown to staff.
func TestRejectedUnreviewedCameraComesBackPending(t *testing.T) {
	s := newSelfServe(t, true)
	acct := s.company(t, "carol", "Acme Builders")
	s.paidByInvoice(t, acct.ID, plans.Pro, 5)
	carol := as("carol")
	loc, _, _ := s.location(t, carol, acct.ID, map[string]any{"name": "Yard"})
	cam, code, _ := s.cameraAt(t, carol, acct.ID, loc.ID, "Gate", "rtsp://admin:hunter2@Cam.Example.com:554/Streaming/101")
	if code != 201 || cam.Status != "active" || !s.store.camera(cam.ID).AutoApproved {
		t.Fatalf("an unreviewed private camera: %+v", cam)
	}
	if key := s.store.camera(cam.ID).SourceKey; key != "cam.example.com/Streaming/101" {
		t.Fatalf("stored source key = %q (it must never hold the password)", key)
	}

	rec := call(t, s.h, http.MethodPost, fmt.Sprintf("/v1/cameras/%d/reject", cam.ID), staff(), map[string]any{"note": "points at a neighbour's house"})
	if got := decode[StaffCamera](t, rec.Body.Bytes()); rec.Code != 200 || got.Status != "rejected" {
		t.Fatalf("reject: %d %s", rec.Code, rec.Body.String())
	}
	if got := s.streamCalls(); got[len(got)-1] != "stop new-1" {
		t.Errorf("stream calls = %v", got)
	}
	block, err := s.store.GetReviewBlock(context.Background(), db.GetReviewBlockParams{AccountID: acct.ID, Kind: "camera", MatchKey: "cam.example.com/Streaming/101"})
	if err != nil || block.Note != "points at a neighbour's house" || block.CreatedBy == "" {
		t.Fatalf("the block: %+v %v", block, err)
	}

	// The account removes it and adds the same camera again, with another
	// password and name: pending, private, not live, one stream.
	want(t, call(t, s.h, http.MethodDelete, fmt.Sprintf("/v1/cameras/%d", cam.ID), carol, nil), http.StatusNoContent, "delete the rejected camera")
	again, code, e := s.cameraAt(t, carol, acct.ID, loc.ID, "Gate again", "rtsp://other:pw@cam.example.com/Streaming/101/")
	if code != 201 || again.Status != "pending" || again.Visibility != "private" {
		t.Fatalf("the same camera again: %+v (%d %+v)", again, code, e)
	}
	row := s.store.camera(again.ID)
	if row.AutoApproved || row.Status != "pending" || !strings.Contains(row.ReviewReason, "points at a neighbour's house") {
		t.Errorf("stored: %+v", row)
	}
	// Staff see why, in the review queue.
	_, queue := s.reviewQueue(t)
	if len(queue) != 1 || queue[0].ID != again.ID || !strings.Contains(queue[0].ReviewReason, "turned down on this account") ||
		!strings.Contains(queue[0].ReviewReason, "points at a neighbour's house") {
		t.Errorf("review queue: %+v", queue)
	}
	// Another address is live as before, and so is the same address on
	// another account.
	if other, _, _ := s.cameraAt(t, carol, acct.ID, loc.ID, "Crane", "rtsp://cam.example.com/Streaming/201"); other.Status != "active" {
		t.Errorf("another camera of the account: %+v", other)
	}
	acct2 := s.company(t, "dave", "Other Builders")
	s.paidByInvoice(t, acct2.ID, plans.Pro, 5)
	loc2, _, _ := s.location(t, as("dave"), acct2.ID, map[string]any{"name": "Yard"})
	if other, _, _ := s.cameraAt(t, as("dave"), acct2.ID, loc2.ID, "Gate", "rtsp://cam.example.com/Streaming/101"); other.Status != "active" {
		t.Errorf("the same address on another account: %+v", other)
	}
	// The held camera goes through a normal review.
	rec = call(t, s.h, http.MethodPost, fmt.Sprintf("/v1/cameras/%d/approve", again.ID), staff(), nil)
	if got := decode[StaffCamera](t, rec.Body.Bytes()); rec.Code != 200 || got.Status != "active" || got.Unreviewed {
		t.Errorf("approving the held camera: %d %+v", rec.Code, got)
	}

	// Turning down a camera that was waiting for review anyway records
	// nothing: it never got past a review.
	pubLoc, _, _ := s.location(t, carol, acct.ID, map[string]any{"name": "Street", "visibility": "public"})
	pub, _, _ := s.cameraAt(t, carol, acct.ID, pubLoc.ID, "Street", "rtsp://cam.example.com/Streaming/301")
	blocks := len(s.store.blocks)
	want(t, call(t, s.h, http.MethodPost, fmt.Sprintf("/v1/cameras/%d/reject", pub.ID), staff(), nil), 200, "reject a pending camera")
	if len(s.store.blocks) != blocks {
		t.Error("rejecting a pending camera recorded a block")
	}
}

// Staff can turn down a location that was approved with no review; its
// unreviewed cameras go with it and their streams stop, a camera staff
// approved stays, and the same location name comes back pending.
func TestRejectUnreviewedLocation(t *testing.T) {
	s := newSelfServe(t, true)
	acct := s.company(t, "carol", "Acme Builders")
	s.paidByInvoice(t, acct.ID, plans.Pro, 5)
	carol := as("carol")
	loc, _, _ := s.location(t, carol, acct.ID, map[string]any{"name": "North Yard"})
	if loc.Status != "approved" || !s.store.loc(loc.ID).AutoApproved {
		t.Fatalf("location: %+v", loc)
	}
	live, _, _ := s.cameraAt(t, carol, acct.ID, loc.ID, "Live", "rtsp://cam.example.com/a")
	paused, _, _ := s.cameraAt(t, carol, acct.ID, loc.ID, "Paused", "rtsp://cam.example.com/b")
	want(t, call(t, s.h, http.MethodPost, fmt.Sprintf("/v1/cameras/%d/pause", paused.ID), carol, nil), 200, "pause")
	reviewed, _, _ := s.cameraAt(t, carol, acct.ID, loc.ID, "Reviewed", "rtsp://cam.example.com/c")
	s.store.mu.Lock()
	s.store.camera(reviewed.ID).AutoApproved = false // staff looked at this one
	s.store.mu.Unlock()
	// Customers cannot.
	path := fmt.Sprintf("/v1/locations/%d/reject", loc.ID)
	if rec := call(t, s.h, http.MethodPost, path, carol, map[string]any{}); rec.Code != http.StatusForbidden {
		t.Errorf("an account admin rejects a location: %d", rec.Code)
	}

	before := len(s.streamCalls())
	rec := call(t, s.h, http.MethodPost, path, staff(), map[string]any{"note": "not a site of theirs"})
	if got := decode[StaffLocation](t, rec.Body.Bytes()); rec.Code != 200 || got.Status != "rejected" {
		t.Fatalf("reject an unreviewed location: %d %s", rec.Code, rec.Body.String())
	}
	for id, wantStatus := range map[int32]string{live.ID: "rejected", paused.ID: "rejected", reviewed.ID: "active"} {
		if got := s.store.camera(id); got.Status != wantStatus {
			t.Errorf("camera %d is %s, want %s", id, got.Status, wantStatus)
		}
	}
	stops := s.streamCalls()[before:]
	slices.Sort(stops)
	if !slices.Equal(stops, []string{"stop " + s.store.camera(live.ID).StreamID.String, "stop " + s.store.camera(paused.ID).StreamID.String}) {
		t.Errorf("stream calls = %v", stops)
	}
	for kind, key := range map[string]string{"location": "north yard", "camera": "cam.example.com/a"} {
		if b, err := s.store.GetReviewBlock(context.Background(), db.GetReviewBlockParams{AccountID: acct.ID, Kind: kind, MatchKey: key}); err != nil || b.Note != "not a site of theirs" {
			t.Errorf("block for %s %q: %+v %v", kind, key, b, err)
		}
	}
	if _, err := s.store.GetReviewBlock(context.Background(), db.GetReviewBlockParams{AccountID: acct.ID, Kind: "camera", MatchKey: "cam.example.com/c"}); err == nil {
		t.Error("the camera staff approved was blocked")
	}
	// Twice is a 409, like any rejected location.
	want(t, call(t, s.h, http.MethodPost, path, staff(), map[string]any{}), http.StatusConflict, "reject it again")

	// The same name again (spacing and case aside): pending, private, with
	// the reason for staff; another name is approved at once as before.
	rec = call(t, s.h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/locations", acct.ID), carol, map[string]any{"name": "north   YARD", "state_id": 5})
	if strings.Contains(rec.Body.String(), "review_reason") {
		t.Errorf("a member was shown the review reason: %s", rec.Body.String())
	}
	again := decode[Location](t, rec.Body.Bytes())
	if rec.Code != 201 || again.Status != "pending" || again.Visibility != "private" || s.store.loc(again.ID).AutoApproved {
		t.Fatalf("the same location again: %d %+v", rec.Code, again)
	}
	queue, _ := s.reviewQueue(t)
	if len(queue) != 1 || queue[0].ID != again.ID || !strings.Contains(queue[0].ReviewReason, "not a site of theirs") {
		t.Errorf("review queue: %+v", queue)
	}
	if other, _, _ := s.location(t, carol, acct.ID, map[string]any{"name": "South Yard"}); other.Status != "approved" {
		t.Errorf("another location: %+v", other)
	}

	// A location staff reviewed (approved from pending, or confirmed public)
	// still cannot be rejected once approved.
	s.store.mu.Lock()
	seen := s.store.loc(again.ID)
	seen.Status, seen.AutoApproved = "approved", false
	s.store.mu.Unlock()
	want(t, call(t, s.h, http.MethodPost, fmt.Sprintf("/v1/locations/%d/reject", again.ID), staff(), map[string]any{}), http.StatusConflict, "reject a reviewed, approved location")
}

// The per-account switch: everything the account adds is reviewed.
func TestAlwaysReview(t *testing.T) {
	s := newSelfServe(t, true)
	acct := s.company(t, "carol", "Acme Builders")
	s.paidByInvoice(t, acct.ID, plans.Pro, 5)
	carol := as("carol")
	loc, _, _ := s.location(t, carol, acct.ID, map[string]any{"name": "Yard"})
	if sb := s.staffBilling(t, acct.ID, nil); sb.AlwaysReview {
		t.Fatal("always_review is on for a new account")
	}
	// Only staff set it.
	billingPath := fmt.Sprintf("/v1/staff/accounts/%d/billing", acct.ID)
	if rec := call(t, s.h, http.MethodPatch, billingPath, carol, map[string]any{"always_review": true}); rec.Code != http.StatusForbidden {
		t.Errorf("an account admin sets always_review: %d", rec.Code)
	}
	rows := len(s.store.ledger)
	if sb := s.staffBilling(t, acct.ID, map[string]any{"always_review": true}); !sb.AlwaysReview {
		t.Fatalf("after setting it: %+v", sb)
	}
	if last := s.store.ledger[len(s.store.ledger)-1]; len(s.store.ledger) != rows+1 || last.Kind != billing.KindUpdated ||
		!strings.Contains(string(last.Detail), `"always_review":true`) || last.Actor == "" {
		t.Errorf("ledger: %+v %s", last, last.Detail)
	}
	// Sent again: nothing changes and nothing is written.
	s.staffBilling(t, acct.ID, map[string]any{"always_review": true})
	if len(s.store.ledger) != rows+1 {
		t.Error("an unchanged switch wrote a ledger row")
	}
	list := decode[struct{ Data []StaffAccount }](t, call(t, s.h, http.MethodGet, "/v1/staff/accounts", staff(), nil).Body.Bytes())
	for _, a := range list.Data {
		if a.AlwaysReview != (a.ID == acct.ID) {
			t.Errorf("account %d always_review = %v", a.ID, a.AlwaysReview)
		}
	}

	cam, code, e := s.cameraAt(t, carol, acct.ID, loc.ID, "Gate", "rtsp://cam.example.com/a")
	if code != 201 || cam.Status != "pending" || cam.Visibility != "private" || s.store.camera(cam.ID).AutoApproved {
		t.Fatalf("a private camera with the switch on: %+v (%d %+v)", cam, code, e)
	}
	loc2, _, _ := s.location(t, carol, acct.ID, map[string]any{"name": "Second"})
	if loc2.Status != "pending" || loc2.Visibility != "private" || s.store.loc(loc2.ID).AutoApproved {
		t.Fatalf("a private location with the switch on: %+v", loc2)
	}
	locs, cams := s.reviewQueue(t)
	if len(locs) != 1 || len(cams) != 1 || locs[0].ReviewReason != plans.ReasonAlwaysReview || cams[0].ReviewReason != plans.ReasonAlwaysReview {
		t.Errorf("review queue: %+v %+v", locs, cams)
	}
	// Off again: live at once, as before. What was held stays held.
	if sb := s.staffBilling(t, acct.ID, map[string]any{"always_review": false}); sb.AlwaysReview {
		t.Fatalf("after clearing it: %+v", sb)
	}
	if cam2, _, _ := s.cameraAt(t, carol, acct.ID, loc.ID, "Crane", "rtsp://cam.example.com/b"); cam2.Status != "active" {
		t.Errorf("with the switch off: %+v", cam2)
	}
	if s.store.camera(cam.ID).Status != "pending" {
		t.Error("turning the switch off released a held camera")
	}
}
