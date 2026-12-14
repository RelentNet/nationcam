package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// Self-serve company accounts and the review rule (DAN-627).

type selfServe struct {
	h     http.Handler
	api   huma.API
	store *fakeStore
	now   *time.Time
}

// newSelfServe mounts v1 with the production camera limits (10 at once, 5 a
// day) and the self-serve switch on or off.
func newSelfServe(t *testing.T, on bool) *selfServe {
	t.Helper()
	store := newFakeStore()
	store.fs = &fakeStreams{}
	store.personal = map[int32]bool{}
	now := time.Now()
	store.clock = func() time.Time { return now }
	s := &selfServe{store: store, now: &now}
	// Self-serve is on exactly when there is a payment provider whose prices
	// were checked.
	var payments *billing.Payments
	if on {
		payments = billing.ReadyFake(billing.NewFake("whsec_test_not_a_real_secret"))
	}
	s.h = routerFor(t, Deps{
		Store: store, Streams: store.fs, Payments: payments,
		PlaybackURL:    testPlaybackURL,
		Limits:         Limits{MaxCameras: 10, CamerasPerDay: 5},
		Still:          func(context.Context, int32, int) ([]byte, error) { return []byte("still"), nil },
		Resize:         func(j []byte, _ int) ([]byte, error) { return j, nil },
		Now:            func() time.Time { return now },
		CatalogChanged: func(context.Context) { store.changes++ },
	}, &s.api)
	return s
}

func (s *selfServe) company(t *testing.T, who, name string) Account {
	t.Helper()
	rec := call(t, s.h, http.MethodPost, "/v1/accounts", as(who), map[string]any{"name": name})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create company account: %d %s", rec.Code, rec.Body.String())
	}
	return decode[Account](t, rec.Body.Bytes())
}

// paidByInvoice is the card step's stand-in: staff put the account on a plan
// and mark it paid by invoice, for `seats` cameras (0: none recorded).
func (s *selfServe) paidByInvoice(t *testing.T, account int32, plan string, seats int) {
	t.Helper()
	path := fmt.Sprintf("/v1/staff/accounts/%d", account)
	if rec := call(t, s.h, http.MethodPatch, path, staff(), map[string]any{"plan": plan}); rec.Code != 200 {
		t.Fatalf("set plan: %d %s", rec.Code, rec.Body.String())
	}
	body := map[string]any{"source": "invoice", "status": "active"}
	if seats > 0 {
		body["camera_seats"] = seats
	}
	if rec := call(t, s.h, http.MethodPatch, path+"/billing", staff(), body); rec.Code != 200 {
		t.Fatalf("mark paid: %d %s", rec.Code, rec.Body.String())
	}
}

func (s *selfServe) location(t *testing.T, who map[string]string, account int32, body map[string]any) (Location, int, ErrorBody) {
	t.Helper()
	if body["state_id"] == nil {
		body["state_id"] = 5
	}
	rec := call(t, s.h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/locations", account), who, body)
	if rec.Code != http.StatusCreated {
		return Location{}, rec.Code, decodeError(t, rec)
	}
	return decode[Location](t, rec.Body.Bytes()), rec.Code, ErrorBody{}
}

func (s *selfServe) camera(t *testing.T, who map[string]string, account, location int32, name string) (Camera, int, ErrorBody) {
	t.Helper()
	rec := call(t, s.h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/cameras", account), who,
		map[string]any{"name": name, "rtsp_url": "rtsp://user:secret@cam.example.com:554/s1", "location_id": location})
	if rec.Code != http.StatusCreated {
		return Camera{}, rec.Code, decodeError(t, rec)
	}
	return decode[Camera](t, rec.Body.Bytes()), rec.Code, ErrorBody{}
}

func (s *selfServe) streamCalls() []string { return slices.Clone(s.store.fs.calls) }

// With self-serve off (today), a company account a customer makes is not
// billed and has no plan, exactly like one staff make: public, reviewed
// cameras only.
func TestCompanyAccountWithSelfServeOff(t *testing.T) {
	s := newSelfServe(t, false)
	acct := s.company(t, "carol", "  Acme Builders ")
	if acct.Name != "Acme Builders" || acct.Role != "admin" || !acct.AllCameras || acct.Personal ||
		acct.Billing.State != plans.StatusExempt || acct.Plan != nil {
		t.Errorf("account = %+v", acct)
	}
	if acct.Limits == nil || *acct.Limits != (AccountLimits{MaxCameras: 10, CamerasPerDay: 5}) {
		t.Errorf("limits = %+v", acct.Limits)
	}
	// It is in her list, and she is its admin.
	list := decode[struct{ Data []Account }](t, call(t, s.h, http.MethodGet, "/v1/accounts", as("carol"), nil).Body.Bytes())
	if len(list.Data) != 1 || list.Data[0].ID != acct.ID || list.Data[0].Role != "admin" {
		t.Errorf("list = %+v", list.Data)
	}
	// The same body a staff-made account has: nobody is billed.
	staffMade := decode[CreatedStaffAccount](t, call(t, s.h, http.MethodPost, "/v1/staff/accounts", staff(), map[string]any{"name": "Staff Made"}).Body.Bytes())
	if staffMade.BillingState != acct.Billing.State || staffMade.Plan != "" {
		t.Errorf("staff-made account = %+v, customer-made billing = %+v", staffMade, acct.Billing)
	}

	// A location is public and pending; a private one is refused.
	loc, code, _ := s.location(t, as("carol"), acct.ID, map[string]any{"name": "Yard"})
	if code != 201 || loc.Status != "pending" || loc.Visibility != "public" {
		t.Errorf("location = %+v (%d)", loc, code)
	}
	if _, code, e := s.location(t, as("carol"), acct.ID, map[string]any{"name": "Vault", "visibility": "private"}); code != 403 || e.Message != plans.RefusePrivate {
		t.Errorf("private location on a no-plan account: %d %+v", code, e)
	}
	// A camera is pending and public: reviewed before anyone else sees it.
	cam, code, _ := s.camera(t, as("carol"), acct.ID, loc.ID, "Gate")
	if code != 201 || cam.Status != "pending" || cam.Visibility != "public" {
		t.Errorf("camera = %+v (%d)", cam, code)
	}
	if row := s.store.camera(cam.ID); row.AutoApproved || row.Visibility != "public" {
		t.Errorf("stored camera = %+v", row)
	}
	if got := s.streamCalls(); !slices.Equal(got, []string{"create new-1"}) {
		t.Errorf("stream calls = %v", got)
	}
}

// With self-serve on, a company account starts unpaid: a shell with members
// and invitations, no location, no camera, and nothing started on the
// streaming server.
func TestCompanyAccountWithSelfServeOn(t *testing.T) {
	s := newSelfServe(t, true)
	acct := s.company(t, "carol", "Acme Builders")
	if acct.Billing.State != plans.StatusUnpaid || acct.Role != "admin" || acct.Plan != nil {
		t.Errorf("account = %+v", acct)
	}
	token := bearer(func() string {
		s.store.apiAccess[acct.ID] = true
		rec := call(t, s.h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/tokens", acct.ID), as("carol"),
			map[string]any{"name": "ci", "scopes": []string{"write:cameras", "write:locations"}})
		if rec.Code != 201 {
			t.Fatalf("token: %d %s", rec.Code, rec.Body.String())
		}
		return decode[createdToken](t, rec.Body.Bytes()).Token
	}())

	// Staff make it a location to aim a camera at (through the store: the
	// API refuses them too, below).
	one := acct.ID
	s.store.locations = map[int32]db.GetSublocationForOwnerRow{
		300: {SublocationID: 300, Name: "Yard", StateID: 5, Status: "approved", Visibility: "public", AccountID: &one},
	}
	for who, hdr := range map[string]map[string]string{"admin": as("carol"), "token": token, "staff": staff()} {
		if _, code, e := s.location(t, hdr, acct.ID, map[string]any{"name": "Yard"}); code != 403 || e.Message != plans.RefuseUnpaid {
			t.Errorf("%s adds a location to an unpaid account: %d %+v", who, code, e)
		}
		if _, code, e := s.location(t, hdr, acct.ID, map[string]any{"name": "Yard", "visibility": "private"}); code != 403 || e.Message != plans.RefuseUnpaid {
			t.Errorf("%s adds a private location to an unpaid account: %d %+v", who, code, e)
		}
		if _, code, e := s.camera(t, hdr, acct.ID, 300, "Gate"); code != 403 || e.Message != plans.RefuseUnpaid {
			t.Errorf("%s adds a camera to an unpaid account: %d %+v", who, code, e)
		}
	}
	if got := s.streamCalls(); len(got) != 0 {
		t.Fatalf("an unpaid account reached the streaming server: %v", got)
	}
	if len(s.store.cameras) != 0 || len(s.store.locs) != 0 {
		t.Errorf("rows were stored for an unpaid account: %d cameras, %d locations", len(s.store.cameras), len(s.store.locs))
	}

	// Members and invitations work, up to 20 waiting.
	invite := fmt.Sprintf("/v1/accounts/%d/invites", acct.ID)
	for i := 0; i < maxUnpaidInvites; i++ {
		if rec := call(t, s.h, http.MethodPost, invite, as("carol"), map[string]any{"role": "viewer"}); rec.Code != 201 {
			t.Fatalf("invite %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if rec := call(t, s.h, http.MethodPost, invite, as("carol"), map[string]any{"role": "viewer"}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("invite 21 on an unpaid account: %d", rec.Code)
	}
	if rec := call(t, s.h, http.MethodGet, fmt.Sprintf("/v1/accounts/%d/members", acct.ID), as("carol"), nil); rec.Code != 200 {
		t.Errorf("members: %d", rec.Code)
	}
	if rec := call(t, s.h, http.MethodGet, fmt.Sprintf("/v1/accounts/%d/billing", acct.ID), as("carol"), nil); rec.Code != 200 {
		t.Errorf("billing: %d", rec.Code)
	}

	// Paid (by invoice, in place of the card step): it can add at once, and
	// the invitation cap is gone.
	s.paidByInvoice(t, acct.ID, plans.Pro, 0)
	if _, code, e := s.location(t, as("carol"), acct.ID, map[string]any{"name": "Yard"}); code != 201 {
		t.Errorf("location after payment: %d %+v", code, e)
	}
	if rec := call(t, s.h, http.MethodPost, invite, as("carol"), map[string]any{"role": "viewer"}); rec.Code != 201 {
		t.Errorf("invite after payment: %d", rec.Code)
	}
}

// One person may hold 3 accounts they made that were never paid for, and may
// make 3 in 24 hours. Staff, and accounts on a plan, do not count.
func TestCompanyAccountLimits(t *testing.T) {
	for _, on := range []bool{false, true} {
		s := newSelfServe(t, on)
		var made []Account
		for i := 0; i < maxIdleCompanyAccounts; i++ {
			made = append(made, s.company(t, "carol", fmt.Sprintf("Co %d", i)))
		}
		rec := call(t, s.h, http.MethodPost, "/v1/accounts", as("carol"), map[string]any{"name": "One too many"})
		if e := decodeError(t, rec); rec.Code != http.StatusTooManyRequests || !strings.Contains(e.Message, "not on a plan") {
			t.Errorf("self-serve %v: a 4th idle account: %d %+v", on, rec.Code, e)
		}
		// Someone else is not affected.
		s.company(t, "dave", "Dave's")

		// All three are paid for: none is idle now, but three were made today.
		for _, a := range made {
			s.paidByInvoice(t, a.ID, plans.Essential, 0)
		}
		rec = call(t, s.h, http.MethodPost, "/v1/accounts", as("carol"), map[string]any{"name": "Fourth today"})
		if e := decodeError(t, rec); rec.Code != http.StatusTooManyRequests || !strings.Contains(e.Message, "24 hours") {
			t.Errorf("self-serve %v: a 4th account in a day: %d %+v", on, rec.Code, e)
		}
		// A day later she can.
		*s.now = s.now.Add(25 * time.Hour)
		s.company(t, "carol", "Next day")

		// Staff are not bound (they make accounts for customers).
		for i := 0; i < 5; i++ {
			if rec := call(t, s.h, http.MethodPost, "/v1/accounts", staff(), map[string]any{"name": "By staff"}); rec.Code != 201 {
				t.Errorf("self-serve %v: staff account %d: %d %s", on, i+1, rec.Code, rec.Body.String())
			}
		}
	}

	// Who may call it, and with what.
	s := newSelfServe(t, true)
	tok := mustCreate(t, s.h, "write:members")
	if rec := call(t, s.h, http.MethodPost, "/v1/accounts", bearer(tok.Token), map[string]any{"name": "By token"}); rec.Code != http.StatusForbidden {
		t.Errorf("a token makes an account: %d", rec.Code)
	}
	if rec := call(t, s.h, http.MethodPost, "/v1/accounts", nil, map[string]any{"name": "Anonymous"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("no credential: %d", rec.Code)
	}
	if rec := call(t, s.h, http.MethodPost, "/v1/accounts", as("carol"), map[string]any{"name": "   "}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("blank name: %d", rec.Code)
	}
	if rec := call(t, s.h, http.MethodPost, "/v1/accounts", as("carol"), map[string]any{"name": strings.Repeat("x", maxAccountName+1)}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("long name: %d", rec.Code)
	}
}

// The review rule, on a paying account: a private location is approved at
// once and a camera added to it is live at once, private, with no review;
// its members watch it straight away and nobody else can; anything public is
// still pending; and only staff, confirming, make it public.
func TestPaidAccountSkipsReviewForPrivateCameras(t *testing.T) {
	s := newSelfServe(t, true)
	acct := s.company(t, "carol", "Acme Builders")
	s.paidByInvoice(t, acct.ID, plans.Pro, 2)
	s.store.members[acct.ID]["vic"] = "viewer"
	carol, vic, mallory := as("carol"), as("vic"), as("mallory")

	// Its limit is the cameras it pays for.
	list := decode[struct{ Data []Account }](t, call(t, s.h, http.MethodGet, "/v1/accounts", carol, nil).Body.Bytes())
	if l := list.Data[0].Limits; l == nil || *l != (AccountLimits{MaxCameras: 2, CamerasPerDay: 5, FromPlan: true}) {
		t.Errorf("limits = %+v", l)
	}

	// A location is private unless it asks otherwise, and approved at once.
	loc, code, e := s.location(t, carol, acct.ID, map[string]any{"name": "Tower Crane"})
	if code != 201 || loc.Status != "approved" || loc.Visibility != "private" {
		t.Fatalf("location = %+v (%d %+v)", loc, code, e)
	}
	if row := s.store.loc(loc.ID); !row.AutoApproved {
		t.Error("the location is not marked as unreviewed")
	}
	// A camera there is live and private itself, with one stream started.
	cam, code, e := s.camera(t, carol, acct.ID, loc.ID, "Crane Cam")
	if code != 201 || cam.Status != "active" || cam.Visibility != "private" || cam.Service != "on" || cam.Playback.URL == "" {
		t.Fatalf("camera = %+v (%d %+v)", cam, code, e)
	}
	if row := s.store.camera(cam.ID); !row.AutoApproved || row.Visibility != "private" || row.Status != "active" {
		t.Errorf("stored camera = %+v", row)
	}
	if got := s.streamCalls(); !slices.Equal(got, []string{"create new-1"}) {
		t.Errorf("stream calls = %v", got)
	}

	// Its members can watch at once: the camera and its still. Nobody else
	// is told it exists.
	camPath := fmt.Sprintf("/v1/cameras/%d", cam.ID)
	for name, hdr := range map[string]map[string]string{"admin": carol, "viewer": vic, "staff": staff()} {
		if rec := call(t, s.h, http.MethodGet, camPath, hdr, nil); rec.Code != 200 {
			t.Errorf("%s reads the camera: %d", name, rec.Code)
		}
		if rec := call(t, s.h, http.MethodGet, camPath+"/still.jpg", hdr, nil); rec.Code != 200 {
			t.Errorf("%s reads its still: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	for _, target := range []string{camPath, camPath + "/still.jpg", camPath + "/frames/days", fmt.Sprintf("/v1/locations/%d", loc.ID),
		fmt.Sprintf("/v1/accounts/%d/cameras", acct.ID)} {
		if rec := call(t, s.h, http.MethodGet, target, mallory, nil); rec.Code != http.StatusNotFound {
			t.Errorf("a non-member reads %s: %d", target, rec.Code)
		}
	}

	// Anything public is reviewed, as on every account.
	pubLoc, code, _ := s.location(t, carol, acct.ID, map[string]any{"name": "Street View", "visibility": "public"})
	if code != 201 || pubLoc.Status != "pending" || pubLoc.Visibility != "public" || s.store.loc(pubLoc.ID).AutoApproved {
		t.Errorf("public location = %+v", pubLoc)
	}
	pubCam, code, _ := s.camera(t, carol, acct.ID, pubLoc.ID, "Street Cam")
	if code != 201 || pubCam.Status != "pending" || pubCam.Visibility != "public" || s.store.camera(pubCam.ID).AutoApproved {
		t.Errorf("camera at a public location = %+v", pubCam)
	}

	// Two cameras are what it pays for: a third is refused before anything
	// is started.
	before := len(s.streamCalls())
	if _, code, e := s.camera(t, carol, acct.ID, loc.ID, "Third"); code != http.StatusTooManyRequests ||
		!strings.Contains(e.Message, "covers 2 cameras") || !strings.Contains(e.Message, "add a camera to your plan") {
		t.Errorf("past the seats: %d %+v", code, e)
	}
	if got := len(s.streamCalls()); got != before {
		t.Errorf("a refused camera reached the streaming server: %v", s.streamCalls())
	}

	// ── Customers cannot change visibility; staff must confirm ──
	visPath := camPath + "/visibility"
	if rec := call(t, s.h, http.MethodPut, visPath, carol, map[string]any{"visibility": "public", "confirm_unreviewed": true}); rec.Code != http.StatusForbidden {
		t.Errorf("an account admin changes visibility: %d", rec.Code)
	}
	if rec := call(t, s.h, http.MethodPatch, camPath, carol, map[string]any{"name": "Renamed", "visibility": "public"}); rec.Code == 200 {
		if s.store.camera(cam.ID).Visibility != "private" {
			t.Error("update-camera changed the visibility")
		}
	}

	// Staff see it as unreviewed, alone in the "new private cameras" list.
	unreviewed := decode[struct{ Data []StaffCamera }](t, call(t, s.h, http.MethodGet, "/v1/staff/cameras?unreviewed=true", staff(), nil).Body.Bytes())
	if len(unreviewed.Data) != 1 || unreviewed.Data[0].ID != cam.ID || !unreviewed.Data[0].Unreviewed {
		t.Errorf("unreviewed cameras = %+v", unreviewed.Data)
	}
	everything := decode[struct{ Data []StaffCamera }](t, call(t, s.h, http.MethodGet, "/v1/staff/cameras", staff(), nil).Body.Bytes())
	if len(everything.Data) != 2 {
		t.Errorf("every camera = %d rows, want 2", len(everything.Data))
	}

	rec := call(t, s.h, http.MethodPut, visPath, staff(), map[string]any{"visibility": "public"})
	if e := decodeError(t, rec); rec.Code != http.StatusUnprocessableEntity || len(e.Fields) != 1 || e.Fields[0].Field != "body.confirm_unreviewed" {
		t.Errorf("unconfirmed publish of an unreviewed camera: %d %+v", rec.Code, e)
	}
	if row := s.store.camera(cam.ID); row.Visibility != "private" || !row.AutoApproved {
		t.Errorf("an unconfirmed publish changed the camera: %+v", row)
	}
	locVis := fmt.Sprintf("/v1/locations/%d/visibility", loc.ID)
	if rec := call(t, s.h, http.MethodPut, locVis, staff(), map[string]any{"visibility": "public"}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("unconfirmed publish of an unreviewed location: %d %s", rec.Code, rec.Body.String())
	}
	// Setting it private again needs nothing, and is no review.
	if rec := call(t, s.h, http.MethodPut, visPath, staff(), map[string]any{"visibility": "private"}); rec.Code != 200 || !decode[StaffCamera](t, rec.Body.Bytes()).Unreviewed {
		t.Errorf("private to private: %d %s", rec.Code, rec.Body.String())
	}
	// Confirmed: public, and no longer unreviewed.
	rec = call(t, s.h, http.MethodPut, visPath, staff(), map[string]any{"visibility": "public", "confirm_unreviewed": true})
	if got := decode[StaffCamera](t, rec.Body.Bytes()); rec.Code != 200 || got.CameraVisibility != "public" || got.Unreviewed {
		t.Errorf("confirmed publish: %d %+v", rec.Code, got)
	}
	// The location is still private, so the camera still is, in effect.
	if got := decode[Camera](t, call(t, s.h, http.MethodGet, camPath, carol, nil).Body.Bytes()); got.Visibility != "private" {
		t.Errorf("camera at a private location reads %q", got.Visibility)
	}
	rec = call(t, s.h, http.MethodPut, locVis, staff(), map[string]any{"visibility": "public", "confirm_unreviewed": true})
	if got := decode[StaffLocation](t, rec.Body.Bytes()); rec.Code != 200 || got.Visibility != "public" || got.Unreviewed {
		t.Errorf("confirmed publish of the location: %d %+v", rec.Code, got)
	}
	// Reviewed rows go back and forth without confirming again.
	for _, v := range []string{"private", "public"} {
		if rec := call(t, s.h, http.MethodPut, visPath, staff(), map[string]any{"visibility": v}); rec.Code != 200 {
			t.Errorf("a reviewed camera to %s: %d", v, rec.Code)
		}
	}
	if rec := call(t, s.h, http.MethodPut, "/v1/cameras/9999/visibility", staff(), map[string]any{"visibility": "public"}); rec.Code != http.StatusNotFound {
		t.Errorf("visibility of a missing camera: %d", rec.Code)
	}
	if rec := call(t, s.h, http.MethodPut, "/v1/locations/9999/visibility", staff(), map[string]any{"visibility": "public"}); rec.Code != http.StatusNotFound {
		t.Errorf("visibility of a missing location: %d", rec.Code)
	}
}

// A paying account that lapses adds nothing and starts no stream; one that
// is frozen by staff neither.
func TestFrozenPaidAccountStartsNoStream(t *testing.T) {
	for name, freeze := range offStates() {
		if name == "unpaid" {
			continue // TestCompanyAccountWithSelfServeOn
		}
		s := newSelfServe(t, true)
		acct := s.company(t, "carol", "Acme Builders")
		s.paidByInvoice(t, acct.ID, plans.Pro, 5)
		loc, code, _ := s.location(t, as("carol"), acct.ID, map[string]any{"name": "Yard"})
		if code != 201 {
			t.Fatalf("%s: location: %d", name, code)
		}
		s.store.setBilling(acct.ID, func(b *db.GetAccountBillingRow) {
			b.GraceEndsAt = pgts(s.now.Add(-time.Minute)) // "past due, grace over" reads testNow otherwise
			freeze(b)
			if b.BillingStatus == plans.StatusPastDue {
				b.GraceEndsAt = pgts(s.now.Add(-time.Minute))
			}
		})
		if _, code, e := s.camera(t, as("carol"), acct.ID, loc.ID, "Gate"); code != 403 || e.Message != plans.RefuseFrozen {
			t.Errorf("%s: camera: %d %+v", name, code, e)
		}
		if _, code, e := s.location(t, as("carol"), acct.ID, map[string]any{"name": "Second"}); code != 403 || e.Message != plans.RefuseFrozen {
			t.Errorf("%s: location: %d %+v", name, code, e)
		}
		if got := s.streamCalls(); len(got) != 0 {
			t.Errorf("%s: the streaming server was touched: %v", name, got)
		}
	}
}

// Everything that existed before behaves as before: an account nobody bills
// with no plan, and a person's own account whatever is recorded on it, get
// public, pending rows and the fixed limits.
func TestReviewRuleLeavesOldAccountsAlone(t *testing.T) {
	h, _, store := testRouterWithStore(t) // limits 7 and 2
	seedLocations(store)
	store.personal = map[int32]bool{2: true}
	// Account 2 is bob's own account; staff once recorded a plan, an active
	// status and seats on it.
	store.plans = map[int32]db.GetAccountPlanRow{2: {Plan: pgText(plans.Pro)}}
	seats := int32(1)
	store.setBilling(2, func(b *db.GetAccountBillingRow) {
		b.BillingStatus, b.BillingSource, b.CameraSeats = plans.StatusActive, pgText("invoice"), &seats
	})
	two := int32(2)
	store.locations[9] = db.GetSublocationForOwnerRow{SublocationID: 9, Name: "Elsewhere", StateID: 6, Status: "approved", Visibility: "private", AccountID: &two}

	for account, who := range map[int32]string{1: "alice", 2: "bob"} {
		rec := call(t, h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/locations", account), as(who), map[string]any{"name": "New Place", "state_id": 5})
		loc := decode[Location](t, rec.Body.Bytes())
		if rec.Code != 201 || loc.Status != "pending" || loc.Visibility != "public" || store.loc(loc.ID).AutoApproved {
			t.Errorf("account %d: location = %+v (%d)", account, loc, rec.Code)
		}
		rec = call(t, h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/locations", account), as(who), map[string]any{"name": "Vault", "state_id": 5, "visibility": "private"})
		if e := decodeError(t, rec); rec.Code != 403 || e.Message != plans.RefusePrivate {
			t.Errorf("account %d: private location: %d %+v", account, rec.Code, e)
		}
		accts := decode[struct{ Data []Account }](t, call(t, h, http.MethodGet, "/v1/accounts", as(who), nil).Body.Bytes())
		if l := accts.Data[0].Limits; l == nil || *l != (AccountLimits{MaxCameras: 7, CamerasPerDay: 2}) {
			t.Errorf("account %d: limits = %+v", account, l)
		}
	}
	// Even at a location staff made private, a personal account's camera is reviewed.
	rec := call(t, h, http.MethodPost, "/v1/accounts/2/cameras", as("bob"),
		map[string]any{"name": "Own", "rtsp_url": "rtsp://cam.example.com/s", "location_id": 9})
	cam := decode[Camera](t, rec.Body.Bytes())
	if rec.Code != 201 || cam.Status != "pending" || store.camera(cam.ID).AutoApproved || store.camera(cam.ID).Visibility != "public" {
		t.Errorf("personal account camera = %+v (%d)", cam, rec.Code)
	}
	// And its second camera is allowed: seats do not bind a personal account.
	if rec := call(t, h, http.MethodPost, "/v1/accounts/2/cameras", as("bob"),
		map[string]any{"name": "Own 2", "rtsp_url": "rtsp://cam.example.com/s", "location_id": 9}); rec.Code != 201 {
		t.Errorf("personal account, second camera: %d %s", rec.Code, rec.Body.String())
	}
}

// An account staff put on a plan without billing it (a comp, or a customer
// from before billing) is paying service too: the rule is Resolve's answer,
// not who made the account.
func TestExemptAccountOnAPlanSkipsReviewForPrivate(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	store.plans = map[int32]db.GetAccountPlanRow{1: {Plan: pgText(plans.Essential)}}
	rec := call(t, h, http.MethodPost, "/v1/accounts/1/locations", as("alice"), map[string]any{"name": "Site", "state_id": 5})
	loc := decode[Location](t, rec.Body.Bytes())
	if rec.Code != 201 || loc.Status != "approved" || loc.Visibility != "private" {
		t.Fatalf("location = %+v (%d)", loc, rec.Code)
	}
	rec = call(t, h, http.MethodPost, "/v1/accounts/1/cameras", as("alice"),
		map[string]any{"name": "Cam", "rtsp_url": "rtsp://cam.example.com/s", "location_id": loc.ID})
	if cam := decode[Camera](t, rec.Body.Bytes()); rec.Code != 201 || cam.Status != "active" || cam.Visibility != "private" {
		t.Errorf("camera = %+v (%d)", cam, rec.Code)
	}
}
