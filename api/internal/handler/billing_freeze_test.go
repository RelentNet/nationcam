package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Billing freeze (DAN-627), route by route. Every route that serves a
// private camera's media is here: a member is refused while the camera's
// account is frozen and served again once it is paid, NationCam staff are
// served throughout, and a public camera of the same frozen account is not
// affected on any route.

// freezeFixture: account 20 owns public camera 1 and private camera 5;
// account 21 owns private camera 6 and is never frozen. "member" belongs to
// both. The same handlers router.go wires.
type freezeFixture struct {
	t     *testing.T
	r     *chi.Mux
	store fakeHLSStore
	clock *time.Time
}

const freezeAccount, otherAccount = 20, 21

var freezeStart = time.Unix(1_800_000_000, 0)

func newFreezeFixture(t *testing.T) *freezeFixture {
	t.Helper()
	clock := withHLSClock(t, freezeStart)
	// The proxy's 10 s source memo runs on the same clock here, so a test
	// can step past it.
	prev := hlsSrcClock
	hlsSrcClock = func() time.Time { return *clock }
	t.Cleanup(func() { hlsSrcClock = prev })

	var still bytes.Buffer
	if err := jpeg.Encode(&still, image.NewRGBA(image.Rect(0, 0, 640, 360)), nil); err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path := r.URL.Path; {
		case strings.HasSuffix(path, ".jpg"):
			_, _ = w.Write(still.Bytes())
		case path == "/memfs/pub.m3u8" || path == "/memfs/priv.m3u8" || path == "/memfs/other.m3u8":
			_, _ = w.Write([]byte(testMaster))
		case path == "/memfs/cam_0.m3u8":
			_, _ = w.Write([]byte(testVariant))
		case path == "/memfs/seg1.ts":
			_, _ = w.Write([]byte("TSDATA"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(up.Close)

	accounts := map[int32]int32{1: freezeAccount, 5: freezeAccount, 6: otherAccount}
	snapshots := &archive.Store{Dir: t.TempDir()}
	day := time.Date(2026, 9, 25, 12, 15, 0, 0, archive.Location)
	for id, account := range accounts {
		if _, err := snapshots.Write(archive.Key{VideoID: id, AccountID: account}, day, still.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	store := fakeHLSStore{
		srcs:      map[int32]string{1: up.URL + "/memfs/pub.m3u8"},
		private:   map[int32]string{5: up.URL + "/memfs/priv.m3u8", 6: up.URL + "/memfs/other.m3u8"},
		members:   map[int32][]string{1: {"member"}, 5: {"member"}, 6: {"member"}},
		accounts:  accounts,
		stillSrcs: map[int32]string{},
		billing: map[int32]*billing.Columns{
			freezeAccount: {Status: plans.StatusActive},
			otherAccount:  {Status: plans.StatusActive},
		},
	}
	manifest, segment, poster := newHLSHandlers(store, nil, up.Client())
	r := chi.NewRouter()
	r.Get("/hls/{video_id}/index.m3u8", manifest)
	r.Get("/hls/{video_id}/poster.jpg", poster)
	r.Get("/hls/{video_id}/{segment}", segment)
	r.Get("/videos/{id}/stream-token", newHLSStreamToken(store))
	r.Get("/snapshots/*", ServeSnapshots(snapshots, func(_ context.Context, id int32) (bool, int32, error) {
		_, private := store.private[id]
		return private, store.accounts[id], nil
	}).ServeHTTP)
	mountPrivateRoutes(r, store, newTestCache(t), snapshots, up.Client())
	return &freezeFixture{t: t, r: r, store: store, clock: clock}
}

// set changes the frozen account's billing and steps past the proxy's source
// memo, as ten seconds of real time would.
func (f *freezeFixture) set(c billing.Columns) {
	*f.store.billing[freezeAccount] = c
	*f.clock = f.clock.Add(hlsSrcTTL + time.Second)
}

func (f *freezeFixture) get(ctx context.Context, target string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.r.ServeHTTP(rec, req)
	return rec
}

const freezeReferer = "https://nationcam.com/dashboard"

// token asks stream-token for a camera as ctx and returns the response.
func (f *freezeFixture) token(ctx context.Context, id string) (int, hlsStreamTokenResponse, string) {
	rec := f.get(ctx, "/videos/"+id+"/stream-token", nil)
	var got hlsStreamTokenResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	return rec.Code, got, rec.Body.String()
}

// play fetches the manifest, a variant playlist and a segment with a player
// token, and the manifest and its first signed URI with the signed URL, and
// returns every status.
func (f *freezeFixture) play(id string, tok hlsStreamTokenResponse) []int {
	var codes []int
	hdr := map[string]string{"Referer": freezeReferer, hlsTokenHeader: tok.Token}
	for _, file := range []string{"index.m3u8", "cam_0.m3u8", "seg1.ts"} {
		codes = append(codes, f.get(context.Background(), "/hls/"+id+"/"+file, hdr).Code)
	}
	rec := f.get(context.Background(), strings.Replace(tok.SignedManifestURL, "/api", "", 1), nil)
	codes = append(codes, rec.Code)
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if strings.HasPrefix(line, "/api/hls/"+id+"/cam_0.m3u8?") {
			codes = append(codes, f.get(context.Background(), strings.Replace(line, "/api", "", 1), nil).Code)
		}
	}
	return codes
}

func all(codes []int, want int) bool {
	for _, c := range codes {
		if c != want {
			return false
		}
	}
	return len(codes) > 0
}

var (
	member = func() context.Context { return as("member", "") }
	staff  = func() context.Context { return as("support", "admin") }
)

// The ways an account's private service is off. Each is a state the member
// must be refused in; "grace over" has no job and no row change behind it.
func frozenStates() map[string]billing.Columns {
	past := pgtype.Timestamptz{Time: freezeStart.Add(-time.Hour), Valid: true}
	return map[string]billing.Columns{
		"frozen":               {Status: plans.StatusFrozen},
		"past due, grace over": {Status: plans.StatusPastDue, GraceEndsAt: past},
		"ended":                {Status: plans.StatusEnded},
		"unpaid":               {Status: plans.StatusUnpaid},
		"staff freeze":         {Status: plans.StatusActive, Override: pgtype.Text{String: plans.OverrideFrozen, Valid: true}},
	}
}

// The ways it is on again.
func servedStates() map[string]billing.Columns {
	later := pgtype.Timestamptz{Time: freezeStart.Add(24 * time.Hour), Valid: true}
	return map[string]billing.Columns{
		"paid":                 {Status: plans.StatusActive},
		"exempt":               {Status: plans.StatusExempt},
		"past due, in grace":   {Status: plans.StatusPastDue, GraceEndsAt: later},
		"frozen, held active":  {Status: plans.StatusFrozen, Override: pgtype.Text{String: plans.OverrideActive, Valid: true}},
		"a status not known":   {Status: "suspended"},
		"no status (old rows)": {},
	}
}

// GET /videos/{id}/stream-token.
func TestFreezeStreamToken(t *testing.T) {
	for name, state := range frozenStates() {
		f := newFreezeFixture(t)
		if code, _, _ := f.token(member(), "5"); code != http.StatusOK {
			t.Fatalf("%s: before the freeze: %d", name, code)
		}
		f.set(state)
		code, _, body := f.token(member(), "5")
		if code != http.StatusForbidden || !strings.Contains(body, billing.FrozenViewing) {
			t.Errorf("%s: member: %d %s, want 403 with the reason", name, code, body)
		}
		if strings.Contains(body, "memfs") || strings.Contains(body, "token\"") {
			t.Errorf("%s: the refusal carries a token or the source: %s", name, body)
		}
		// Staff still get one, and it is not a member's private-scope token.
		code, tok, body := f.token(staff(), "5")
		if code != http.StatusOK {
			t.Fatalf("%s: staff: %d %s", name, code, body)
		}
		if _, err := currentHLSSigner().verifyPlayerTokenScoped(5, tok.Token, *f.clock); err == nil {
			t.Errorf("%s: staff were given a member-scope token for a frozen camera", name)
		}
		if private, isStaff, err := currentHLSSigner().verifyPlayerTokenAnyScope(5, tok.Token, *f.clock); err != nil || !private || !isStaff {
			t.Errorf("%s: staff token: private=%v staff=%v err=%v", name, private, isStaff, err)
		}
		// A stranger still cannot tell the camera exists; anonymous is 401.
		if code, _, _ := f.token(as("stranger", ""), "5"); code != http.StatusNotFound {
			t.Errorf("%s: stranger: %d, want 404", name, code)
		}
		if code, _, _ := f.token(context.Background(), "5"); code != http.StatusUnauthorized {
			t.Errorf("%s: anonymous: %d, want 401", name, code)
		}
		// The account's public camera, and another account's private one.
		if code, _, _ := f.token(context.Background(), "1"); code != http.StatusOK {
			t.Errorf("%s: public camera of the frozen account: %d", name, code)
		}
		if code, _, _ := f.token(member(), "6"); code != http.StatusOK {
			t.Errorf("%s: another account's private camera: %d", name, code)
		}
	}
	for name, state := range servedStates() {
		f := newFreezeFixture(t)
		f.set(billing.Columns{Status: plans.StatusFrozen})
		f.set(state) // reactivated
		code, tok, body := f.token(member(), "5")
		if code != http.StatusOK {
			t.Fatalf("%s: member after reactivation: %d %s", name, code, body)
		}
		if _, err := currentHLSSigner().verifyPlayerTokenScoped(5, tok.Token, *f.clock); err != nil {
			t.Errorf("%s: not an ordinary private token: %v", name, err)
		}
		// Staff get the ordinary private token again too.
		_, tok, _ = f.token(staff(), "5")
		if _, isStaff, err := currentHLSSigner().verifyPlayerTokenAnyScope(5, tok.Token, *f.clock); err != nil || isStaff {
			t.Errorf("%s: staff token on a served account: staff=%v err=%v", name, isStaff, err)
		}
	}
}

// GET /hls/{id}/index.m3u8 and /hls/{id}/{segment}: a token or signed URL
// issued before the freeze stops playing, through the source memo.
func TestFreezeHLSProxy(t *testing.T) {
	for name, state := range frozenStates() {
		f := newFreezeFixture(t)
		_, memberTok, _ := f.token(member(), "5")
		_, staffBefore, _ := f.token(staff(), "5")
		_, pubTok, _ := f.token(context.Background(), "1")
		_, otherTok, _ := f.token(member(), "6")
		if codes := f.play("5", memberTok); !all(codes, http.StatusOK) || len(codes) != 5 {
			t.Fatalf("%s: before the freeze: %v", name, codes)
		}

		// The row is memoized for 10 s: inside that window the stream still
		// plays, after it nothing does.
		*f.store.billing[freezeAccount] = state
		*f.clock = f.clock.Add(hlsSrcTTL - time.Second)
		if codes := f.play("5", memberTok); !all(codes, http.StatusOK) {
			t.Errorf("%s: inside the memo window: %v (the memo is how the proxy avoids a query per segment)", name, codes)
		}
		*f.clock = f.clock.Add(2 * time.Second)
		if codes := f.play("5", memberTok); !all(codes[:4], http.StatusNotFound) {
			t.Errorf("%s: member's token after the freeze: %v, want 404s", name, codes)
		}
		// A private-scope token staff got before the freeze is a member's
		// token like any other: dead too. One issued now plays.
		if codes := f.play("5", staffBefore); !all(codes[:4], http.StatusNotFound) {
			t.Errorf("%s: a pre-freeze private token: %v", name, codes)
		}
		code, staffTok, _ := f.token(staff(), "5")
		if codes := f.play("5", staffTok); code != http.StatusOK || !all(codes, http.StatusOK) || len(codes) != 5 {
			t.Errorf("%s: staff after the freeze: %d %v", name, code, codes)
		}
		// The staff scope is bound to its camera like any signature.
		if rec := f.get(context.Background(), "/hls/6/index.m3u8", map[string]string{"Referer": freezeReferer, hlsTokenHeader: staffTok.Token}); rec.Code != http.StatusForbidden {
			t.Errorf("%s: staff token on another camera: %d", name, rec.Code)
		}
		// Public camera of the frozen account, and the other account.
		if codes := f.play("1", pubTok); !all(codes, http.StatusOK) || len(codes) != 5 {
			t.Errorf("%s: public camera of the frozen account: %v", name, codes)
		}
		if codes := f.play("6", otherTok); !all(codes, http.StatusOK) {
			t.Errorf("%s: another account's private camera: %v", name, codes)
		}

		// Reactivated: the same member token (still inside its 5 minutes)
		// plays again.
		f.set(billing.Columns{Status: plans.StatusActive})
		if codes := f.play("5", memberTok); !all(codes, http.StatusOK) {
			t.Errorf("%s: member after reactivation: %v", name, codes)
		}
		if codes := f.play("5", staffTok); !all(codes, http.StatusOK) {
			t.Errorf("%s: staff token after reactivation: %v", name, codes)
		}
	}
}

// Grace running out freezes playback with no row change and no job: the
// clock is read on every request, not when the row was memoized.
func TestFreezeHLSProxyWhenGraceRunsOut(t *testing.T) {
	f := newFreezeFixture(t)
	grace := freezeStart.Add(time.Minute)
	f.set(billing.Columns{Status: plans.StatusPastDue, GraceEndsAt: pgtype.Timestamptz{Time: grace, Valid: true}})
	_, tok, _ := f.token(member(), "5")
	if codes := f.play("5", tok); !all(codes, http.StatusOK) {
		t.Fatalf("within grace: %v", codes)
	}
	// Two seconds later the grace is over; the memoized row is still fresh.
	*f.clock = grace.Add(time.Second)
	hlsSrcClock = func() time.Time { return freezeStart.Add(hlsSrcTTL + 2*time.Second) }
	if codes := f.play("5", tok); !all(codes[:4], http.StatusNotFound) {
		t.Errorf("after grace, memo still fresh: %v, want 404s", codes)
	}
	if code, _, _ := f.token(member(), "5"); code != http.StatusForbidden {
		t.Errorf("token after grace: %d", code)
	}
}

// The staff scope cannot be forged from, or mistaken for, the others.
func TestFreezeStaffScope(t *testing.T) {
	f := newFreezeFixture(t)
	s := currentHLSSigner()
	exp := f.clock.Add(hlsTokenTTL).Unix()
	staffTok := s.playerTokenIn(5, exp, hlsStaffScope)
	if _, err := s.verifyPlayerTokenScoped(5, staffTok, *f.clock); err == nil {
		t.Error("a staff token verified as a member token")
	}
	if s.verifyPlayerToken(5, staffTok, *f.clock) == nil {
		t.Error("a staff token verified as a public token")
	}
	// A staff signature never plays a public camera (staff implies private).
	if rec := f.get(context.Background(), "/hls/1/index.m3u8", map[string]string{"Referer": freezeReferer, hlsTokenHeader: s.playerTokenIn(1, exp, hlsStaffScope)}); rec.Code != http.StatusNotFound {
		t.Errorf("staff token on a public camera: %d, want 404", rec.Code)
	}
	// It is held to the private lifetime, and needs the Referer like any token.
	long := s.signedURLIn(5, "index.m3u8", f.clock.Add(hlsRedirectTTL).Unix(), hlsStaffScope)
	if rec := f.get(context.Background(), strings.Replace(long, "/api", "", 1), nil); rec.Code != http.StatusForbidden {
		t.Errorf("12 h staff URL: %d, want 403", rec.Code)
	}
	if rec := f.get(context.Background(), "/hls/5/index.m3u8", map[string]string{hlsTokenHeader: staffTok}); rec.Code != http.StatusForbidden {
		t.Errorf("staff token with no Referer: %d, want 403", rec.Code)
	}
	// A manifest fetched on a staff signed URL signs its URIs in the staff
	// scope, so they keep playing on the frozen camera.
	f.set(billing.Columns{Status: plans.StatusFrozen})
	u := s.signedURLIn(5, "index.m3u8", f.clock.Add(hlsNativeTTL).Unix(), hlsStaffScope)
	rec := f.get(context.Background(), strings.Replace(u, "/api", "", 1), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("staff signed manifest: %d", rec.Code)
	}
	played := false
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if strings.HasPrefix(line, "/api/hls/5/cam_0.m3u8?") {
			played = f.get(context.Background(), strings.Replace(line, "/api", "", 1), nil).Code == http.StatusOK
		}
	}
	if !played {
		t.Errorf("the staff manifest's variant did not play: %s", rec.Body.String())
	}
}

// The four bearer routes under /private/videos/{id}.
var privateMediaRoutes = []string{
	"/snapshot.jpg",
	"/snapshot.jpg?w=320",
	"/frames?day=2026-09-25",
	"/frames/days",
	"/frames/2026-09-25/1215.jpg",
	"/frames/2026-09-25/1215.jpg?w=320",
}

func TestFreezePrivateRoutes(t *testing.T) {
	for name, state := range frozenStates() {
		f := newFreezeFixture(t)
		for _, route := range privateMediaRoutes {
			at := name + ": " + route
			if rec := f.get(member(), "/private/videos/5"+route, nil); rec.Code != http.StatusOK {
				t.Fatalf("%s: before the freeze: %d %s", at, rec.Code, rec.Body.String())
			}
		}
		f.set(state)
		for _, route := range privateMediaRoutes {
			at := name + ": " + route
			rec := f.get(member(), "/private/videos/5"+route, nil)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), billing.FrozenViewing) {
				t.Errorf("%s: member: %d %s, want 403 with the reason", at, rec.Code, rec.Body.String())
			}
			if strings.HasPrefix(rec.Header().Get("Content-Type"), "image/") {
				t.Errorf("%s: an image was served", at)
			}
			if rec := f.get(staff(), "/private/videos/5"+route, nil); rec.Code != http.StatusOK {
				t.Errorf("%s: staff: %d", at, rec.Code)
			}
			if rec := f.get(as("stranger", ""), "/private/videos/5"+route, nil); rec.Code != http.StatusNotFound {
				t.Errorf("%s: stranger: %d, want 404", at, rec.Code)
			}
			// The frozen account's public camera through the same routes,
			// and another account's private camera.
			if rec := f.get(member(), "/private/videos/1"+route, nil); rec.Code != http.StatusOK {
				t.Errorf("%s: public camera of the frozen account: %d", at, rec.Code)
			}
			if rec := f.get(member(), "/private/videos/6"+route, nil); rec.Code != http.StatusOK {
				t.Errorf("%s: another account's private camera: %d", at, rec.Code)
			}
		}
		f.set(billing.Columns{Status: plans.StatusActive})
		for _, route := range privateMediaRoutes {
			if rec := f.get(member(), "/private/videos/5"+route, nil); rec.Code != http.StatusOK {
				t.Errorf("%s: %s after reactivation: %d", name, route, rec.Code)
			}
		}
	}
	for name, state := range servedStates() {
		f := newFreezeFixture(t)
		f.set(state)
		for _, route := range privateMediaRoutes {
			if rec := f.get(member(), "/private/videos/5"+route, nil); rec.Code != http.StatusOK {
				t.Errorf("%s: %s: %d", name, route, rec.Code)
			}
		}
	}
}

// A frozen private still is never answered from the Redis copy a member
// fetched before the freeze.
func TestFreezePrivateStillIgnoresItsCache(t *testing.T) {
	f := newFreezeFixture(t)
	if rec := f.get(member(), "/private/videos/5/snapshot.jpg", nil); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	f.set(billing.Columns{Status: plans.StatusFrozen})
	if rec := f.get(member(), "/private/videos/5/snapshot.jpg", nil); rec.Code != http.StatusForbidden {
		t.Errorf("cached still after the freeze: %d, want 403", rec.Code)
	}
}

// The freeze sits in front of a still that comes from still_src (a camera on
// an outside stream) exactly as it sits in front of the streaming server's:
// the member of a frozen account is refused the private still and nothing is
// fetched from the publisher for them, staff are served, and the account's
// public camera keeps its public poster.
func TestFreezeStillSource(t *testing.T) {
	for name, state := range frozenStates() {
		f := newFreezeFixture(t)
		up := strings.TrimSuffix(f.store.srcs[1], "/memfs/pub.m3u8")
		var fetched []string
		prev := externalStillClient
		externalStillClient = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			fetched = append(fetched, r.URL.Path)
			return http.DefaultTransport.RoundTrip(r)
		})}
		t.Cleanup(func() { externalStillClient = prev })
		// Neither camera is on the streaming server: their stills can only
		// come from still_src.
		f.store.srcs[1], f.store.stillSrcs[1] = "https://elsewhere.example/pub.m3u8", up+"/dot/pub.jpg"
		f.store.private[5], f.store.stillSrcs[5] = "https://elsewhere.example/priv.m3u8", up+"/dot/priv.jpg"
		*f.clock = f.clock.Add(hlsSrcTTL + time.Second)

		f.set(state)
		for _, target := range []string{"/private/videos/5/snapshot.jpg", "/private/videos/5/snapshot.jpg?w=320"} {
			rec := f.get(member(), target, nil)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), billing.FrozenViewing) {
				t.Errorf("%s: member %s: %d %s, want 403 with the reason", name, target, rec.Code, rec.Body.String())
			}
		}
		if len(fetched) != 0 {
			t.Errorf("%s: the still source was fetched for a refused member: %v", name, fetched)
		}
		if rec := f.get(context.Background(), "/hls/5/poster.jpg", nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s: public poster of the private camera: %d, want 404", name, rec.Code)
		}
		if len(fetched) != 0 {
			t.Errorf("%s: the private camera's still source was fetched for its public poster: %v", name, fetched)
		}
		rec := f.get(staff(), "/private/videos/5/snapshot.jpg", nil)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
			t.Errorf("%s: staff: %d %s", name, rec.Code, rec.Body.String())
		}
		if len(fetched) != 1 || fetched[0] != "/dot/priv.jpg" {
			t.Errorf("%s: staff's still came from %v, want the still source", name, fetched)
		}
		// Staff's fetch filled the private cache: the member is still refused.
		if rec := f.get(member(), "/private/videos/5/snapshot.jpg", nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s: member after staff filled the cache: %d, want 403", name, rec.Code)
		}
		// The account's public camera: poster and member still both served.
		if rec := f.get(context.Background(), "/hls/1/poster.jpg", nil); rec.Code != http.StatusOK {
			t.Errorf("%s: public camera's poster: %d %s", name, rec.Code, rec.Body.String())
		}
		if rec := f.get(member(), "/private/videos/1/snapshot.jpg", nil); rec.Code != http.StatusOK {
			t.Errorf("%s: public camera's still for its member: %d", name, rec.Code)
		}

		// Paid again: the member's still is back.
		f.set(billing.Columns{Status: plans.StatusActive})
		if rec := f.get(member(), "/private/videos/5/snapshot.jpg", nil); rec.Code != http.StatusOK {
			t.Errorf("%s: member after reactivation: %d", name, rec.Code)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Every public route is the same for a frozen account's public camera, and
// stays closed for its private one.
func TestFreezeLeavesPublicRoutesAlone(t *testing.T) {
	public := []string{
		"/hls/1/poster.jpg",
		"/snapshots/1/2026-09-25/1215.jpg",
		"/snapshots/1/2026-09-25/1215.jpg?w=320",
		"/videos/1/stream-token",
	}
	closed := []string{"/hls/5/poster.jpg", "/snapshots/5/2026-09-25/1215.jpg"}
	check := func(name string, f *freezeFixture) map[string]string {
		bodies := map[string]string{}
		for _, target := range public {
			rec := f.get(context.Background(), target, nil)
			if rec.Code != http.StatusOK {
				t.Errorf("%s: %s: %d", name, target, rec.Code)
			}
			if !strings.Contains(target, "stream-token") { // a token carries its expiry
				bodies[target] = rec.Body.String()
			}
		}
		for _, target := range closed {
			if rec := f.get(context.Background(), target, nil); rec.Code != http.StatusNotFound {
				t.Errorf("%s: %s: %d, want 404", name, target, rec.Code)
			}
		}
		return bodies
	}
	f := newFreezeFixture(t)
	before := check("before", f)
	for name, state := range frozenStates() {
		f.set(state)
		for target, body := range check(name, f) {
			if body != before[target] {
				t.Errorf("%s: %s changed with the account's billing", name, target)
			}
		}
	}
}

// A camera with no account is never frozen, whatever columns come with it.
func TestFreezeNeverAppliesWithoutAnAccount(t *testing.T) {
	now := time.Now()
	for _, status := range []string{"", plans.StatusFrozen, plans.StatusEnded, plans.StatusUnpaid} {
		src := db.GetPlayableVideoSourceRow{Private: true, BillingStatus: status}
		if !playableService(src, now).PrivateOn {
			t.Errorf("no account, status %q: private service off", status)
		}
		if !archiveOwnerService(db.GetVideoArchiveOwnerRow{Private: true, BillingStatus: status}, now).PrivateOn {
			t.Errorf("no account, status %q: archive refused", status)
		}
	}
	// The existing private fixture has no accounts at all: its private
	// camera plays for its member exactly as before billing.
	f := newPrivateFixture(t)
	if rec := f.do(as("member", ""), "/videos/5/stream-token", nil); rec.Code != http.StatusOK {
		t.Errorf("token: %d", rec.Code)
	}
	if rec := f.do(as("member", ""), "/private/videos/5/snapshot.jpg", nil); rec.Code != http.StatusOK {
		t.Errorf("still: %d", rec.Code)
	}
}

// Writes on the unversioned /me routes while the account is frozen: no new
// location or camera, no resuming a private camera; pausing, deleting and
// everything else still work.
func TestFreezeOwnerWrites(t *testing.T) {
	h := newOwnerHarness(t, true)
	sub := h.store.addSub("alice", statusApproved, 1)
	pub := h.store.addVid("alice", statusPaused, sub, "")
	priv := h.store.addVid("alice", statusPaused, sub, "")
	running := h.store.addVid("alice", statusActive, sub, "")
	h.store.mu.Lock()
	v := h.store.vids[priv]
	v.Visibility = visibilityPrivate
	h.store.vids[priv] = v
	account := *h.store.vids[priv].AccountID
	h.store.mu.Unlock()
	alice := as("alice", "")
	freeze := func(row db.GetAccountPlanRow) {
		h.store.mu.Lock()
		h.store.billing[account] = row
		h.store.mu.Unlock()
	}
	path := func(id int32, action string) string { return "/me/videos/" + itoa(id) + "/" + action }

	freeze(db.GetAccountPlanRow{BillingStatus: plans.StatusFrozen})
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"new location":   h.do(alice, http.MethodPost, "/me/sublocations", `{"name":"Site","state_id":1}`),
		"new camera":     h.do(alice, http.MethodPost, "/me/videos", `{"title":"Cam","rtsp_url":"rtsp://203.0.113.9/live","sublocation_id":`+itoa(sub)+`}`),
		"resume private": h.do(alice, http.MethodPost, path(priv, "resume"), ""),
	} {
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), billing.FrozenWrites) {
			t.Errorf("%s while frozen: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	// Still allowed: resume a public camera, pause, delete.
	if rec := h.do(alice, http.MethodPost, path(pub, "resume"), ""); rec.Code != http.StatusOK {
		t.Errorf("resume public while frozen: %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(alice, http.MethodPost, path(running, "pause"), ""); rec.Code != http.StatusOK {
		t.Errorf("pause while frozen: %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(alice, http.MethodDelete, "/me/videos/"+itoa(running), ""); rec.Code != http.StatusNoContent {
		t.Errorf("delete while frozen: %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(alice, http.MethodGet, "/me/videos", ""); rec.Code != http.StatusOK {
		t.Errorf("list while frozen: %d", rec.Code)
	}

	// Paid again.
	freeze(db.GetAccountPlanRow{BillingStatus: plans.StatusActive})
	if rec := h.do(alice, http.MethodPost, path(priv, "resume"), ""); rec.Code != http.StatusOK {
		t.Errorf("resume private after reactivation: %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(alice, http.MethodPost, "/me/sublocations", `{"name":"Site","state_id":1}`); rec.Code != http.StatusCreated {
		t.Errorf("new location after reactivation: %d %s", rec.Code, rec.Body.String())
	}
}

func itoa(n int32) string { return strconv.Itoa(int(n)) }
