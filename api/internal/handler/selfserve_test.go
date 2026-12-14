package handler

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// The review rule and the unpaid shell on the unversioned /me create paths
// (DAN-627). They share plans.Creation with /v1 through accountCreating, so
// these pin that the old routes cannot be used to get round either.

func paidRow(seats int32) db.GetAccountPlanRow {
	return db.GetAccountPlanRow{Plan: pgtype.Text{String: plans.Pro, Valid: true}, BillingStatus: plans.StatusActive, CameraSeats: &seats}
}

func meErr(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	return decode[map[string]string](t, rec)["error"]
}

func TestMeCreateOnAPaidAccount(t *testing.T) {
	h := newOwnerHarness(t, true)
	ctx := as(userA, "")
	acct := h.store.addAccount("Acme Builders", userA)
	h.store.billing[acct] = paidRow(2)
	in := `,"account_id":` + itos(acct) + `}`

	// Private is the default there: approved at once, unreviewed.
	rec := h.do(ctx, http.MethodPost, "/me/sublocations", `{"name":"Tower Crane","state_id":1`+in)
	wantStatus(t, rec, http.StatusCreated)
	loc := decode[db.GetSublocationForOwnerRow](t, rec)
	if loc.Status != statusApproved || loc.Visibility != plans.Private || !h.store.autoSubs[loc.SublocationID] {
		t.Fatalf("location = %s/%s auto=%v", loc.Status, loc.Visibility, h.store.autoSubs[loc.SublocationID])
	}
	cam := func(sub int32) *httptest.ResponseRecorder {
		return h.do(ctx, http.MethodPost, "/me/videos", `{"title":"Cam","rtsp_url":"rtsp://h/x","sublocation_id":`+strconv.Itoa(int(sub))+`}`)
	}
	rec = cam(loc.SublocationID)
	wantStatus(t, rec, http.StatusCreated)
	v := decode[db.GetVideoForOwnerRow](t, rec)
	if v.Status != statusActive || v.Visibility != plans.Private || !h.store.autoVids[v.VideoID] {
		t.Errorf("camera = %s/%s auto=%v", v.Status, v.Visibility, h.store.autoVids[v.VideoID])
	}
	// A member sees it; someone else's list does not have it.
	if mine := decode[[]db.GetVideoForOwnerRow](t, h.do(ctx, http.MethodGet, "/me/videos", "")); len(mine) != 1 {
		t.Errorf("member's cameras = %d, want 1", len(mine))
	}
	if theirs := decode[[]db.GetVideoForOwnerRow](t, h.do(as(userB, ""), http.MethodGet, "/me/videos", "")); len(theirs) != 0 {
		t.Errorf("a non-member lists %d cameras", len(theirs))
	}

	// Public is asked for: reviewed like anywhere else.
	rec = h.do(ctx, http.MethodPost, "/me/sublocations", `{"name":"Street","state_id":1,"visibility":"public"`+in)
	wantStatus(t, rec, http.StatusCreated)
	pub := decode[db.GetSublocationForOwnerRow](t, rec)
	if pub.Status != statusPending || pub.Visibility != plans.Public || h.store.autoSubs[pub.SublocationID] {
		t.Errorf("public location = %s/%s", pub.Status, pub.Visibility)
	}
	rec = cam(pub.SublocationID)
	wantStatus(t, rec, http.StatusCreated)
	if v := decode[db.GetVideoForOwnerRow](t, rec); v.Status != statusPending || v.Visibility != plans.Public || h.store.autoVids[v.VideoID] {
		t.Errorf("camera at a public location = %s/%s", v.Status, v.Visibility)
	}
	wantStatus(t, h.do(ctx, http.MethodPost, "/me/sublocations", `{"name":"X","state_id":1,"visibility":"hidden"`+in), http.StatusBadRequest)

	// It pays for two cameras: the third is refused before Restreamer hears of it.
	rec = cam(loc.SublocationID)
	wantStatus(t, rec, http.StatusTooManyRequests)
	if msg := meErr(t, rec); !strings.Contains(msg, "covers 2 cameras") {
		t.Errorf("seat message = %q", msg)
	}
	if got := len(h.rs.ingestConfigs()); got != 2 {
		t.Errorf("ingest processes = %d, want 2", got)
	}
}

func TestMeCreateRefusedStartsNoIngest(t *testing.T) {
	past := pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}
	pro := pgtype.Text{String: plans.Pro, Valid: true}
	for name, tc := range map[string]struct {
		row  db.GetAccountPlanRow
		want string
	}{
		"unpaid":              {db.GetAccountPlanRow{BillingStatus: plans.StatusUnpaid}, plans.RefuseUnpaid},
		"unpaid with a plan":  {db.GetAccountPlanRow{Plan: pro, BillingStatus: plans.StatusUnpaid}, plans.RefuseUnpaid},
		"frozen":              {db.GetAccountPlanRow{Plan: pro, BillingStatus: plans.StatusFrozen}, plans.RefuseFrozen},
		"ended":               {db.GetAccountPlanRow{Plan: pro, BillingStatus: plans.StatusEnded}, plans.RefuseFrozen},
		"past due, grace run": {db.GetAccountPlanRow{Plan: pro, BillingStatus: plans.StatusPastDue, GraceEndsAt: past}, plans.RefuseFrozen},
	} {
		h := newOwnerHarness(t, true)
		ctx := as(userA, "")
		acct := h.store.addAccount("Acme", userA)
		// A location from when it was in service.
		sub := h.store.addSub(userA, statusApproved, 1)
		h.store.moveSub(sub, acct)
		h.store.billing[acct] = tc.row

		rec := h.do(ctx, http.MethodPost, "/me/videos", `{"title":"Cam","rtsp_url":"rtsp://h/x","sublocation_id":`+itos(sub)+`}`)
		wantStatus(t, rec, http.StatusForbidden)
		if msg := meErr(t, rec); msg != tc.want {
			t.Errorf("%s: camera refusal = %q, want %q", name, msg, tc.want)
		}
		for _, vis := range []string{"", `,"visibility":"private"`, `,"visibility":"public"`} {
			rec = h.do(ctx, http.MethodPost, "/me/sublocations", `{"name":"Yard","state_id":1,"account_id":`+itos(acct)+vis+`}`)
			wantStatus(t, rec, http.StatusForbidden)
			if msg := meErr(t, rec); msg != tc.want {
				t.Errorf("%s: location refusal = %q, want %q", name, msg, tc.want)
			}
		}
		if got := h.rs.ingestConfigs(); len(got) != 0 {
			t.Errorf("%s: %d ingest processes were created for a refused camera", name, len(got))
		}
		if len(h.store.vids) != 0 || len(h.store.subs) != 1 {
			t.Errorf("%s: rows were stored: %d cameras, %d locations", name, len(h.store.vids), len(h.store.subs))
		}
	}
}

// A personal account, and an account nobody bills with no plan, are as they
// were: public, pending, 10 cameras, and no private locations.
func TestMeCreateUnchangedForOldAccounts(t *testing.T) {
	h := newOwnerHarness(t, true)
	shared := h.store.addAccount("Old Shared", userB)
	// userA's personal account, with a plan and seats recorded on it.
	personalSub := h.store.addSub(userA, statusApproved, 1)
	personal := *h.store.sub(personalSub).AccountID
	h.store.billing[personal] = paidRow(1)

	for _, tc := range []struct {
		user string
		acct int32
	}{{userA, personal}, {userB, shared}} {
		ctx := as(tc.user, "")
		in := `,"account_id":` + itos(tc.acct) + `}`
		rec := h.do(ctx, http.MethodPost, "/me/sublocations", `{"name":"Place","state_id":1`+in)
		wantStatus(t, rec, http.StatusCreated)
		loc := decode[db.GetSublocationForOwnerRow](t, rec)
		if loc.Status != statusPending || loc.Visibility != plans.Public || h.store.autoSubs[loc.SublocationID] {
			t.Errorf("%s: location = %s/%s", tc.user, loc.Status, loc.Visibility)
		}
		rec = h.do(ctx, http.MethodPost, "/me/sublocations", `{"name":"Vault","state_id":1,"visibility":"private"`+in)
		wantStatus(t, rec, http.StatusForbidden)
		if msg := meErr(t, rec); msg != plans.RefusePrivate {
			t.Errorf("%s: private location refusal = %q", tc.user, msg)
		}
		for i := 0; i < 2; i++ { // more than the one seat recorded on the personal account
			rec = h.do(ctx, http.MethodPost, "/me/videos", `{"title":"Cam","rtsp_url":"rtsp://h/x","sublocation_id":`+itos(loc.SublocationID)+`}`)
			wantStatus(t, rec, http.StatusCreated)
			if v := decode[db.GetVideoForOwnerRow](t, rec); v.Status != statusPending || v.Visibility != plans.Public || h.store.autoVids[v.VideoID] {
				t.Errorf("%s: camera = %s/%s", tc.user, v.Status, v.Visibility)
			}
		}
	}
	me := decode[map[string]any](t, h.do(as(userA, ""), http.MethodGet, "/me", ""))
	if l := me["limits"].(map[string]any); l["max_cameras"] != float64(ownerMaxCameras) || l["per_day"] != float64(ownerCamerasPerDay) {
		t.Errorf("/me limits = %v", l)
	}
}

// The unversioned switch asks for the same confirmation as /v1.
func TestSetVisibilityOfAnUnreviewedRow(t *testing.T) {
	store := fakeVisibilityStore{
		videos: map[int32]string{1: "private"}, subs: map[int32]string{2: "private"},
		autoVideos: map[int32]bool{1: true}, autoSubs: map[int32]bool{2: true},
	}
	r := chi.NewRouter()
	r.Put("/videos/{id}/visibility", SetVideoVisibility(store, newTestCache(t)))
	r.Put("/sublocations/{id}/visibility", SetSublocationVisibility(store, newTestCache(t)))
	put := func(target, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, target, strings.NewReader(body)))
		return rec
	}
	for target, stored := range map[string]func() (string, bool){
		"/videos/1/visibility":       func() (string, bool) { return store.videos[1], store.autoVideos[1] },
		"/sublocations/2/visibility": func() (string, bool) { return store.subs[2], store.autoSubs[2] },
	} {
		rec := put(target, `{"visibility":"public"}`)
		if vis, auto := stored(); rec.Code != http.StatusUnprocessableEntity || vis != "private" || !auto {
			t.Errorf("%s unconfirmed: %d, stored %s auto=%v", target, rec.Code, vis, auto)
		}
		if !strings.Contains(rec.Body.String(), "confirm_unreviewed") {
			t.Errorf("%s: the refusal does not name confirm_unreviewed: %s", target, rec.Body.String())
		}
		if rec := put(target, `{"visibility":"private"}`); rec.Code != http.StatusOK {
			t.Errorf("%s private to private: %d", target, rec.Code)
		}
		rec = put(target, `{"visibility":"public","confirm_unreviewed":true}`)
		if vis, auto := stored(); rec.Code != http.StatusOK || vis != "public" || auto {
			t.Errorf("%s confirmed: %d, stored %s auto=%v", target, rec.Code, vis, auto)
		}
	}
	if rec := put("/videos/9/visibility", `{"visibility":"public"}`); rec.Code != http.StatusNotFound {
		t.Errorf("missing camera: %d", rec.Code)
	}
}

// The review findings on the unversioned routes (DAN-627): the /me create
// paths share billing.AddCamera and the block list with /api/v1, so the old
// routes cannot be used to get round the seats, the review switch, or a
// rejection.
func TestMeSeatsReviewSwitchAndBlocks(t *testing.T) {
	h := newOwnerHarness(t, true)
	ctx := as(userA, "")
	acct := h.store.addAccount("Acme Builders", userA)
	h.store.billing[acct] = paidRow(3)
	in := `,"account_id":` + itos(acct) + `}`
	rec := h.do(ctx, http.MethodPost, "/me/sublocations", `{"name":"North Yard","state_id":1`+in)
	wantStatus(t, rec, http.StatusCreated)
	loc := decode[db.GetSublocationForOwnerRow](t, rec)
	cam := func(path string) *httptest.ResponseRecorder {
		return h.do(ctx, http.MethodPost, "/me/videos", `{"title":"Cam","rtsp_url":"rtsp://u:p@cam.example.test/`+path+`","sublocation_id":`+strconv.Itoa(int(loc.SublocationID))+`}`)
	}
	var vids []db.GetVideoForOwnerRow
	for _, p := range []string{"a", "b", "c"} {
		rec := cam(p)
		wantStatus(t, rec, http.StatusCreated)
		vids = append(vids, decode[db.GetVideoForOwnerRow](t, rec))
	}
	if got := h.store.srcKeys[vids[0].VideoID]; got != "cam.example.test/a" {
		t.Errorf("stored source key = %q", got)
	}

	// The account now pays for two cameras and has three private ones.
	h.store.billing[acct] = paidRow(2)
	const msg = "You are paying for 2 cameras and have 3. Remove cameras or add seats."
	ingests := len(h.rs.ingestConfigs())
	rec = cam("d")
	wantStatus(t, rec, http.StatusTooManyRequests)
	if got := meErr(t, rec); got != msg {
		t.Errorf("adding while over seats: %q", got)
	}
	if got := len(h.rs.ingestConfigs()); got != ingests {
		t.Errorf("a refused camera started an ingest: %d -> %d", ingests, got)
	}
	vid := "/me/videos/" + strconv.Itoa(int(vids[0].VideoID))
	wantStatus(t, h.do(ctx, http.MethodPost, vid+"/pause", ""), http.StatusOK)
	rec = h.do(ctx, http.MethodPost, vid+"/resume", "")
	wantStatus(t, rec, http.StatusForbidden)
	if got := meErr(t, rec); got != msg {
		t.Errorf("resuming while over seats: %q", got)
	}
	h.store.billing[acct] = paidRow(5)
	wantStatus(t, h.do(ctx, http.MethodPost, vid+"/resume", ""), http.StatusOK)

	// Staff turn the unreviewed camera down on the old route: the same
	// address comes back pending, not live.
	wantStatus(t, h.do(adminCtx, http.MethodPost, "/videos/"+strconv.Itoa(int(vids[1].VideoID))+"/reject", `{"note":"not theirs"}`), http.StatusOK)
	wantStatus(t, h.do(ctx, http.MethodDelete, "/me/videos/"+strconv.Itoa(int(vids[1].VideoID)), ""), http.StatusNoContent)
	rec = h.do(ctx, http.MethodPost, "/me/videos", `{"title":"Again","rtsp_url":"rtsp://x:y@CAM.example.test:554/b/","sublocation_id":`+strconv.Itoa(int(loc.SublocationID))+`}`)
	wantStatus(t, rec, http.StatusCreated)
	again := decode[db.GetVideoForOwnerRow](t, rec)
	if again.Status != statusPending || again.Visibility != plans.Private || h.store.autoVids[again.VideoID] ||
		!strings.Contains(h.store.vidReason[again.VideoID], "not theirs") {
		t.Errorf("the rejected camera again = %s/%s auto=%v reason=%q", again.Status, again.Visibility, h.store.autoVids[again.VideoID], h.store.vidReason[again.VideoID])
	}
	if strings.Contains(rec.Body.String(), "not theirs") {
		t.Errorf("the owner was shown the review reason: %s", rec.Body.String())
	}
	// A pending camera turned down records nothing.
	blocks := len(h.store.blocks)
	wantStatus(t, h.do(adminCtx, http.MethodPost, "/videos/"+strconv.Itoa(int(again.VideoID))+"/reject", `{}`), http.StatusOK)
	if len(h.store.blocks) != blocks {
		t.Error("rejecting a pending camera recorded a block")
	}

	// A location name staff turned down (recorded through /api/v1) is held
	// here too.
	h.store.blocks[fakeBlockKey(acct, "location", "south yard")] = db.AccountReviewBlock{AccountID: acct, Kind: "location", MatchKey: "south yard", Note: "no", CreatedAt: time.Now()}
	rec = h.do(ctx, http.MethodPost, "/me/sublocations", `{"name":"South  YARD","state_id":1`+in)
	wantStatus(t, rec, http.StatusCreated)
	if l := decode[db.GetSublocationForOwnerRow](t, rec); l.Status != statusPending || l.Visibility != plans.Private || h.store.autoSubs[l.SublocationID] || h.store.subReasons[l.SublocationID] == "" {
		t.Errorf("a blocked location name = %s/%s auto=%v", l.Status, l.Visibility, h.store.autoSubs[l.SublocationID])
	}

	// The account's "review everything" switch.
	row := paidRow(5)
	row.AlwaysReview = true
	h.store.billing[acct] = row
	rec = cam("e")
	wantStatus(t, rec, http.StatusCreated)
	if v := decode[db.GetVideoForOwnerRow](t, rec); v.Status != statusPending || v.Visibility != plans.Private || h.store.autoVids[v.VideoID] ||
		h.store.vidReason[v.VideoID] != plans.ReasonAlwaysReview {
		t.Errorf("with always_review = %s/%s reason %q", v.Status, v.Visibility, h.store.vidReason[v.VideoID])
	}
	rec = h.do(ctx, http.MethodPost, "/me/sublocations", `{"name":"East","state_id":1`+in)
	wantStatus(t, rec, http.StatusCreated)
	if l := decode[db.GetSublocationForOwnerRow](t, rec); l.Status != statusPending || h.store.autoSubs[l.SublocationID] {
		t.Errorf("a location with always_review = %s", l.Status)
	}
}
