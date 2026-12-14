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
