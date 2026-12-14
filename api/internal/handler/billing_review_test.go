package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// DAN-627 review, finding 5. While an account's service is off, /me does not
// give a member the address of a private camera, whether it plays from
// NationCam's streaming server or from somewhere else: an outside address
// plays without a stream token, so the refusal of the token alone would not
// stop it. A public camera's is given, and staff still get it.
func TestFreezeWithholdsPrivateSourcesFromMembers(t *testing.T) {
	const external = "https://cdn.example.com/live/site-office.m3u8"
	h := newOwnerHarness(t, true)
	sub := h.store.addSub("alice", statusApproved, 1)
	pub := h.store.addVid("alice", statusActive, sub, "pub-stream")
	ours := h.store.addVid("alice", statusActive, sub, "priv-stream")
	theirs := h.store.addVid("alice", statusActive, sub, "")
	h.store.mu.Lock()
	for _, id := range []int32{ours, theirs} {
		v := h.store.vids[id]
		v.Visibility = visibilityPrivate
		if id == theirs {
			v.Src = external
		}
		h.store.vids[id] = v
	}
	account := *h.store.vids[ours].AccountID
	h.store.mu.Unlock()
	set := func(row db.GetAccountPlanRow) {
		h.store.mu.Lock()
		h.store.billing[account] = row
		h.store.mu.Unlock()
	}
	type row struct {
		VideoID  int32   `json:"video_id"`
		Src      string  `json:"src"`
		StreamID *string `json:"stream_id"`
		Service  string  `json:"service"`
		Title    string  `json:"title"`
	}
	list := func(ctx context.Context) (map[int32]row, string) {
		t.Helper()
		rec := h.do(ctx, http.MethodGet, "/me/videos", "")
		var rows []row
		if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("list: %d %v %s", rec.Code, err, rec.Body.String())
		}
		out := map[int32]row{}
		for _, r := range rows {
			out[r.VideoID] = r
		}
		return out, rec.Body.String()
	}
	alice, staff := as("alice", ""), as("alice", "admin")

	// In service: as before the fix (the proxy form for the Restreamer one,
	// the stored address for the outside one), now with service "on".
	got, _ := list(alice)
	if got[ours].Src != hlsPublicSrc(ours, "https://streamer.example/memfs/priv-stream.m3u8") || got[ours].StreamID != nil || got[ours].Service != serviceOn ||
		got[theirs].Src != external || got[theirs].Service != serviceOn || got[pub].Service != serviceOn || got[pub].StreamID == nil {
		t.Fatalf("in service: %+v", got)
	}

	for name, off := range map[string]db.GetAccountPlanRow{
		"frozen":       {BillingStatus: plans.StatusFrozen},
		"ended":        {BillingStatus: plans.StatusEnded},
		"unpaid":       {BillingStatus: plans.StatusUnpaid},
		"staff freeze": {BillingStatus: plans.StatusExempt, ServiceOverride: pgtype.Text{String: plans.OverrideFrozen, Valid: true}},
	} {
		set(off)
		got, body := list(alice)
		for _, id := range []int32{ours, theirs} {
			if r := got[id]; r.Src != "" || r.StreamID != nil || r.Service != serviceFrozen || r.Title == "" {
				t.Errorf("%s: member got private camera %d as %+v", name, id, r)
			}
		}
		if strings.Contains(body, "cdn.example.com") || strings.Contains(body, "priv-stream") || strings.Contains(body, "/api/hls/") {
			t.Errorf("%s: a private source is in the member's list: %s", name, body)
		}
		if r := got[pub]; r.Src == "" || r.StreamID == nil || r.Service != serviceOn {
			t.Errorf("%s: the public camera: %+v", name, r)
		}
		// The single-camera responses are the same shape: an edit and a pause.
		for what, rec := range map[string]*httptest.ResponseRecorder{
			"edit": h.do(alice, http.MethodPut, "/me/videos/"+itoa(theirs), `{"title":"Office"}`),
		} {
			var r row
			if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil || rec.Code != http.StatusOK || r.Src != "" || r.StreamID != nil || r.Service != serviceFrozen ||
				strings.Contains(rec.Body.String(), "cdn.example.com") {
				t.Errorf("%s: %s: %d %s", name, what, rec.Code, rec.Body.String())
			}
		}
		// NationCam staff support the account: nothing is withheld from them.
		if got, _ := list(staff); got[theirs].Src != external || got[theirs].Service != serviceOn {
			t.Errorf("%s: staff: %+v", name, got[theirs])
		}
	}
	// Paid: the addresses are back.
	set(db.GetAccountPlanRow{BillingStatus: plans.StatusActive})
	if got, _ := list(alice); got[theirs].Src != external || got[ours].Src == "" || got[ours].Service != serviceOn {
		t.Errorf("after payment: %+v", got)
	}
}

// Finding 3, the unversioned move and visibility routes: each is followed by
// the stream sync (billing.Syncer.Stopped), which starts a camera a freeze
// had stopped if it is now in service. What that sync does is tested in
// internal/billing; here, that the four routes call it.
func TestMoveAndVisibilityRoutesAreFollowedByTheStreamSync(t *testing.T) {
	calls, served := 0, 0
	h := thenStreamsFollow(func(w http.ResponseWriter, r *http.Request) {
		if calls != 0 {
			t.Error("the sync ran before the handler had written the change")
		}
		served++
		w.WriteHeader(http.StatusOK)
	}, func(context.Context) { calls++ })
	h(httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/videos/1/account", nil))
	if served != 1 || calls != 1 {
		t.Fatalf("handler ran %d times, sync %d", served, calls)
	}
	// nil (tests that mount routes without one) is skipped, and with no
	// streaming server or database there is nothing to do.
	thenStreamsFollow(func(http.ResponseWriter, *http.Request) {}, nil)(httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/", nil))
	streamsFollow(nil, nil)(context.Background())

	// The four routes are wired through it.
	src := routerSource(t)
	for _, route := range []string{
		`Put("/videos/{id}/visibility", thenStreamsFollow(SetVideoVisibility(`,
		`Put("/sublocations/{id}/visibility", thenStreamsFollow(SetSublocationVisibility(`,
		`Put("/videos/{id}/account", thenStreamsFollow(AssignVideoAccount(`,
		`Put("/sublocations/{id}/account", thenStreamsFollow(AssignSublocationAccount(`,
	} {
		if !strings.Contains(src, route) {
			t.Errorf("router.go does not wire %s", route)
		}
	}
}

func routerSource(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("router.go")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
