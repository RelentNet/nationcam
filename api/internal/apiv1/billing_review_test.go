package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// Tests for the findings of the DAN-627 review. The rule they hold: photos
// are never deleted under a shorter rule than the customer was promised, and
// `ended` is reached only after a full hold, and only by the job.

func stored(b *billingHarness, id int32) db.GetAccountBillingRow {
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	return b.store.billingLocked(id)
}

// Finding 2. No one call by staff puts an account under a deleting rule:
// not a hold date in the past, not `ended`, not `unpaid` on an account that
// has something to lose.
func TestUpdateAccountBillingCannotDeleteInOneCall(t *testing.T) {
	rfc := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	past, soon, in23h := rfc(testNow.Add(-time.Hour)), rfc(testNow.Add(time.Hour)), rfc(testNow.Add(23*time.Hour))
	paid, pastDue, frozen := onStates()["paid"], onStates()["past due, in grace"], offStates()["frozen"]
	for name, tc := range map[string]struct {
		setup func(*db.GetAccountBillingRow)
		body  string
		field string
	}{
		"freeze with a hold already over":       {paid, `{"status":"frozen","hold_ends_at":"` + past + `"}`, "body.hold_ends_at"},
		"freeze with a hold ending now":         {paid, `{"status":"frozen","hold_ends_at":"` + rfc(testNow) + `"}`, "body.hold_ends_at"},
		"freeze with an hour of hold":           {paid, `{"status":"frozen","hold_ends_at":"` + soon + `"}`, "body.hold_ends_at"},
		"freeze with 89 days of hold":           {paid, `{"status":"frozen","hold_ends_at":"` + rfc(testNow.AddDate(0, 0, 89)) + `"}`, "body.hold_ends_at"},
		"a short first hold, even confirmed":    {paid, `{"status":"frozen","confirm_end_hold":true,"hold_ends_at":"` + rfc(testNow.AddDate(0, 0, 2)) + `"}`, "body.confirm_end_hold"},
		"a frozen account's hold moved back":    {frozen, `{"hold_ends_at":"` + past + `"}`, "body.hold_ends_at"},
		"a hold shortened without the key":      {frozen, `{"hold_ends_at":"` + rfc(testNow.AddDate(0, 0, 30)) + `"}`, "body.hold_ends_at"},
		"a hold shortened to under a day":       {frozen, `{"confirm_end_hold":true,"hold_ends_at":"` + in23h + `"}`, "body.hold_ends_at"},
		"a hold moved back with the key":        {frozen, `{"confirm_end_hold":true,"hold_ends_at":"` + past + `"}`, "body.hold_ends_at"},
		"past due with a grace already over":    {paid, `{"status":"past_due","grace_ends_at":"` + past + `"}`, "body.grace_ends_at"},
		"a past-due account's grace moved back": {pastDue, `{"grace_ends_at":"` + past + `"}`, "body.grace_ends_at"},
		"ended, from paid":                      {paid, `{"status":"ended"}`, "body.status"},
		"ended, from past due":                  {pastDue, `{"status":"ended"}`, "body.status"},
		"ended, from frozen, without the key":   {frozen, `{"status":"ended"}`, "body.status"},
		"ended, from paid, with the key":        {paid, `{"status":"ended","confirm_end_hold":true}`, "body.status"},
		"ended, from exempt, with a source":     {nil, `{"source":"invoice","status":"ended","confirm_end_hold":true}`, "body.status"},
		"the key on an account not frozen":      {paid, `{"confirm_end_hold":true,"camera_seats":3}`, "body.confirm_end_hold"},
		"the key while unfreezing":              {frozen, `{"confirm_end_hold":true,"status":"active"}`, "body.confirm_end_hold"},
		"the key with nothing to end":           {frozen, `{"confirm_end_hold":true,"camera_seats":3}`, "body.confirm_end_hold"},
		"unpaid, with cameras":                  {paid, `{"status":"unpaid","source":null}`, "body.status"},
		"unpaid, from exempt with cameras":      {nil, `{"status":"unpaid"}`, "body.status"},
		"unpaid, from frozen":                   {frozen, `{"status":"unpaid","source":null}`, "body.status"},
	} {
		b := newBillingHarness(t)
		if tc.setup != nil {
			b.store.setBilling(1, tc.setup)
		}
		before := stored(b, 1)
		code, _, e := patchBilling(t, b, 1, tc.body)
		if code != 422 || len(e.Fields) == 0 || e.Fields[0].Field != tc.field {
			t.Errorf("%s: %d %+v, want 422 on %s", name, code, e, tc.field)
		}
		if strings.HasPrefix(name, "ended") && !strings.Contains(fmt.Sprint(e.Fields), "ended is reached only when the hold runs out; shorten hold_ends_at with confirm_end_hold to end it sooner") {
			t.Errorf("%s: message %+v", name, e.Fields)
		}
		if after := stored(b, 1); fmt.Sprint(after) != fmt.Sprint(before) || len(b.store.ledger) != 0 || len(b.store.fs.calls) != 0 {
			t.Errorf("%s: a refused edit changed something: %+v", name, after)
		}
	}

	// unpaid is refused for an account that has only a plan, or only a
	// location, and allowed for one that has nothing.
	b := newBillingHarness(t)
	b.store.mu.Lock()
	b.store.apiAccess[3], b.store.apiAccess[4], b.store.apiAccess[5] = false, false, false
	four := int32(4)
	b.store.locations[40] = db.GetSublocationForOwnerRow{SublocationID: 40, Name: "Yard", AccountID: &four}
	b.store.mu.Unlock()
	b.store.setPlan(3, plans.Essential)
	for id, why := range map[int]string{3: "a plan", 4: "a location"} {
		if code, _, e := patchBilling(t, b, id, `{"status":"unpaid"}`); code != 422 || len(e.Fields) == 0 || e.Fields[0].Field != "body.status" {
			t.Errorf("unpaid on an account with only %s: %d %+v", why, code, e)
		}
	}
	if code, got, _ := patchBilling(t, b, 5, `{"status":"unpaid"}`); code != 200 || got.State != "unpaid" {
		t.Errorf("unpaid on an account with nothing: %d %+v", code, got)
	}

	// What staff can do: a freeze is 90 days when no date is given, and the
	// hold of an account that is already frozen can be ended sooner with the
	// second key, but never in less than a day, and never by this call.
	b = newBillingHarness(t)
	b.store.setBilling(1, paid)
	code, got, _ := patchBilling(t, b, 1, `{"status":"frozen"}`)
	if code != 200 || !got.HoldEndsAt.Equal(testNow.AddDate(0, 0, 90)) {
		t.Fatalf("freeze: %d %+v", code, got)
	}
	code, got, _ = patchBilling(t, b, 1, `{"status":"ended","confirm_end_hold":true}`)
	if code != 200 || got.Status != "frozen" || got.State != "frozen" || !got.HoldEndsAt.Equal(testNow.Add(24*time.Hour)) {
		t.Fatalf("ended with the key on a frozen account: %d %+v (want still frozen, hold in 24 hours)", code, got)
	}
	// It is written down, with the key.
	last := b.store.ledger[len(b.store.ledger)-1]
	if last.Kind != billing.KindUpdated || last.Actor != "staff" || !strings.Contains(string(last.Detail), `"confirm_end_hold":true`) || !strings.Contains(string(last.Detail), `"hold_ends_at"`) {
		t.Errorf("ledger row of the shortened hold: %s %s", last.Kind, last.Detail)
	}
	// There is a day to undo it: any later date is accepted without the key.
	if code, got, _ = patchBilling(t, b, 1, `{"hold_ends_at":"`+rfc(testNow.AddDate(0, 0, 90))+`"}`); code != 200 || !got.HoldEndsAt.Equal(testNow.AddDate(0, 0, 90)) {
		t.Fatalf("undo: %d %+v", code, got)
	}
	// With a date: exactly a day is the nearest.
	if code, got, _ = patchBilling(t, b, 1, `{"confirm_end_hold":true,"hold_ends_at":"`+rfc(testNow.Add(24*time.Hour))+`"}`); code != 200 || got.Status != "frozen" || !got.HoldEndsAt.Equal(testNow.Add(24*time.Hour)) {
		t.Fatalf("shorten to a day: %d %+v", code, got)
	}
	if k := ledgerKinds(b.store); len(k) != 4 {
		t.Errorf("every edit wrote its row: %v", k)
	}
	// Nothing in this test ever stored `ended`.
	for id := int32(1); id <= 5; id++ {
		if s := stored(b, id).BillingStatus; s == plans.StatusEnded {
			t.Errorf("account %d was ended by a staff call", id)
		}
	}
	// An account the job ended can still be edited without being "set" ended.
	b.store.setBilling(1, offStates()["ended"])
	if code, got, _ = patchBilling(t, b, 1, `{"status":"ended","camera_seats":3}`); code != 200 || got.Status != "ended" {
		t.Errorf("seats on an ended account: %d %+v", code, got)
	}
}

// Finding 1, the staff half. An "active" override that staff clear (or
// replace by a freeze) did not use up the hold or the grace: the clock starts
// again in full. A "frozen" override restarts nothing.
func TestUpdateAccountBillingOverrideEndRestartsTheClock(t *testing.T) {
	rfc := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	b := newBillingHarness(t)
	hold := testNow.AddDate(0, 0, 10)
	b.store.setBilling(1, func(r *db.GetAccountBillingRow) {
		r.BillingStatus, r.BillingSource, r.FrozenAt, r.HoldEndsAt = plans.StatusFrozen, pgText("invoice"), pgts(testNow.AddDate(0, 0, -80)), pgts(hold)
	})
	clear := func(what string, wantHold time.Time) {
		t.Helper()
		code, got, _ := patchBilling(t, b, 1, `{"override":{"mode":null}}`)
		if code != 200 || got.Status != "frozen" || got.State != "frozen" || got.Override != nil || !got.HoldEndsAt.Equal(wantHold) {
			t.Fatalf("%s: %d status %s state %s hold %v, want frozen until %v", what, code, got.Status, got.State, got.HoldEndsAt, wantHold)
		}
	}
	// Held active for 100 days, far past the hold date, then released.
	if code, got, _ := patchBilling(t, b, 1, `{"override":{"mode":"active"}}`); code != 200 || got.State != "active" || !got.HoldEndsAt.Equal(hold) {
		t.Fatalf("hold active: %d %+v", code, got)
	}
	*b.now = testNow.AddDate(0, 0, 100)
	clear("cleared after 100 days", b.now.AddDate(0, 0, 90))
	k := ledgerKinds(b.store)
	if fmt.Sprint(k[len(k)-2:]) != "[staff:billing.updated:staff staff:override.set:staff]" || !strings.Contains(string(b.store.ledger[len(b.store.ledger)-2].Detail), "hold_ends_at") {
		t.Errorf("ledger = %v", k)
	}
	// Again and again: each release is a full hold from that day.
	for i := 0; i < 3; i++ {
		if code, _, _ := patchBilling(t, b, 1, `{"override":{"mode":"active","note":"again"}}`); code != 200 {
			t.Fatal("hold active again")
		}
		*b.now = b.now.AddDate(0, 0, 45)
		clear(fmt.Sprintf("round %d", i), b.now.AddDate(0, 0, 90))
	}
	// A staff freeze held nothing active: clearing it leaves the hold alone.
	holdNow := stored(b, 1).HoldEndsAt.Time
	if code, _, _ := patchBilling(t, b, 1, `{"override":{"mode":"frozen"}}`); code != 200 {
		t.Fatal("staff freeze")
	}
	*b.now = b.now.AddDate(0, 0, 20)
	clear("a frozen override cleared", holdNow)
	// Replaced by a freeze rather than cleared: the active one still ended.
	if code, _, _ := patchBilling(t, b, 1, `{"override":{"mode":"active"}}`); code != 200 {
		t.Fatal("hold active")
	}
	*b.now = b.now.AddDate(0, 0, 200)
	if code, got, _ := patchBilling(t, b, 1, `{"override":{"mode":"frozen"}}`); code != 200 || !got.HoldEndsAt.Equal(b.now.AddDate(0, 0, 90)) {
		t.Fatalf("active replaced by frozen: %d %+v", code, got)
	}
	// One that ran out by its date, cleared before the job got to it: the
	// hold runs from when it ran out.
	until := b.now.AddDate(0, 0, 30)
	if code, _, _ := patchBilling(t, b, 1, `{"override":{"mode":"active","until":"`+rfc(until)+`"}}`); code != 200 {
		t.Fatal("hold active until")
	}
	*b.now = until.AddDate(0, 0, 2)
	// Every member is already shown the restarted date, not the stale one.
	if got := decode[AccountBilling](t, call(t, b.h, http.MethodGet, "/v1/accounts/1/billing", as("victor"), nil).Body.Bytes()); got.State != "frozen" || got.HoldEndsAt == nil || !got.HoldEndsAt.Equal(until.AddDate(0, 0, 90)) {
		t.Errorf("viewer, before the job ended the override: %+v", got)
	}
	clear("cleared after it ran out", until.AddDate(0, 0, 90))
	// A date staff give in the same edit stands.
	if code, _, _ := patchBilling(t, b, 1, `{"override":{"mode":"active"}}`); code != 200 {
		t.Fatal("hold active")
	}
	given := b.now.AddDate(0, 0, 300)
	if code, got, _ := patchBilling(t, b, 1, `{"override":{"mode":null},"hold_ends_at":"`+rfc(given)+`"}`); code != 200 || !got.HoldEndsAt.Equal(given) {
		t.Fatalf("explicit date with the clear: %d %+v", code, got)
	}
	if stored(b, 1).BillingStatus != plans.StatusFrozen {
		t.Error("the account left frozen")
	}

	// The grace of a past-due account, the same way.
	b = newBillingHarness(t)
	b.store.setBilling(1, func(r *db.GetAccountBillingRow) {
		r.BillingStatus, r.BillingSource, r.GraceEndsAt = plans.StatusPastDue, pgText("invoice"), pgts(testNow.AddDate(0, 0, 2))
	})
	if code, _, _ := patchBilling(t, b, 1, `{"override":{"mode":"active"}}`); code != 200 {
		t.Fatal("hold active")
	}
	*b.now = testNow.AddDate(0, 0, 40)
	code, got, _ := patchBilling(t, b, 1, `{"override":{"mode":null}}`)
	if code != 200 || got.Status != "past_due" || got.State != "past_due" || !got.GraceEndsAt.Equal(b.now.AddDate(0, 0, 14)) {
		t.Fatalf("grace after the override was cleared: %d %+v", code, got)
	}
	if rec := call(t, b.h, http.MethodGet, "/v1/cameras/11/still.jpg", as("alice"), nil); rec.Code != 200 {
		t.Errorf("member inside the restarted grace: %d", rec.Code)
	}
}

// Finding 5. While an account's service is off, a private camera's address
// is not given to its members or tokens, whether it plays from NationCam's
// streaming server or from somewhere else; a public camera's is, and staff
// still read the source.
func TestFrozenCameraAddressIsWithheld(t *testing.T) {
	const external = "https://cdn.example.com/live/site-office.m3u8"
	for name, freeze := range offStates() {
		b := newBillingHarness(t)
		b.store.mu.Lock()
		// 11 is private through its location and plays from the streaming
		// server; 12 becomes a private camera with an outside source.
		c := b.store.camera(12)
		c.Status, c.Visibility, c.Src, c.StreamID = "active", "private", external, pgtype.Text{}
		internal := b.store.camera(11).Src
		b.store.mu.Unlock()
		tok := bearer(mustCreate(t, b.h, "read:cameras").Token)
		members := map[string]map[string]string{"admin": as("alice"), "viewer": as("victor"), "token": tok}
		one := func(hdr map[string]string, id int) (Camera, string) {
			rec := call(t, b.h, http.MethodGet, fmt.Sprintf("/v1/cameras/%d", id), hdr, nil)
			if rec.Code != 200 {
				t.Fatalf("%s: get camera %d: %d %s", name, id, rec.Code, rec.Body.String())
			}
			return decode[Camera](t, rec.Body.Bytes()), rec.Body.String()
		}
		for who, hdr := range members {
			for id, src := range map[int]string{11: internal, 12: external} {
				if cam, _ := one(hdr, id); cam.Playback.URL != src || cam.Service != "on" {
					t.Fatalf("%s: %s, camera %d before the freeze: %+v", name, who, id, cam.Playback)
				}
			}
		}
		b.store.setBilling(1, freeze)
		for who, hdr := range members {
			for _, id := range []int{11, 12} {
				cam, body := one(hdr, id)
				if cam.Playback.URL != "" || cam.Service != "frozen" || strings.Contains(body, "cdn.example.com") || strings.Contains(body, internal) {
					t.Errorf("%s: %s got camera %d's address while frozen: %s", name, who, id, body)
				}
				if cam.Playback.Type == "" || cam.Name == "" {
					t.Errorf("%s: the rest of the camera is gone: %s", name, body)
				}
			}
			// The list is the same shape.
			rec := call(t, b.h, http.MethodGet, "/v1/accounts/1/cameras", hdr, nil)
			if rec.Code != 200 || strings.Contains(rec.Body.String(), "cdn.example.com") {
				t.Errorf("%s: %s, list: %d %s", name, who, rec.Code, rec.Body.String())
			}
			for _, cam := range decode[cameraList](t, rec.Body.Bytes()).Data {
				if (cam.Service == "frozen") != (cam.Playback.URL == "") || (cam.ID == 10 && cam.Playback.URL == "") {
					t.Errorf("%s: %s, list: camera %d service %s url %q", name, who, cam.ID, cam.Service, cam.Playback.URL)
				}
			}
			// A public camera of the frozen account keeps its address.
			if cam, _ := one(hdr, 10); cam.Playback.URL == "" || cam.Service != "on" {
				t.Errorf("%s: %s, public camera: %+v", name, who, cam)
			}
		}
		// Staff support the account: the source is on the staff shape.
		rec := call(t, b.h, http.MethodGet, "/v1/staff/cameras", staff(), nil)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"source":"`+external+`"`) {
			t.Errorf("%s: staff list: %d %s", name, rec.Code, rec.Body.String())
		}
		// Paid: the address is back.
		b.store.setBilling(1, onStates()["paid"])
		if cam, _ := one(as("victor"), 12); cam.Playback.URL != external || cam.Service != "on" {
			t.Errorf("%s: after payment: %+v", name, cam)
		}
	}
}

// Finding 6. One rule in every shape: every member (and a token) sees the
// state and the two dates while they apply; only admins and staff see who
// bills the account, seats, the paid period and the override.
func TestBillingDatesAreTheSameInEveryShape(t *testing.T) {
	grace, hold := testNow.AddDate(0, 0, 9), testNow.AddDate(0, 0, 60)
	type dates struct {
		State       string     `json:"state"`
		GraceEndsAt *time.Time `json:"grace_ends_at"`
		HoldEndsAt  *time.Time `json:"hold_ends_at"`
	}
	eq := func(a, b *time.Time) bool { return (a == nil) == (b == nil) && (a == nil || a.Equal(*b)) }
	for name, tc := range map[string]struct {
		set         func(*db.GetAccountBillingRow)
		grace, hold *time.Time
		inMessage   string
	}{
		"past due": {func(r *db.GetAccountBillingRow) {
			r.BillingStatus, r.BillingSource, r.GraceEndsAt = plans.StatusPastDue, pgText("invoice"), pgts(grace)
		}, &grace, nil, "10 March 2027"},
		"frozen": {func(r *db.GetAccountBillingRow) {
			r.BillingStatus, r.BillingSource, r.FrozenAt, r.HoldEndsAt = plans.StatusFrozen, pgText("invoice"), pgts(testNow), pgts(hold)
		}, nil, &hold, "30 April 2027"},
		"frozen, held active by staff": {func(r *db.GetAccountBillingRow) {
			r.BillingStatus, r.BillingSource, r.HoldEndsAt, r.ServiceOverride = plans.StatusFrozen, pgText("invoice"), pgts(hold), pgText(plans.OverrideActive)
		}, nil, nil, "paid up"},
		"paid, frozen by staff": {func(r *db.GetAccountBillingRow) {
			r.BillingStatus, r.BillingSource, r.ServiceOverride = plans.StatusActive, pgText("invoice"), pgText(plans.OverrideFrozen)
		}, nil, nil, "frozen"},
		"ended": {func(r *db.GetAccountBillingRow) {
			r.BillingStatus, r.BillingSource, r.HoldEndsAt = plans.StatusEnded, pgText("invoice"), pgts(testNow.AddDate(0, 0, -1))
		}, nil, nil, "ended"},
		"exempt": {func(r *db.GetAccountBillingRow) {}, nil, nil, "not billed"},
	} {
		b := newBillingHarness(t)
		seats := int32(4)
		b.store.setBilling(1, func(r *db.GetAccountBillingRow) {
			tc.set(r)
			r.CameraSeats, r.PaidThrough, r.ServiceOverrideNote = &seats, pgts(testNow.AddDate(0, 0, -5)), "internal"
		})
		tok := bearer(mustCreate(t, b.h, "read:cameras").Token)

		// 1 and 2: get-account-billing as a viewer, and its message.
		rec := call(t, b.h, http.MethodGet, "/v1/accounts/1/billing", as("victor"), nil)
		viewer := decode[AccountBilling](t, rec.Body.Bytes())
		if rec.Code != 200 || !eq(viewer.GraceEndsAt, tc.grace) || !eq(viewer.HoldEndsAt, tc.hold) || !strings.Contains(viewer.Message, tc.inMessage) {
			t.Errorf("%s: viewer's billing: %d %s", name, rec.Code, rec.Body.String())
		}
		var raw map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &raw)
		for _, k := range []string{"status", "source", "camera_seats", "cameras_used", "paid_through", "frozen_at", "cancel_at_period_end", "override", "account_id", "stripe_customer_id", "streams_stopped_at"} {
			if _, ok := raw[k]; ok {
				t.Errorf("%s: a viewer is shown %s: %s", name, k, rec.Body.String())
			}
		}
		// The admin sees the rest, and never fewer dates than the viewer.
		admin := decode[AccountBilling](t, call(t, b.h, http.MethodGet, "/v1/accounts/1/billing", as("alice"), nil).Body.Bytes())
		if admin.CameraSeats == nil || admin.PaidThrough == nil || admin.Status == "" || admin.Message != viewer.Message ||
			(tc.grace != nil && !eq(admin.GraceEndsAt, tc.grace)) || (tc.hold != nil && !eq(admin.HoldEndsAt, tc.hold)) {
			t.Errorf("%s: admin's billing: %+v", name, admin)
		}
		// 3: the account's `billing`, for a viewer, an admin and a token.
		for who, hdr := range map[string]map[string]string{"viewer": as("victor"), "admin": as("alice"), "token": tok} {
			rec := call(t, b.h, http.MethodGet, "/v1/accounts", hdr, nil)
			var list struct {
				Data []struct {
					ID      int32                      `json:"id"`
					Billing map[string]json.RawMessage `json:"billing"`
				} `json:"data"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &list)
			found := false
			for _, a := range list.Data {
				if a.ID != 1 {
					continue
				}
				found = true
				body, _ := json.Marshal(a.Billing)
				got := decode[dates](t, body)
				if got.State != viewer.State || !eq(got.GraceEndsAt, viewer.GraceEndsAt) || !eq(got.HoldEndsAt, viewer.HoldEndsAt) {
					t.Errorf("%s: %s, the account's billing %s differs from get-account-billing %+v", name, who, body, viewer)
				}
				for k := range a.Billing {
					if k != "state" && k != "grace_ends_at" && k != "hold_ends_at" {
						t.Errorf("%s: %s, the account's billing carries %s", name, who, k)
					}
				}
			}
			if rec.Code != 200 || !found {
				t.Fatalf("%s: %s, list accounts: %d %s", name, who, rec.Code, rec.Body.String())
			}
		}
	}
}

// Finding 3, through the operations: reactivating an account, moving a
// camera or a location out of a frozen account, and making a camera or its
// location public all start the stream the freeze had stopped, and nothing
// else.
func TestStreamsFollowMovesAndVisibility(t *testing.T) {
	setup := func() *billingHarness {
		b := newBillingHarness(t)
		seedLocs(b.store)
		b.store.mu.Lock()
		b.store.camera(10).Visibility = "private" // private by itself; 11 is private through location 7
		b.store.mu.Unlock()
		if code, got, _ := patchBilling(t, b, 1, `{"override":{"mode":"frozen"}}`); code != 200 || got.StreamsStoppedAt == nil {
			t.Fatalf("freeze: %d %+v", code, got)
		}
		if fmt.Sprint(b.store.fs.calls) != "[stop stream-10 stop stream-11]" {
			t.Fatalf("freeze stopped %v", b.store.fs.calls)
		}
		b.store.fs.calls = nil
		return b
	}
	marked := func(b *billingHarness) string {
		ids, _ := b.store.ListStoppedStreams(context.Background())
		return fmt.Sprint(ids)
	}
	for name, tc := range map[string]struct {
		path  string
		body  map[string]any
		calls string
		left  string
	}{
		"camera moved to an account in service":   {"/v1/cameras/10/account", map[string]any{"account_id": 2}, "[start stream-10 stop stream-11]", "[11]"},
		"location moved to an account in service": {"/v1/locations/7/account", map[string]any{"account_id": 2}, "[stop stream-10 start stream-11]", "[10]"},
		"camera made public":                      {"/v1/cameras/10/visibility", map[string]any{"visibility": "public"}, "[start stream-10 stop stream-11]", "[11]"},
		"location made public":                    {"/v1/locations/7/visibility", map[string]any{"visibility": "public"}, "[stop stream-10 start stream-11]", "[10]"},
	} {
		b := setup()
		if rec := call(t, b.h, http.MethodPut, tc.path, staff(), tc.body); rec.Code != 200 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
		if fmt.Sprint(b.store.fs.calls) != tc.calls || marked(b) != tc.left {
			t.Errorf("%s: streams %v (want %s), still marked %s (want %s)", name, b.store.fs.calls, tc.calls, marked(b), tc.left)
		}
	}
	// Reactivation starts both and nothing more; a second edit does nothing.
	b := setup()
	if code, got, _ := patchBilling(t, b, 1, `{"override":{"mode":null}}`); code != 200 || got.StreamsStoppedAt != nil {
		t.Fatalf("reactivate: %d %+v", code, got)
	}
	if fmt.Sprint(b.store.fs.calls) != "[start stream-10 start stream-11]" || marked(b) != "[]" {
		t.Errorf("reactivation: %v, marked %s", b.store.fs.calls, marked(b))
	}
	b.store.fs.calls = nil
	if code, _, _ := patchBilling(t, b, 1, `{"camera_seats":5}`); code != 200 || len(b.store.fs.calls) != 0 {
		t.Errorf("a later edit touched streams: %v", b.store.fs.calls)
	}
	// A stream that is gone from the streaming server is given up on, once.
	b = setup()
	b.store.fs.fail = fmt.Errorf("start: %w", billing.ErrStreamGone)
	if code, got, _ := patchBilling(t, b, 1, `{"override":{"mode":null}}`); code != 200 || got.StreamsStoppedAt != nil || marked(b) != "[]" {
		t.Errorf("reactivation with the streams gone: %d, marked %s", code, marked(b))
	}
}
