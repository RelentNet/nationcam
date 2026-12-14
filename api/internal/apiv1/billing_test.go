package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// notices records what the Notifier was told.
type notices struct{ kinds []string }

func (n *notices) Notify(_ context.Context, account int32, kind string, _ map[string]any) bool {
	n.kinds = append(n.kinds, fmt.Sprintf("%d:%s", account, kind))
	return true
}

// billingRouter: the seeded cameras (account 1: public 10, private 11, paused
// 12, pending 13; account 2: public 20), an archive with one frame each for
// 10, 11 and 20, stills, a streaming server, and a clock a test can move.
type billingHarness struct {
	h       http.Handler
	api     huma.API
	store   *fakeStore
	now     *time.Time
	notices *notices
}

func newBillingHarness(t *testing.T) *billingHarness {
	t.Helper()
	store := newFakeStore()
	seedCameras(store)
	seedLocations(store)
	store.fs = &fakeStreams{}
	snaps := &archive.Store{Dir: t.TempDir()}
	day, _ := time.ParseInLocation("2006-01-02 15:04", "2026-07-01 09:00", archive.Location)
	for _, id := range []int32{10, 11, 20} {
		if _, err := snaps.Write(archive.KeyOf(id, store.camera(id).AccountID), day, []byte("jpeg")); err != nil {
			t.Fatal(err)
		}
	}
	now := testNow
	b := &billingHarness{store: store, now: &now, notices: &notices{}}
	b.h = routerFor(t, Deps{
		Store: store, Snapshots: snaps, Streams: store.fs, Notifier: b.notices,
		Still:          func(context.Context, int32, int) ([]byte, error) { return []byte("still"), nil },
		Resize:         func(j []byte, _ int) ([]byte, error) { return j, nil },
		Now:            func() time.Time { return now },
		CatalogChanged: func(context.Context) { store.changes++ },
	}, &b.api)
	return b
}

func pgts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// The ways an account's private service is off, and the ways it is on.
func offStates() map[string]func(*db.GetAccountBillingRow) {
	return map[string]func(*db.GetAccountBillingRow){
		"frozen": func(b *db.GetAccountBillingRow) {
			b.BillingStatus, b.BillingSource, b.HoldEndsAt = plans.StatusFrozen, pgText("invoice"), pgts(testNow.AddDate(0, 0, 90))
		},
		"past due, grace over": func(b *db.GetAccountBillingRow) {
			b.BillingStatus, b.BillingSource, b.GraceEndsAt = plans.StatusPastDue, pgText("invoice"), pgts(testNow)
		},
		"ended": func(b *db.GetAccountBillingRow) {
			b.BillingStatus, b.BillingSource = plans.StatusEnded, pgText("invoice")
		},
		"unpaid":       func(b *db.GetAccountBillingRow) { b.BillingStatus = plans.StatusUnpaid },
		"staff freeze": func(b *db.GetAccountBillingRow) { b.ServiceOverride = pgText(plans.OverrideFrozen) },
	}
}

func onStates() map[string]func(*db.GetAccountBillingRow) {
	return map[string]func(*db.GetAccountBillingRow){
		"exempt": func(b *db.GetAccountBillingRow) { *b = db.GetAccountBillingRow{BillingStatus: plans.StatusExempt} },
		"paid": func(b *db.GetAccountBillingRow) {
			*b = db.GetAccountBillingRow{BillingStatus: plans.StatusActive, BillingSource: pgText("invoice")}
		},
		"past due, in grace": func(b *db.GetAccountBillingRow) {
			*b = db.GetAccountBillingRow{BillingStatus: plans.StatusPastDue, BillingSource: pgText("invoice"), GraceEndsAt: pgts(testNow.Add(time.Second))}
		},
		"frozen, held active": func(b *db.GetAccountBillingRow) {
			*b = db.GetAccountBillingRow{BillingStatus: plans.StatusFrozen, BillingSource: pgText("invoice"),
				HoldEndsAt: pgts(testNow.AddDate(0, 0, 90)), ServiceOverride: pgText(plans.OverrideActive)}
		},
	}
}

// The four v1 operations that serve a camera's pictures.
var mediaOps = []string{"/still.jpg", "/still.jpg?w=320", "/frames/days", "/frames?day=2026-07-01", "/frames/2026-07-01/0900.jpg", "/frames/2026-07-01/0900.jpg?w=320"}

// get-camera-still, get-camera-frame, list-camera-frames and
// list-camera-frame-days: a member, a viewer and a token of a frozen account
// are refused a private camera's pictures and served them again once it is
// paid; staff are served throughout; a public camera of the frozen account,
// and another account's cameras, are not affected.
func TestFreezeV1MediaOperations(t *testing.T) {
	for name, freeze := range offStates() {
		b := newBillingHarness(t)
		tok := bearer(mustCreate(t, b.h, "read:archive", "read:cameras").Token)
		get := func(who map[string]string, cam int, op string) (int, string) {
			rec := call(t, b.h, http.MethodGet, fmt.Sprintf("/v1/cameras/%d%s", cam, op), who, nil)
			return rec.Code, rec.Body.String()
		}
		for _, op := range mediaOps {
			for who, hdr := range map[string]map[string]string{"admin": as("alice"), "viewer": as("victor"), "token": tok, "staff": staff()} {
				if code, body := get(hdr, 11, op); code != 200 {
					t.Fatalf("%s: before the freeze, %s %s: %d %s", name, who, op, code, body)
				}
			}
		}
		b.store.setBilling(1, freeze)
		for _, op := range mediaOps {
			at := name + ": " + op
			for who, hdr := range map[string]map[string]string{"admin": as("alice"), "viewer": as("victor"), "token": tok} {
				code, body := get(hdr, 11, op)
				if code != http.StatusForbidden || !strings.Contains(body, billing.FrozenViewing) {
					t.Errorf("%s: %s: %d %s, want 403 with the reason", at, who, code, body)
				}
				if strings.Contains(body, "jpeg") || strings.Contains(body, "still") && !strings.Contains(body, "error") {
					t.Errorf("%s: %s was served a picture", at, who)
				}
			}
			if code, body := get(staff(), 11, op); code != 200 {
				t.Errorf("%s: staff: %d %s", at, code, body)
			}
			// A stranger still cannot tell the camera exists.
			if code, _ := get(as("bob"), 11, op); code != http.StatusNotFound {
				t.Errorf("%s: member of another account: %d, want 404", at, code)
			}
			// The frozen account's public camera.
			for who, hdr := range map[string]map[string]string{"admin": as("alice"), "viewer": as("victor"), "token": tok} {
				if code, body := get(hdr, 10, op); code != 200 {
					t.Errorf("%s: %s on the public camera: %d %s", at, who, code, body)
				}
			}
			// Another account.
			if code, body := get(as("bob"), 20, op); code != 200 {
				t.Errorf("%s: another account's camera: %d %s", at, code, body)
			}
		}
		// The camera itself can still be read, and says why.
		cam := decode[Camera](t, call(t, b.h, http.MethodGet, "/v1/cameras/11", as("alice"), nil).Body.Bytes())
		if cam.Service != "frozen" || cam.Visibility != "private" {
			t.Errorf("%s: camera 11 = service %q", name, cam.Service)
		}
		if cam := decode[Camera](t, call(t, b.h, http.MethodGet, "/v1/cameras/10", as("alice"), nil).Body.Bytes()); cam.Service != "on" {
			t.Errorf("%s: public camera 10 = service %q", name, cam.Service)
		}

		for back, reactivate := range onStates() {
			b.store.setBilling(1, reactivate)
			for _, op := range mediaOps {
				for who, hdr := range map[string]map[string]string{"admin": as("alice"), "viewer": as("victor"), "token": tok} {
					if code, body := get(hdr, 11, op); code != 200 {
						t.Errorf("%s then %s: %s %s: %d %s", name, back, who, op, code, body)
					}
				}
			}
			b.store.setBilling(1, freeze)
		}
	}
}

// Grace running out freezes with no row change: the clock decides.
func TestFreezeV1WhenGraceRunsOut(t *testing.T) {
	b := newBillingHarness(t)
	b.store.setBilling(1, func(r *db.GetAccountBillingRow) {
		r.BillingStatus, r.BillingSource, r.GraceEndsAt = plans.StatusPastDue, pgText("invoice"), pgts(testNow.Add(time.Hour))
	})
	if rec := call(t, b.h, http.MethodGet, "/v1/cameras/11/still.jpg", as("alice"), nil); rec.Code != 200 {
		t.Fatalf("within grace: %d", rec.Code)
	}
	*b.now = testNow.Add(time.Hour)
	if rec := call(t, b.h, http.MethodGet, "/v1/cameras/11/still.jpg", as("alice"), nil); rec.Code != 403 {
		t.Errorf("at the end of grace: %d, want 403", rec.Code)
	}
	accts := decode[struct{ Data []Account }](t, call(t, b.h, http.MethodGet, "/v1/accounts", as("alice"), nil).Body.Bytes())
	if got := accts.Data[0].Billing; got.State != plans.StatusFrozen || got.GraceEndsAt != nil {
		t.Errorf("account billing = %+v", got)
	}
}

// An exempt account, with and without a plan, and a camera with no account
// answer exactly as before billing: the same camera JSON whatever dates are
// left on the row, service "on", nothing refused.
func TestBillingLeavesExemptAccountsAlone(t *testing.T) {
	b := newBillingHarness(t)
	snapshot := func() map[string]string {
		out := map[string]string{}
		for _, target := range []string{"/v1/cameras/10", "/v1/cameras/11", "/v1/cameras/12", "/v1/cameras/30", "/v1/accounts/1/cameras", "/v1/staff/cameras",
			"/v1/cameras/11/still.jpg", "/v1/cameras/11/frames/days", "/v1/cameras/11/frames?day=2026-07-01", "/v1/cameras/11/frames/2026-07-01/0900.jpg"} {
			rec := call(t, b.h, http.MethodGet, target, staff(), nil)
			if rec.Code != 200 {
				t.Fatalf("%s: %d %s", target, rec.Code, rec.Body.String())
			}
			out[target] = rec.Body.String()
		}
		return out
	}
	for _, plan := range []string{"", plans.Essential, plans.Pro, plans.Premium} {
		b.store.mu.Lock()
		b.store.plans = map[int32]db.GetAccountPlanRow{1: {Plan: pgText(plan)}}
		b.store.billing = nil
		b.store.mu.Unlock()
		before := snapshot()
		// The same account with the columns as the database fills them, and
		// dates an earlier state left behind.
		b.store.setBilling(1, func(r *db.GetAccountBillingRow) {
			r.BillingStatus = plans.StatusExempt
			r.GraceEndsAt, r.HoldEndsAt, r.FrozenAt = pgts(testNow.Add(-time.Hour)), pgts(testNow.Add(-time.Hour)), pgts(testNow.Add(-time.Hour))
		})
		for target, body := range snapshot() {
			if body != before[target] {
				t.Errorf("plan %q: %s changed:\n was %s\n now %s", plan, target, before[target], body)
			}
		}
		for _, id := range []int{10, 11, 12, 30} {
			cam := decode[Camera](t, []byte(before[fmt.Sprintf("/v1/cameras/%d", id)]))
			if cam.Service != "on" || cam.CaptureIntervalMinutes != 15 {
				t.Errorf("plan %q: camera %d = %+v", plan, id, cam)
			}
		}
		// Members are served and may write.
		if rec := call(t, b.h, http.MethodGet, "/v1/cameras/11/still.jpg", as("victor"), nil); rec.Code != 200 {
			t.Errorf("plan %q: viewer still: %d", plan, rec.Code)
		}
		accts := decode[struct{ Data []Account }](t, call(t, b.h, http.MethodGet, "/v1/accounts", as("alice"), nil).Body.Bytes())
		if got := accts.Data[0].Billing; got != (AccountBillingSummary{State: plans.StatusExempt}) {
			t.Errorf("plan %q: account billing = %+v", plan, got)
		}
		if (accts.Data[0].Plan != nil) != (plan != "") {
			t.Errorf("plan %q: account plan = %+v", plan, accts.Data[0].Plan)
		}
		rows := decode[struct{ Data []StaffAccount }](t, call(t, b.h, http.MethodGet, "/v1/staff/accounts", staff(), nil).Body.Bytes())
		var plain *string
		if plan != "" {
			plain = &plan
		}
		want := plans.For(true, plain, nil)
		if a := rows.Data[0]; a.BillingState != plans.StatusExempt || a.PhotoRetention != want.Retention || a.FastestCaptureMinutes != want.FastestCaptureMinutes ||
			a.BillingSource != "" || a.CameraSeats != nil || a.PaidThrough != nil || a.GraceEndsAt == nil {
			t.Errorf("plan %q: staff account = %+v", plan, a)
		}
	}
	if rec := call(t, b.h, http.MethodPost, "/v1/accounts/1/locations", as("alice"), map[string]any{"name": "Yard", "state_id": 5}); rec.Code != 201 {
		t.Errorf("exempt account adds a location: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, b.h, http.MethodPost, "/v1/cameras/12/resume", as("alice"), nil); rec.Code != 200 {
		t.Errorf("exempt account resumes: %d %s", rec.Code, rec.Body.String())
	}
}

// A frozen account cannot add a camera or a location, or resume a private
// camera; it can still read, pause, edit and delete. Staff are not refused.
func TestFreezeV1Writes(t *testing.T) {
	for name, freeze := range offStates() {
		b := newBillingHarness(t)
		writer := bearer(mustCreate(t, b.h, "write:cameras", "write:locations", "read:cameras").Token)
		// Camera 11 is private; pause it so it can be resumed. 12 is public
		// and already paused.
		b.store.camera(11).Status = "paused"
		b.store.setBilling(1, freeze)
		newLoc := map[string]any{"name": "Yard", "state_id": 5}
		for who, hdr := range map[string]map[string]string{"admin": as("alice"), "token": writer} {
			for what, rec := range map[string]interface{ Result() *http.Response }{
				"add a camera":     call(t, b.h, http.MethodPost, "/v1/accounts/1/cameras", hdr, newCamera("Gate")),
				"add a location":   call(t, b.h, http.MethodPost, "/v1/accounts/1/locations", hdr, newLoc),
				"resume a private": call(t, b.h, http.MethodPost, "/v1/cameras/11/resume", hdr, nil),
			} {
				if code := rec.Result().StatusCode; code != http.StatusForbidden {
					t.Errorf("%s: %s, %s: %d, want 403", name, who, what, code)
				}
			}
		}
		rec := call(t, b.h, http.MethodPost, "/v1/accounts/1/cameras", as("alice"), newCamera("Gate"))
		// An account that never paid is told to choose a plan; the rest that
		// their bill is due. Staff support a frozen account, so they may add
		// to it; nobody adds to one that was never paid for (DAN-627).
		wantRefusal, staffAdd := billing.FrozenWrites, 201
		if name == "unpaid" {
			wantRefusal, staffAdd = plans.RefuseUnpaid, 403
		}
		if e := decodeError(t, rec); e.Message != wantRefusal {
			t.Errorf("%s: refusal = %+v", name, e)
		}
		if rec := call(t, b.h, http.MethodPost, "/v1/accounts/1/locations", staff(), newLoc); rec.Code != staffAdd {
			t.Errorf("%s: staff add: %d, want %d", name, rec.Code, staffAdd)
		}
		if len(b.store.fs.calls) != 0 {
			t.Errorf("%s: the streaming server was touched: %v", name, b.store.fs.calls)
		}
		// Still allowed.
		for what, rec := range map[string]interface{ Result() *http.Response }{
			"list cameras":    call(t, b.h, http.MethodGet, "/v1/accounts/1/cameras", as("alice"), nil),
			"resume a public": call(t, b.h, http.MethodPost, "/v1/cameras/12/resume", as("alice"), nil),
			"pause":           call(t, b.h, http.MethodPost, "/v1/cameras/10/pause", as("alice"), nil),
			"edit":            call(t, b.h, http.MethodPatch, "/v1/cameras/11", as("alice"), map[string]any{"about": "x"}),
			"members":         call(t, b.h, http.MethodGet, "/v1/accounts/1/members", as("alice"), nil),
		} {
			if code := rec.Result().StatusCode; code != 200 && code != 201 {
				t.Errorf("%s: %s: %d", name, what, code)
			}
		}
		if rec := call(t, b.h, http.MethodDelete, "/v1/cameras/11", as("alice"), nil); rec.Code != 204 {
			t.Errorf("%s: delete: %d", name, rec.Code)
		}
		// Another account is not affected.
		if rec := call(t, b.h, http.MethodPost, "/v1/accounts/2/locations", as("bob"), newLoc); rec.Code != 201 {
			t.Errorf("%s: another account adds a location: %d", name, rec.Code)
		}
	}
	// Paid again.
	b := newBillingHarness(t)
	b.store.camera(11).Status = "paused"
	b.store.setBilling(1, offStates()["frozen"])
	b.store.setBilling(1, onStates()["paid"])
	if rec := call(t, b.h, http.MethodPost, "/v1/cameras/11/resume", as("alice"), nil); rec.Code != 200 {
		t.Errorf("resume after reactivation: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, b.h, http.MethodPost, "/v1/accounts/1/cameras", as("alice"), newCamera("Gate")); rec.Code != 201 {
		t.Errorf("add after reactivation: %d %s", rec.Code, rec.Body.String())
	}
}

// A frozen account has nothing paid: the paid-setting gate refuses, and the
// capture interval shown is the standard one.
func TestFreezeV1Entitlement(t *testing.T) {
	b := newBillingHarness(t)
	b.store.setPlan(1, plans.Premium)
	b.store.camera(10).CaptureIntervalMinutes = 1
	if cam := decode[Camera](t, call(t, b.h, http.MethodGet, "/v1/cameras/10", as("alice"), nil).Body.Bytes()); cam.CaptureIntervalMinutes != 1 {
		t.Fatalf("premium camera interval = %d", cam.CaptureIntervalMinutes)
	}
	b.store.setBilling(1, offStates()["frozen"])
	if cam := decode[Camera](t, call(t, b.h, http.MethodGet, "/v1/cameras/10", as("alice"), nil).Body.Bytes()); cam.CaptureIntervalMinutes != 15 {
		t.Errorf("frozen account's camera interval = %d, want 15", cam.CaptureIntervalMinutes)
	}
	rec := call(t, b.h, http.MethodPut, "/v1/cameras/10/capture-interval", staff(), map[string]any{"minutes": 1})
	if e := decodeError(t, rec); rec.Code != 403 || !strings.Contains(e.Message, "not in service") {
		t.Errorf("paid setting on a frozen account: %d %+v", rec.Code, e)
	}
	rows := decode[struct{ Data []StaffAccount }](t, call(t, b.h, http.MethodGet, "/v1/staff/accounts", staff(), nil).Body.Bytes())
	if a := rows.Data[0]; a.PhotoRetention != plans.RetentionHold || a.FastestCaptureMinutes != 15 || a.BillingState != plans.StatusFrozen || a.Plan != plans.Premium || a.HoldEndsAt == nil {
		t.Errorf("frozen staff account = %+v", a)
	}
	b.store.setBilling(1, onStates()["paid"])
	if rec := call(t, b.h, http.MethodPut, "/v1/cameras/10/capture-interval", staff(), map[string]any{"minutes": 1}); rec.Code != 200 {
		t.Errorf("paid setting after reactivation: %d %s", rec.Code, rec.Body.String())
	}
}

func TestGetAccountBilling(t *testing.T) {
	b := newBillingHarness(t)
	b.store.setPlan(1, plans.Pro)
	seats := int32(4)
	b.store.setBilling(1, func(r *db.GetAccountBillingRow) {
		r.BillingStatus, r.BillingSource, r.CameraSeats = plans.StatusPastDue, pgText("invoice"), &seats
		r.PaidThrough, r.GraceEndsAt = pgts(testNow.AddDate(0, 0, -2)), pgts(testNow.AddDate(0, 0, 12))
		r.ServiceOverrideNote = "internal"
	})
	path := "/v1/accounts/1/billing"

	// A viewer: the state in plain fields and the date their cameras stop
	// (review finding 6: every member sees the two dates, in every shape);
	// no ids, no source, seats, paid period or override.
	rec := call(t, b.h, http.MethodGet, path, as("victor"), nil)
	var raw map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &raw)
	if rec.Code != 200 || len(raw) != 6 || raw["grace_ends_at"] != "2027-03-13T12:00:00Z" || raw["state"] != "past_due" || raw["plan"] != "pro" || raw["can_checkout"] != false || raw["can_manage"] != false ||
		!strings.Contains(raw["message"].(string), "overdue") {
		t.Errorf("viewer: %d %s", rec.Code, rec.Body.String())
	}
	// An admin of the account: everything but what is staff's.
	rec = call(t, b.h, http.MethodGet, path, as("alice"), nil)
	got := decode[AccountBilling](t, rec.Body.Bytes())
	if rec.Code != 200 || got.Status != "past_due" || got.Source != "invoice" || got.CameraSeats == nil || *got.CameraSeats != 4 ||
		got.CamerasUsed == nil || *got.CamerasUsed != 4 || got.PaidThrough == nil || got.GraceEndsAt == nil || !got.GraceEndsAt.Equal(testNow.AddDate(0, 0, 12)) ||
		got.CancelAtPeriodEnd == nil || got.Override != nil {
		t.Errorf("admin: %d %+v", rec.Code, got)
	}
	if strings.Contains(rec.Body.String(), "stripe") || strings.Contains(rec.Body.String(), "internal") {
		t.Errorf("admin body carries staff fields: %s", rec.Body.String())
	}
	// Who cannot.
	tok := bearer(mustCreate(t, b.h, "read:cameras").Token)
	for who, tc := range map[string]struct {
		hdr  map[string]string
		code int
	}{"token": {tok, 403}, "another account's member": {as("bob"), 404}, "nobody": {nil, 401}} {
		if rec := call(t, b.h, http.MethodGet, path, tc.hdr, nil); rec.Code != tc.code {
			t.Errorf("%s: %d, want %d", who, rec.Code, tc.code)
		}
	}
	if rec := call(t, b.h, http.MethodGet, "/v1/accounts/999/billing", staff(), nil); rec.Code != 404 {
		t.Errorf("unknown account: %d", rec.Code)
	}
	// Staff: the admin body through the member route, and their own.
	if rec := call(t, b.h, http.MethodGet, path, staff(), nil); rec.Code != 200 || decode[AccountBilling](t, rec.Body.Bytes()).Status != "past_due" {
		t.Errorf("staff through the member route: %d", rec.Code)
	}
	for who, hdr := range map[string]map[string]string{"admin of the account": as("alice"), "token": tok} {
		for _, p := range []string{"/v1/staff/accounts/1/billing", "/v1/staff/accounts/1/billing/events"} {
			if rec := call(t, b.h, http.MethodGet, p, hdr, nil); rec.Code != 403 {
				t.Errorf("%s on %s: %d, want 403", who, p, rec.Code)
			}
		}
		if rec := call(t, b.h, http.MethodPatch, "/v1/staff/accounts/1/billing", hdr, map[string]any{"status": "active"}); rec.Code != 403 {
			t.Errorf("%s changing billing: %d, want 403", who, rec.Code)
		}
	}
	// The state shown is the one in effect.
	*b.now = testNow.AddDate(0, 0, 12)
	got = decode[AccountBilling](t, call(t, b.h, http.MethodGet, path, as("alice"), nil).Body.Bytes())
	if got.State != "frozen" || got.Status != "past_due" || !strings.Contains(got.Message, "frozen") {
		t.Errorf("after grace: %+v", got)
	}
	// An exempt account.
	got = decode[AccountBilling](t, call(t, b.h, http.MethodGet, "/v1/accounts/2/billing", as("bob"), nil).Body.Bytes())
	if got.State != "exempt" || got.Status != "exempt" || got.Source != "" || got.Plan != "" {
		t.Errorf("exempt: %+v", got)
	}
}

func patchBilling(t *testing.T, b *billingHarness, account int, body string) (int, StaffBilling, ErrorBody) {
	t.Helper()
	rec := callRaw(t, b.h, http.MethodPatch, fmt.Sprintf("/v1/staff/accounts/%d/billing", account), staff(), body)
	if rec.Code != 200 {
		return rec.Code, StaffBilling{}, decodeError(t, rec)
	}
	return rec.Code, decode[StaffBilling](t, rec.Body.Bytes()), ErrorBody{}
}

func ledgerKinds(f *fakeStore) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, e := range f.ledger {
		k := e.Kind
		if e.Kind == billing.KindStateChanged {
			k = e.FromStatus.String + ">" + e.ToStatus.String
		}
		out = append(out, e.Provider+":"+k+":"+e.Actor)
	}
	return out
}

// The life of an invoice account as staff drive it: billed, lapsed, frozen
// (streams stopped), paid (streams started, service back at once).
func TestUpdateAccountBilling(t *testing.T) {
	b := newBillingHarness(t)
	b.store.hooks = append(b.store.hooks, &fakeHook{ListWebhooksRow: db.ListWebhooksRow{WebhookID: 1, AccountID: 1, Events: []string{billing.EventChanged}}})
	rfc := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	media := func() int {
		return call(t, b.h, http.MethodGet, "/v1/cameras/11/still.jpg", as("alice"), nil).Code
	}

	// Bill it by invoice for a term.
	paid := testNow.AddDate(0, 1, 0)
	code, got, _ := patchBilling(t, b, 1, `{"source":"invoice","status":"active","camera_seats":4,"paid_through":"`+rfc(paid)+`"}`)
	if code != 200 || got.State != "active" || got.Status != "active" || got.Source != "invoice" || *got.CameraSeats != 4 || !got.PaidThrough.Equal(paid) || got.AccountID != 1 {
		t.Fatalf("bill by invoice: %d %+v", code, got)
	}
	// Past due: grace defaults to 14 days.
	code, got, _ = patchBilling(t, b, 1, `{"status":"past_due"}`)
	if code != 200 || got.State != "past_due" || !got.GraceEndsAt.Equal(testNow.AddDate(0, 0, 14)) || media() != 200 {
		t.Fatalf("past due: %d %+v", code, got)
	}
	// Frozen: hold defaults to 90 days from the freeze; the private, active
	// stream is stopped and members are refused at once.
	*b.now = testNow.Add(time.Hour)
	code, got, _ = patchBilling(t, b, 1, `{"status":"frozen"}`)
	if code != 200 || got.State != "frozen" || got.GraceEndsAt != nil || !got.FrozenAt.Equal(*b.now) || !got.HoldEndsAt.Equal(b.now.AddDate(0, 0, 90)) {
		t.Fatalf("frozen: %d %+v", code, got)
	}
	if fmt.Sprint(b.store.fs.calls) != "[stop stream-11]" || got.StreamsStoppedAt == nil || !got.StreamsStoppedAt.Equal(*b.now) {
		t.Errorf("freeze: streams %v, stopped at %v", b.store.fs.calls, got.StreamsStoppedAt)
	}
	if media() != 403 {
		t.Errorf("member after the freeze: %d", media())
	}
	if b.store.camera(11).Status != "active" {
		t.Errorf("the freeze changed the camera's status to %s", b.store.camera(11).Status)
	}
	// Record the payment: moving paid_through forward is enough.
	b.store.fs.calls = nil
	paid = b.now.AddDate(0, 2, 0)
	code, got, _ = patchBilling(t, b, 1, `{"paid_through":"`+rfc(paid)+`"}`)
	if code != 200 || got.State != "active" || got.Status != "active" || got.FrozenAt != nil || got.HoldEndsAt != nil || got.StreamsStoppedAt != nil {
		t.Fatalf("record payment: %d %+v", code, got)
	}
	// Only what the freeze stopped is started: the public camera's stream
	// (stream-10) was never touched.
	if fmt.Sprint(b.store.fs.calls) != "[start stream-11]" {
		t.Errorf("reactivation started %v", b.store.fs.calls)
	}
	if media() != 200 {
		t.Errorf("member after the payment: %d", media())
	}

	want := []string{"staff:exempt>active:staff", "staff:active>past_due:staff", "staff:past_due>frozen:staff", "staff:frozen>active:staff"}
	if got := ledgerKinds(b.store); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("ledger = %v\n   want %v", got, want)
	}
	if fmt.Sprint(b.notices.kinds) != "[1:frozen 1:reactivated]" {
		t.Errorf("notices = %v", b.notices.kinds)
	}
	var states []string
	for _, d := range b.store.deliveries {
		var env struct {
			Type      string
			AccountID int32 `json:"account_id"`
			Data      billing.ChangedData
		}
		if err := json.Unmarshal(d.payload, &env); err != nil || env.Type != billing.EventChanged || env.AccountID != 1 || *env.Data.CameraSeats != 4 {
			t.Fatalf("delivery %s: %v", d.payload, err)
		}
		states = append(states, env.Data.State)
	}
	if fmt.Sprint(states) != "[active past_due frozen active]" {
		t.Errorf("webhook states = %v", states)
	}

	// An edit that changes no state: one billing.updated row, no event.
	events := len(b.store.deliveries)
	if code, got, _ = patchBilling(t, b, 1, `{"camera_seats":null,"paid_through":null}`); code != 200 || got.CameraSeats != nil || got.PaidThrough != nil {
		t.Fatalf("clear seats: %d %+v", code, got)
	}
	if k := ledgerKinds(b.store); k[len(k)-1] != "staff:billing.updated:staff" || len(b.store.deliveries) != events {
		t.Errorf("after a plain edit: %v, %d deliveries", k, len(b.store.deliveries)-events)
	}
	// active by status alone also reactivates (an ended account).
	b.store.setBilling(1, func(r *db.GetAccountBillingRow) { r.BillingStatus = plans.StatusEnded })
	if code, got, _ = patchBilling(t, b, 1, `{"status":"active"}`); code != 200 || got.State != "active" || media() != 200 {
		t.Errorf("ended to active: %d %+v", code, got)
	}
	// Back to exempt clears the source question entirely.
	if code, got, _ = patchBilling(t, b, 1, `{"status":"exempt","source":null}`); code != 200 || got.State != "exempt" || got.Source != "" {
		t.Errorf("to exempt: %d %+v", code, got)
	}
}

func TestUpdateAccountBillingOverride(t *testing.T) {
	b := newBillingHarness(t)
	rfc := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	media := func() int {
		return call(t, b.h, http.MethodGet, "/v1/cameras/11/still.jpg", as("alice"), nil).Code
	}
	// A staff freeze on an exempt account, with a note.
	code, got, _ := patchBilling(t, b, 1, `{"override":{"mode":"frozen","note":" chargeback "}}`)
	if code != 200 || got.State != "frozen" || got.Status != "exempt" || got.Override == nil || got.Override.Mode != "frozen" || got.Override.Note != "chargeback" || got.Override.Until != nil {
		t.Fatalf("staff freeze: %d %+v", code, got)
	}
	if media() != 403 || fmt.Sprint(b.store.fs.calls) != "[stop stream-11]" {
		t.Errorf("staff freeze: member %d, streams %v", media(), b.store.fs.calls)
	}
	// The account's admin sees the override but not the note.
	rec := call(t, b.h, http.MethodGet, "/v1/accounts/1/billing", as("alice"), nil)
	if strings.Contains(rec.Body.String(), "chargeback") || !strings.Contains(rec.Body.String(), `"mode":"frozen"`) {
		t.Errorf("admin's view of the override: %s", rec.Body.String())
	}
	// Give it an end; when the clock passes it, service is back by itself.
	until := testNow.Add(48 * time.Hour)
	if code, got, _ = patchBilling(t, b, 1, `{"override":{"until":"`+rfc(until)+`"}}`); code != 200 || !got.Override.Until.Equal(until) || got.Override.Mode != "frozen" {
		t.Fatalf("override until: %d %+v", code, got)
	}
	*b.now = until
	if media() != 200 {
		t.Errorf("after the override ran out: %d", media())
	}
	*b.now = testNow
	// Clear it: streams start again.
	b.store.fs.calls = nil
	if code, got, _ = patchBilling(t, b, 1, `{"override":{"mode":null}}`); code != 200 || got.Override != nil || got.State != "exempt" {
		t.Fatalf("clear override: %d %+v", code, got)
	}
	if media() != 200 || fmt.Sprint(b.store.fs.calls) != "[start stream-11]" {
		t.Errorf("after clearing: member %d, streams %v", media(), b.store.fs.calls)
	}
	// Hold a frozen account active.
	b.store.setBilling(1, offStates()["frozen"])
	if code, got, _ = patchBilling(t, b, 1, `{"override":{"mode":"active","note":"cheque in the post"}}`); code != 200 || got.State != "active" || got.Status != "frozen" || media() != 200 {
		t.Errorf("hold active: %d %+v", code, got)
	}
	k := ledgerKinds(b.store)
	if len(k) != 4 {
		t.Fatalf("ledger = %v", k)
	}
	for _, e := range k {
		if e != "staff:override.set:staff" {
			t.Errorf("ledger row %s", e)
		}
	}
	// A card account: only the override is staff's to set.
	b.store.setBilling(2, func(r *db.GetAccountBillingRow) {
		r.BillingStatus, r.BillingSource = plans.StatusActive, pgText("stripe")
	})
	for _, body := range []string{`{"status":"frozen"}`, `{"source":"invoice"}`, `{"source":null}`} {
		if code, _, e := patchBilling(t, b, 2, body); code != 409 || !strings.Contains(e.Message, "override") {
			t.Errorf("card account %s: %d %+v", body, code, e)
		}
	}
	if code, got, _ := patchBilling(t, b, 2, `{"override":{"mode":"frozen"}}`); code != 200 || got.State != "frozen" || got.Source != "stripe" {
		t.Errorf("card account override: %d %+v", code, got)
	}
}

// Every combination the table's CHECKs refuse is refused first, with the
// field; nothing is written and the fake's own CHECKs are never reached.
func TestUpdateAccountBillingRefusals(t *testing.T) {
	past, future := testNow.Add(-time.Hour).Format(time.RFC3339), testNow.Add(time.Hour).Format(time.RFC3339)
	for name, tc := range map[string]struct {
		setup func(*db.GetAccountBillingRow)
		body  string
		field string
	}{
		"nothing":                          {nil, `{}`, "body"},
		"active with no source":            {nil, `{"status":"active"}`, "body.source"},
		"past_due with no source":          {nil, `{"status":"past_due"}`, "body.source"},
		"frozen with no source":            {nil, `{"status":"frozen"}`, "body.source"},
		"ended, which only the job writes": {nil, `{"status":"ended"}`, "body.status"},
		"source cleared on a billed one":   {onStates()["paid"], `{"source":null}`, "body.source"},
		"a source that is not invoice":     {nil, `{"source":"stripe"}`, "body.source"},
		"a status that does not exist":     {nil, `{"status":"suspended"}`, "body.status"},
		"past_due with grace cleared":      {onStates()["paid"], `{"status":"past_due","grace_ends_at":null}`, "body.grace_ends_at"},
		"grace cleared while past due":     {onStates()["past due, in grace"], `{"grace_ends_at":null}`, "body.grace_ends_at"},
		"grace on an active account":       {onStates()["paid"], `{"grace_ends_at":"` + future + `"}`, "body.grace_ends_at"},
		"frozen with hold cleared":         {onStates()["paid"], `{"status":"frozen","hold_ends_at":null}`, "body.hold_ends_at"},
		"hold cleared while frozen":        {offStates()["frozen"], `{"hold_ends_at":null}`, "body.hold_ends_at"},
		"hold on an active account":        {onStates()["paid"], `{"hold_ends_at":"` + future + `"}`, "body.hold_ends_at"},
		"hold on an ended account":         {offStates()["ended"], `{"hold_ends_at":"` + future + `"}`, "body.hold_ends_at"},
		"active but paid through earlier":  {onStates()["paid"], `{"paid_through":"` + past + `"}`, "body.paid_through"},
		"reactivated into the past":        {offStates()["frozen"], `{"status":"active","paid_through":"` + past + `"}`, "body.paid_through"},
		"no seats":                         {nil, `{"camera_seats":0}`, "body.camera_seats"},
		"too many seats":                   {nil, `{"camera_seats":501}`, "body.camera_seats"},
		"an empty override":                {nil, `{"override":{}}`, "body.override"},
		"an override mode not known":       {nil, `{"override":{"mode":"paused"}}`, "body.override.mode"},
		"until with no override":           {nil, `{"override":{"until":"` + future + `"}}`, "body.override.until"},
		"until in the past":                {nil, `{"override":{"mode":"frozen","until":"` + past + `"}}`, "body.override.until"},
		"until now":                        {nil, `{"override":{"mode":"frozen","until":"` + testNow.Format(time.RFC3339) + `"}}`, "body.override.until"},
		"a note with no override":          {nil, `{"override":{"note":"why"}}`, "body.override.note"},
		"until after clearing":             {nil, `{"override":{"mode":null,"until":"` + future + `"}}`, "body.override.until"},
	} {
		b := newBillingHarness(t)
		if tc.setup != nil {
			b.store.setBilling(1, tc.setup)
		}
		b.store.mu.Lock()
		before := b.store.billingLocked(1)
		b.store.mu.Unlock()
		code, _, e := patchBilling(t, b, 1, tc.body)
		if code != 422 || len(e.Fields) == 0 || !strings.HasPrefix(e.Fields[0].Field, tc.field) {
			t.Errorf("%s: %d %+v, want 422 on %s", name, code, e, tc.field)
		}
		b.store.mu.Lock()
		after := b.store.billingLocked(1)
		b.store.mu.Unlock()
		if fmt.Sprint(after) != fmt.Sprint(before) || len(b.store.ledger) != 0 || len(b.store.fs.calls) != 0 {
			t.Errorf("%s: a refused edit changed something", name)
		}
	}
	b := newBillingHarness(t)
	if code, _, _ := patchBilling(t, b, 999, `{"status":"exempt"}`); code != 404 {
		t.Errorf("unknown account: %d", code)
	}
	// What is allowed at the edges: explicit dates, and a lapsed payment
	// date that does not reactivate.
	b.store.setBilling(1, onStates()["paid"])
	grace := testNow.AddDate(0, 0, 3)
	if code, got, _ := patchBilling(t, b, 1, `{"status":"past_due","grace_ends_at":"`+grace.Format(time.RFC3339)+`"}`); code != 200 || !got.GraceEndsAt.Equal(grace) {
		t.Errorf("explicit grace: %d %+v", code, got)
	}
	if code, got, _ := patchBilling(t, b, 1, `{"paid_through":"`+past+`"}`); code != 200 || got.Status != "past_due" {
		t.Errorf("an old payment date on a past-due account: %d %+v", code, got)
	}
	// (A new freeze holds at least 90 days; a shorter hold is a second,
	// confirmed step: TestUpdateAccountBillingCannotDeleteInOneCall.)
	hold := testNow.AddDate(0, 0, 120)
	if code, got, _ := patchBilling(t, b, 1, `{"status":"frozen","hold_ends_at":"`+hold.Format(time.RFC3339)+`"}`); code != 200 || !got.HoldEndsAt.Equal(hold) || !got.FrozenAt.Equal(testNow) {
		t.Errorf("explicit hold: %d %+v", code, got)
	}
	// Extending the hold keeps the day it was frozen.
	*b.now = testNow.AddDate(0, 0, 5)
	if code, got, _ := patchBilling(t, b, 1, `{"hold_ends_at":"`+hold.AddDate(0, 0, 30).Format(time.RFC3339)+`"}`); code != 200 || !got.FrozenAt.Equal(testNow) || !got.HoldEndsAt.Equal(hold.AddDate(0, 0, 30)) {
		t.Errorf("extend hold: %d %+v", code, got)
	}
}

// The streaming server down, or not there, never fails the edit.
func TestUpdateAccountBillingStreamsBestEffort(t *testing.T) {
	b := newBillingHarness(t)
	b.store.fs.fail = fmt.Errorf("streaming server is down")
	code, got, _ := patchBilling(t, b, 1, `{"override":{"mode":"frozen"}}`)
	if code != 200 || got.State != "frozen" || got.StreamsStoppedAt == nil {
		t.Fatalf("freeze with the streaming server down: %d %+v", code, got)
	}
	if rec := call(t, b.h, http.MethodGet, "/v1/cameras/11/still.jpg", as("alice"), nil); rec.Code != 403 {
		t.Errorf("member is refused whatever the streaming server did: %d", rec.Code)
	}
	// Reactivated while it is still down: the mark stays for the job to retry.
	if code, got, _ = patchBilling(t, b, 1, `{"override":{"mode":null}}`); code != 200 || got.State != "exempt" || got.StreamsStoppedAt == nil {
		t.Fatalf("reactivate with the streaming server down: %d %+v", code, got)
	}

	// No streaming server at all.
	store := newFakeStore()
	seedCameras(store)
	h := routerFor(t, Deps{Store: store, Now: func() time.Time { return testNow }})
	rec := callRaw(t, h, http.MethodPatch, "/v1/staff/accounts/1/billing", staff(), `{"override":{"mode":"frozen"}}`)
	if got := decode[StaffBilling](t, rec.Body.Bytes()); rec.Code != 200 || got.State != "frozen" || got.StreamsStoppedAt != nil {
		t.Errorf("no streaming server: %d %+v", rec.Code, got)
	}
}

func TestListAccountBillingEvents(t *testing.T) {
	b := newBillingHarness(t)
	for _, body := range []string{`{"source":"invoice","status":"active"}`, `{"status":"past_due"}`, `{"status":"frozen"}`, `{"override":{"mode":"active","note":"n"}}`, `{"status":"active"}`} {
		if code, _, e := patchBilling(t, b, 1, body); code != 200 {
			t.Fatalf("%s: %d %+v", body, code, e)
		}
	}
	patchBilling(t, b, 2, `{"override":{"mode":"frozen"}}`)
	type page struct {
		Data       []BillingEvent
		NextCursor string `json:"next_cursor"`
	}
	var seen []string
	cursor := ""
	for i := 0; i < 5; i++ {
		rec := call(t, b.h, http.MethodGet, "/v1/staff/accounts/1/billing/events?limit=2&cursor="+cursor, staff(), nil)
		p := decode[page](t, rec.Body.Bytes())
		if rec.Code != 200 {
			t.Fatalf("page: %d %s", rec.Code, rec.Body.String())
		}
		for _, e := range p.Data {
			seen = append(seen, e.Kind+" "+e.FromStatus+">"+e.ToStatus)
			if e.Provider != "staff" || e.Actor != "staff" || len(e.Detail) == 0 || e.Detail[0] != '{' || e.CreatedAt.IsZero() {
				t.Errorf("event %+v", e)
			}
		}
		if cursor = p.NextCursor; cursor == "" {
			break
		}
	}
	want := "[state.changed frozen>active override.set > state.changed past_due>frozen state.changed active>past_due state.changed exempt>active]"
	if fmt.Sprint(seen) != want {
		t.Errorf("ledger pages = %v\n         want %s", seen, want)
	}
	if rec := call(t, b.h, http.MethodGet, "/v1/staff/accounts/1/billing/events?cursor=nope", staff(), nil); rec.Code != 400 {
		t.Errorf("bad cursor: %d", rec.Code)
	}
	if rec := call(t, b.h, http.MethodGet, "/v1/staff/accounts/999/billing/events", staff(), nil); rec.Code != 404 {
		t.Errorf("unknown account: %d", rec.Code)
	}
	empty := decode[page](t, call(t, b.h, http.MethodGet, "/v1/staff/accounts/1/billing/events?limit=200", staff(), nil).Body.Bytes())
	if len(empty.Data) != 5 || empty.NextCursor != "" {
		t.Errorf("one page: %d rows, cursor %q", len(empty.Data), empty.NextCursor)
	}
}

func TestListAllAccountsByBillingState(t *testing.T) {
	b := newBillingHarness(t)
	for id := int32(3); id <= 9; id++ {
		b.store.apiAccess[id] = false
	}
	for _, id := range []int32{2, 5, 8} {
		b.store.setBilling(id, offStates()["frozen"])
	}
	b.store.setBilling(4, offStates()["past due, grace over"]) // frozen in effect
	b.store.setBilling(6, onStates()["past due, in grace"])
	list := func(query string) ([]int32, string) {
		rec := call(t, b.h, http.MethodGet, "/v1/staff/accounts?"+query, staff(), nil)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", query, rec.Code, rec.Body.String())
		}
		p := decode[struct {
			Data       []StaffAccount
			NextCursor string `json:"next_cursor"`
		}](t, rec.Body.Bytes())
		var ids []int32
		for _, a := range p.Data {
			ids = append(ids, a.ID)
		}
		return ids, p.NextCursor
	}
	if ids, next := list("billing_state=frozen"); fmt.Sprint(ids) != "[2 4 5 8]" || next != "" {
		t.Errorf("frozen = %v %q", ids, next)
	}
	if ids, _ := list("billing_state=past_due"); fmt.Sprint(ids) != "[6]" {
		t.Errorf("past_due = %v", ids)
	}
	if ids, _ := list("billing_state=exempt"); fmt.Sprint(ids) != "[1 3 7 9]" {
		t.Errorf("exempt = %v", ids)
	}
	if ids, _ := list("billing_state=ended"); len(ids) != 0 {
		t.Errorf("ended = %v", ids)
	}
	// Paged, the filter still finds every one, a page at a time.
	var all []int32
	cursor := ""
	for i := 0; i < 6; i++ {
		ids, next := list("billing_state=frozen&limit=1&cursor=" + cursor)
		if len(ids) > 1 {
			t.Fatalf("page of %d", len(ids))
		}
		all = append(all, ids...)
		if cursor = next; cursor == "" {
			break
		}
	}
	if fmt.Sprint(all) != "[2 4 5 8]" {
		t.Errorf("paged frozen = %v", all)
	}
	// Without the filter the list is as it was.
	if ids, next := list("limit=4"); fmt.Sprint(ids) != "[1 2 3 4]" || next == "" {
		t.Errorf("unfiltered = %v %q", ids, next)
	}
	if rec := call(t, b.h, http.MethodGet, "/v1/staff/accounts?billing_state=nope", staff(), nil); rec.Code != 422 {
		t.Errorf("unknown state: %d", rec.Code)
	}
}

// The billing operations are in the spec under Billing, sign-in only, and the
// webhook event is one a webhook can subscribe to.
func TestBillingInTheSpec(t *testing.T) {
	b := newBillingHarness(t)
	spec := b.api.OpenAPI()
	for id, want := range map[string]struct{ method, path string }{
		"get-account-billing":         {http.MethodGet, "/accounts/{account_id}/billing"},
		"get-staff-account-billing":   {http.MethodGet, "/staff/accounts/{account_id}/billing"},
		"update-account-billing":      {http.MethodPatch, "/staff/accounts/{account_id}/billing"},
		"list-account-billing-events": {http.MethodGet, "/staff/accounts/{account_id}/billing/events"},
	} {
		item := spec.Paths[want.path]
		if item == nil {
			t.Fatalf("%s is not in the spec", want.path)
		}
		op := item.Get
		if want.method == http.MethodPatch {
			op = item.Patch
		}
		if op == nil || op.OperationID != id || len(op.Tags) != 1 || op.Tags[0] != tagBilling || op.Metadata["session_only"] != true {
			t.Errorf("%s = %+v", id, op)
		}
	}
	if !knownEvent(billing.EventChanged) || spec.Webhooks[billing.EventChanged] == nil {
		t.Errorf("%s is not a webhook event", billing.EventChanged)
	}
	tagged := false
	for _, tag := range spec.Tags {
		tagged = tagged || tag.Name == tagBilling
	}
	if !tagged {
		t.Error("Billing is not in the spec's tags")
	}
}
