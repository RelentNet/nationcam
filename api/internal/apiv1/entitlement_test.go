package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

func (f *fakeStore) setPlan(account int32, plan string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.plans == nil {
		f.plans = map[int32]db.GetAccountPlanRow{}
	}
	f.plans[account] = db.GetAccountPlanRow{Plan: pgtype.Text{String: plan, Valid: plan != ""}}
}

// The single gate (DAN-585): a paid setting is refused for a camera that is
// not entitled to it, whoever asks. Staff are the only ones who can ask here,
// and staff are refused.
//
// Camera 30 is public and belongs to no account; camera 20's account (2) has
// no plan; camera 10's account (1) is put on each plan in turn.
func TestPaidSettingGate(t *testing.T) {
	h, store := staffRouter(t)
	put := func(camera int32, minutes int) *httptest.ResponseRecorder {
		t.Helper()
		return call(t, h, http.MethodPut, fmt.Sprintf("/v1/cameras/%d/capture-interval", camera), staff(), map[string]any{"minutes": minutes})
	}
	refused := func(what string, camera int32, minutes int, message string) {
		t.Helper()
		rec := put(camera, minutes)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403 (%s)", what, rec.Code, rec.Body.String())
		}
		if e := decodeError(t, rec); e.Code != "forbidden" || e.Message != message {
			t.Errorf("%s: error = %q %q, want forbidden %q", what, e.Code, e.Message, message)
		}
		if got := store.camera(camera).CaptureIntervalMinutes; got != 0 {
			t.Errorf("%s: a refused call stored %d", what, got)
		}
	}

	if c := store.camera(30); c.AccountID != nil || c.Visibility != "public" {
		t.Fatalf("camera 30 should be public with no account: %+v", c)
	}
	for _, m := range []int{1, 5} {
		refused("public camera with no account", 30, m, "camera 30 is not on a paid plan: it has no account")
		refused("account with no plan", 20, m, "camera 20 is not on a paid plan: its account has no plan")
	}

	store.setPlan(1, plans.Essential)
	refused("essential, every minute", 10, 1, "the Essential plan captures every 15 minutes at most")
	refused("essential, every 5 minutes", 10, 5, "the Essential plan captures every 15 minutes at most")

	store.setPlan(1, "enterprise") // a plan a newer build stored
	refused("unknown plan", 10, 1, "camera 10 is not on a paid plan: its account's plan is not one this server knows")

	if ev := store.events(); len(ev) != 0 {
		t.Fatalf("refused calls sent events: %v", ev)
	}

	for _, plan := range []string{plans.Pro, plans.Premium} {
		store.setPlan(1, plan)
		for _, m := range []int{1, 5, 15} {
			rec := put(10, m)
			want(t, rec, 200, fmt.Sprintf("%s at %d", plan, m))
			got := decode[CaptureInterval](t, rec.Body.Bytes())
			if got != (CaptureInterval{CameraID: 10, CaptureIntervalMinutes: m, EffectiveMinutes: m}) {
				t.Errorf("%s at %d = %+v", plan, m, got)
			}
			if stored := store.camera(10).CaptureIntervalMinutes; int(stored) != m {
				t.Errorf("%s at %d: stored %d", plan, m, stored)
			}
		}
	}
	// Each change told the account's webhooks, with the effective interval.
	store.mu.Lock()
	payload := string(store.deliveries[len(store.deliveries)-1].payload)
	store.mu.Unlock()
	if ev := store.events(); len(ev) != 6 || slices.ContainsFunc(ev, func(e string) bool { return e != "camera.updated" }) {
		t.Errorf("events = %v, want six camera.updated", ev)
	}
	if !strings.Contains(payload, `"capture_interval_minutes":15`) {
		t.Errorf("the event does not carry the interval: %s", payload)
	}

	// The standard interval is not a paid setting: any camera can be set
	// (back) to it, account and plan or not.
	for _, camera := range []int32{30, 20} {
		rec := put(camera, 15)
		want(t, rec, 200, "the standard interval")
		if got := decode[CaptureInterval](t, rec.Body.Bytes()); got.CaptureIntervalMinutes != 15 || got.EffectiveMinutes != 15 {
			t.Errorf("camera %d = %+v", camera, got)
		}
	}

	for name, tc := range map[string]struct {
		camera int32
		body   string
		status int
	}{
		"unknown camera":       {999, `{"minutes":15}`, 404},
		"unknown camera, fast": {999, `{"minutes":1}`, 404},
		"not an interval":      {10, `{"minutes":10}`, 422},
		"zero":                 {10, `{"minutes":0}`, 422},
		"no key":               {10, `{}`, 422},
		"not a number":         {10, `{"minutes":"1"}`, 422},
	} {
		rec := callRaw(t, h, http.MethodPut, fmt.Sprintf("/v1/cameras/%d/capture-interval", tc.camera), staff(), tc.body)
		if rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d", name, rec.Code, tc.status)
		}
	}
}

// What is set is kept when the account loses its plan; what the camera gets,
// and what every read shows, follows the plan.
func TestCaptureIntervalFollowsThePlan(t *testing.T) {
	h, store := staffRouter(t)
	store.setPlan(1, plans.Pro)
	want(t, call(t, h, http.MethodPut, "/v1/cameras/10/capture-interval", staff(), map[string]any{"minutes": 1}), 200, "set")

	read := func() (Camera, StaffCamera) {
		t.Helper()
		rec := call(t, h, http.MethodGet, "/v1/cameras/10", as("alice"), nil)
		want(t, rec, 200, "member read")
		mine := decode[Camera](t, rec.Body.Bytes())
		rec = call(t, h, http.MethodGet, "/v1/staff/cameras?account_id=1", staff(), nil)
		want(t, rec, 200, "staff list")
		for _, c := range decode[staffCameraList](t, rec.Body.Bytes()).Data {
			if c.ID == 10 {
				return mine, c
			}
		}
		t.Fatal("camera 10 is not in the staff list")
		return Camera{}, StaffCamera{}
	}
	for _, tc := range []struct {
		plan      string
		effective int
	}{{plans.Pro, 1}, {plans.Essential, 15}, {"", 15}, {plans.Premium, 1}} {
		store.setPlan(1, tc.plan)
		mine, theirs := read()
		if mine.CaptureIntervalMinutes != tc.effective || theirs.CaptureIntervalMinutes != tc.effective {
			t.Errorf("plan %q: effective = %d (member) and %d (staff), want %d", tc.plan, mine.CaptureIntervalMinutes, theirs.CaptureIntervalMinutes, tc.effective)
		}
		if theirs.CaptureIntervalSet != 1 || store.camera(10).CaptureIntervalMinutes != 1 {
			t.Errorf("plan %q: the setting changed: %d, stored %d", tc.plan, theirs.CaptureIntervalSet, store.camera(10).CaptureIntervalMinutes)
		}
	}

	// A camera nobody set reads 15, in the list and alone, as a token too.
	tok := mustCreate(t, h, "read:cameras").Token
	rec := call(t, h, http.MethodGet, "/v1/accounts/1/cameras", bearer(tok), nil)
	want(t, rec, 200, "token list")
	list := decode[cameraList](t, rec.Body.Bytes()).Data
	if len(list) < 2 {
		t.Fatalf("list = %+v", list)
	}
	for _, c := range list {
		wantMin := 15
		if c.ID == 10 {
			wantMin = 1
		}
		if c.CaptureIntervalMinutes != wantMin {
			t.Errorf("camera %d reads %d, want %d", c.ID, c.CaptureIntervalMinutes, wantMin)
		}
	}
}

func TestArchiveStats(t *testing.T) {
	since := time.Date(2026, 12, 13, 8, 0, 0, 0, time.FixedZone("CST", -6*3600))
	last := time.Date(2026, 12, 13, 15, 4, 0, 0, time.UTC)
	var api huma.API
	h := routerFor(t, Deps{Store: newFakeStore(), ArchiveStats: func() archive.StatsSnapshot {
		return archive.StatsSnapshot{Since: since, Cameras: []archive.CameraStats{
			{CameraID: 10, IntervalMinutes: 1, Frames: 420, Bytes: 126_000_000, AvgBytes: 300_000, MaxBytes: 410_000,
				AvgMs: 850, MaxMs: 4200, Failed: 2, Late: 3, Unchanged: 14, LastCaptureAt: last},
			{CameraID: 11, IntervalMinutes: 15, Failed: 7},
		}}
	}}, &api)

	rec := call(t, h, http.MethodGet, "/v1/staff/archive/stats", staff(), nil)
	want(t, rec, 200, "stats")
	got := decode[struct {
		Since time.Time            `json:"since"`
		Data  []ArchiveCameraStats `json:"data"`
	}](t, rec.Body.Bytes())
	if !got.Since.Equal(since) || len(got.Data) != 2 {
		t.Fatalf("stats = %+v", got)
	}
	a := got.Data[0]
	if a.CameraID != 10 || a.IntervalMinutes != 1 || a.Frames != 420 || a.Bytes != 126_000_000 || a.AvgBytes != 300_000 || a.MaxBytes != 410_000 ||
		a.AvgMs != 850 || a.MaxMs != 4200 || a.Failed != 2 || a.Late != 3 || a.Unchanged != 14 || a.LastCaptureAt == nil || !a.LastCaptureAt.Equal(last) {
		t.Errorf("camera 10 = %+v", a)
	}
	if b := got.Data[1]; b.CameraID != 11 || b.Failed != 7 || b.LastCaptureAt != nil {
		t.Errorf("camera 11 = %+v", b)
	}
	if strings.Contains(rec.Body.String(), `"last_capture_at":"0001`) {
		t.Error("a camera with no frame has a last capture time")
	}

	// Staff only, and never a token.
	if rec := call(t, h, http.MethodGet, "/v1/staff/archive/stats", as("alice"), nil); rec.Code != 403 {
		t.Errorf("as a member: %d", rec.Code)
	}
	op := api.OpenAPI().Paths["/staff/archive/stats"].Get
	if op == nil || op.OperationID != "get-archive-stats" || op.Extensions["x-session-only"] != true {
		t.Fatalf("get-archive-stats in the spec = %+v", op)
	}

	// No job on this server: 503, and an empty job: an empty list, not null.
	h, _, _ = testRouterWithStore(t)
	if rec := call(t, h, http.MethodGet, "/v1/staff/archive/stats", staff(), nil); rec.Code != 503 || decodeError(t, rec).Code != "unavailable" {
		t.Errorf("no job: %d", rec.Code)
	}
	h = routerFor(t, Deps{Store: newFakeStore(), ArchiveStats: (*archive.Stats)(nil).Snapshot})
	rec = call(t, h, http.MethodGet, "/v1/staff/archive/stats", staff(), nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("empty job: %d %s", rec.Code, rec.Body.String())
	}
}

// entitled itself, for the callers to come: a Need of nothing asks only that
// the camera is on a paid plan.
func TestEntitledWithoutACaptureNeed(t *testing.T) {
	store := newFakeStore()
	seedCameras(store)
	d := Deps{Store: store}
	ctx := context.Background()
	if _, err := d.entitled(ctx, *store.camera(30), plans.Need{}); err == nil || err.(*ErrorResponse).GetStatus() != 403 {
		t.Errorf("no account: %v", err)
	}
	if _, err := d.entitled(ctx, *store.camera(10), plans.Need{}); err == nil || err.(*ErrorResponse).GetStatus() != 403 {
		t.Errorf("no plan: %v", err)
	}
	store.setPlan(1, plans.Essential)
	spec, err := d.entitled(ctx, *store.camera(10), plans.Need{})
	if err != nil || !spec.Paid || spec.Plan != plans.Essential || spec.FastestCaptureMinutes != 15 {
		t.Errorf("essential: %+v, %v", spec, err)
	}
}
