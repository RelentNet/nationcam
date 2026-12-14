package apiv1

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
)

// fakeStore is the Store in memory, with the same rules as the SQL.
type fakeStore struct {
	mu        sync.Mutex
	members   map[int32]map[string]string // account -> user -> role
	apiAccess map[int32]bool              // only accounts that exist
	tokens    []*fakeToken
	touched   int

	cameras []db.ListCamerasV1Row
	picks   map[string][]int32 // a viewer listed here is restricted to these cameras
	streams map[string]string  // stream id -> state the streaming server reports
	probes  int

	locations map[int32]db.GetSublocationForOwnerRow
	fs        *fakeStreams
	changes   int      // CatalogChanged calls
	failNext  error    // returned by the next camera insert
	createdBy []string // "owner|created_by" of each camera insert

	locs     []db.ListLocationsV1Row
	locOwner map[int32]string // who each location insert was recorded against

	invites []*db.AccountInvite

	personal    map[int32]bool                 // accounts that are someone's personal account
	names       map[int32]string               // accounts renamed or created by staff
	plans       map[int32]db.GetAccountPlanRow // accounts given a plan, an override or an end date
	staffStates []db.ListStatesStaffV1Row
	// Billing (billing_test.go): accounts whose billing a test set (absent =
	// exempt, as every account was before billing), and the ledger.
	billing map[int32]*db.GetAccountBillingRow
	ledger  []db.BillingEvent
	// eventLookups counts BillingEventSeen calls: the first database read a
	// payment event causes (payments_test.go).
	eventLookups int
	stopped      map[int32]pgtype.Timestamptz // videos.billing_stopped_at, by camera
	made         map[int32]madeAccount        // company accounts customers made (selfserve_test.go)
	clock        func() time.Time             // when "now" is for rows the fake stamps; nil is time.Now

	// Review blocks and locks (review_seats_fakes_test.go).
	blocks    map[string]db.AccountReviewBlock // "account|kind|key"
	userLocks []string                         // LockUser calls, in order
	// onCount runs when a limit is counted (accounts made by a person,
	// cameras of an account), outside the store's mutex: a race test parks
	// every caller there until all of them have counted.
	onCount func()

	// Site conditions (siteconditions_test.go): what the recorder stored.
	obs           []db.ListLatestSiteObservationsRow
	siteAlerts    []fakeSiteAlert
	alertsChecked map[int32]time.Time // site_weather_meta.alerts_checked_at
	planLookups   int                 // GetAccountPlan calls
	// Conditions on frames (frame_conditions_test.go): the recorder's rows,
	// and how often each of the reads was made.
	stays      []db.CameraPlacement
	samples    []db.ListSiteObservationsBetweenRow
	alertSpans []db.ListSiteAlertsBetweenRow
	condReads  map[string]int
	// History and days (sitehistory_test.go).
	history   []db.ListSiteObservationsPageRow
	siteDays  []db.SiteDay
	siteZones map[int32]string
	dayRules  map[int32]json.RawMessage
	obsReads  int // ListSiteObservationsPage calls

	cat fakeCatalogue // the public catalogue: catalogue_test.go
	con fakeContent   // content admin: content_test.go

	hooks      []*fakeHook
	hookSeq    int32
	deliveries []fakeDelivery
}

type fakeToken struct {
	db.ListAPITokensRow
	hash string
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		members: map[int32]map[string]string{
			1: {"alice": "admin", "victor": "viewer"},
			2: {"bob": "admin"},
		},
		apiAccess: map[int32]bool{1: true, 2: false},
	}
}

func (f *fakeStore) GetAccountMember(_ context.Context, arg db.GetAccountMemberParams) (db.AccountMember, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	role, ok := f.members[arg.AccountID][arg.UserID]
	if !ok {
		return db.AccountMember{}, pgx.ErrNoRows
	}
	_, restricted := f.picks[arg.UserID]
	return db.AccountMember{AccountID: arg.AccountID, UserID: arg.UserID, Role: role, AllCameras: !restricted}, nil
}

func (f *fakeStore) GetAccountAPIAccess(_ context.Context, id int32) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	on, ok := f.apiAccess[id]
	if !ok {
		return false, pgx.ErrNoRows
	}
	return on, nil
}

func (f *fakeStore) SetAccountAPIAccess(_ context.Context, arg db.SetAccountAPIAccessParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[arg.AccountID]; !ok {
		return 0, nil
	}
	f.apiAccess[arg.AccountID] = arg.ApiAccess
	return 1, nil
}

func (f *fakeStore) live(t *fakeToken) bool {
	return !t.RevokedAt.Valid && (!t.ExpiresAt.Valid || t.ExpiresAt.Time.After(time.Now()))
}

func (f *fakeStore) CreateAPIToken(_ context.Context, arg db.CreateAPITokenParams) (db.CreateAPITokenRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fakeToken{hash: arg.TokenHash}
	t.TokenID, t.AccountID, t.Name, t.Hint = int32(len(f.tokens)+1), arg.AccountID, arg.Name, arg.Hint
	t.Scopes, t.CreatedBy, t.CreatedAt, t.ExpiresAt = arg.Scopes, arg.CreatedBy, time.Now(), arg.ExpiresAt
	f.tokens = append(f.tokens, t)
	return db.CreateAPITokenRow{TokenID: t.TokenID, CreatedAt: t.CreatedAt}, nil
}

func (f *fakeStore) ListAPITokens(_ context.Context, id int32) ([]db.ListAPITokensRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.ListAPITokensRow
	for i := len(f.tokens) - 1; i >= 0; i-- {
		if f.tokens[i].AccountID == id {
			out = append(out, f.tokens[i].ListAPITokensRow)
		}
	}
	return out, nil
}

func (f *fakeStore) CountLiveAPITokens(_ context.Context, id int32) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int32
	for _, t := range f.tokens {
		if t.AccountID == id && f.live(t) {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) RevokeAPIToken(_ context.Context, arg db.RevokeAPITokenParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range f.tokens {
		if t.AccountID == arg.AccountID && t.TokenID == arg.TokenID && !t.RevokedAt.Valid {
			t.RevokedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
			return 1, nil
		}
	}
	return 0, nil
}

func (f *fakeStore) GetLiveAPITokenByHash(_ context.Context, hash string) (db.GetLiveAPITokenByHashRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range f.tokens {
		if t.hash == hash && f.live(t) && f.apiAccess[t.AccountID] {
			return db.GetLiveAPITokenByHashRow{TokenID: t.TokenID, AccountID: t.AccountID, Scopes: t.Scopes, LastUsedAt: t.LastUsedAt}, nil
		}
	}
	return db.GetLiveAPITokenByHashRow{}, pgx.ErrNoRows
}

func (f *fakeStore) TouchAPIToken(_ context.Context, id int32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.touched++
	for _, t := range f.tokens {
		if t.TokenID == id {
			t.LastUsedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
		}
	}
	return nil
}

func call(t *testing.T, h http.Handler, method, path string, headers map[string]string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// callRaw is call with the body given as JSON text, for bodies where null
// and absent must be told apart.
func callRaw(t *testing.T, h http.Handler, method, path string, headers map[string]string, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func as(user string) map[string]string { return map[string]string{"X-Test-User": user} }
func staff() map[string]string {
	return map[string]string{"X-Test-User": "staff", "X-Test-Scopes": "admin"}
}
func bearer(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }

type createdToken struct {
	ID     int32    `json:"id"`
	Token  string   `json:"token"`
	Hint   string   `json:"hint"`
	Scopes []string `json:"scopes"`
	Status string   `json:"status"`
}

func mustCreate(t *testing.T, h http.Handler, scopes ...string) createdToken {
	t.Helper()
	rec := call(t, h, http.MethodPost, "/v1/accounts/1/tokens", as("alice"), map[string]any{"name": "CI", "scopes": scopes})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var c createdToken
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTokenLifecycle(t *testing.T) {
	h, _, store := testRouterWithStore(t)

	c := mustCreate(t, h, "read:tokens", "read:cameras", "read:cameras")
	if !strings.HasPrefix(c.Token, mw.APITokenPrefix) || len(c.Token) != len(mw.APITokenPrefix)+43 {
		t.Fatalf("token = %q", c.Token)
	}
	if c.Hint != c.Token[:12] || c.Status != "active" || len(c.Scopes) != 2 {
		t.Fatalf("created = %+v", c)
	}
	// Only the hash is stored.
	if store.tokens[0].hash == c.Token || store.tokens[0].hash != hashToken(c.Token) {
		t.Fatal("the token was not stored as a hash")
	}

	// The token works, and says what it is.
	rec := call(t, h, http.MethodGet, "/v1/credential", bearer(c.Token), nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"kind":"token"`) || !strings.Contains(rec.Body.String(), `"account_id":1`) {
		t.Fatalf("credential with token: %d %s", rec.Code, rec.Body.String())
	}
	// Use is recorded once, not on every call.
	call(t, h, http.MethodGet, "/v1/credential", bearer(c.Token), nil)
	if store.touched != 1 {
		t.Fatalf("touched %d times, want 1", store.touched)
	}

	// It can list its own account's tokens, never with the secret.
	rec = call(t, h, http.MethodGet, "/v1/accounts/1/tokens", bearer(c.Token), nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), c.Token) || strings.Contains(rec.Body.String(), store.tokens[0].hash) {
		t.Fatalf("list with token: %d %s", rec.Code, rec.Body.String())
	}
	// Not another account's.
	if rec = call(t, h, http.MethodGet, "/v1/accounts/2/tokens", bearer(c.Token), nil); rec.Code != http.StatusNotFound {
		t.Fatalf("other account with token: %d", rec.Code)
	}
	// A token cannot create or revoke tokens, or pass admin.
	if rec = call(t, h, http.MethodPost, "/v1/accounts/1/tokens", bearer(c.Token), map[string]any{"name": "x", "scopes": []string{"read:cameras"}}); rec.Code != http.StatusForbidden {
		t.Fatalf("create with token: %d %s", rec.Code, rec.Body.String())
	}
	if rec = call(t, h, http.MethodDelete, "/v1/accounts/1/tokens/1", bearer(c.Token), nil); rec.Code != http.StatusForbidden {
		t.Fatalf("revoke with token: %d", rec.Code)
	}
	if rec = call(t, h, http.MethodPut, "/v1/accounts/1/api-access", bearer(c.Token), map[string]any{"enabled": true}); rec.Code != http.StatusForbidden {
		t.Fatalf("api-access with token: %d", rec.Code)
	}

	// Turning API access off stops the token; turning it on restores it.
	if rec = call(t, h, http.MethodPut, "/v1/accounts/1/api-access", staff(), map[string]any{"enabled": false}); rec.Code != http.StatusOK {
		t.Fatalf("staff off: %d %s", rec.Code, rec.Body.String())
	}
	if rec = call(t, h, http.MethodGet, "/v1/credential", bearer(c.Token), nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("token after access off: %d", rec.Code)
	}
	call(t, h, http.MethodPut, "/v1/accounts/1/api-access", staff(), map[string]any{"enabled": true})
	if rec = call(t, h, http.MethodGet, "/v1/credential", bearer(c.Token), nil); rec.Code != http.StatusOK {
		t.Fatalf("token after access back on: %d", rec.Code)
	}

	// Revoked: stops at once, stays listed, cannot be revoked twice.
	if rec = call(t, h, http.MethodDelete, "/v1/accounts/1/tokens/1", as("alice"), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	if rec = call(t, h, http.MethodGet, "/v1/credential", bearer(c.Token), nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d", rec.Code)
	}
	if e := decodeError(t, rec); e.Code != "unauthorized" {
		t.Fatalf("code = %q", e.Code)
	}
	rec = call(t, h, http.MethodGet, "/v1/accounts/1/tokens", as("alice"), nil)
	if !strings.Contains(rec.Body.String(), `"status":"revoked"`) {
		t.Fatalf("revoked token not listed as revoked: %s", rec.Body.String())
	}
	if rec = call(t, h, http.MethodDelete, "/v1/accounts/1/tokens/1", as("alice"), nil); rec.Code != http.StatusNotFound {
		t.Fatalf("second revoke: %d", rec.Code)
	}
}

func TestTokenScopeIsEnforced(t *testing.T) {
	h, _, _ := testRouterWithStore(t)
	c := mustCreate(t, h, "read:cameras") // no read:tokens
	rec := call(t, h, http.MethodGet, "/v1/accounts/1/tokens", bearer(c.Token), nil)
	if rec.Code != http.StatusForbidden || decodeError(t, rec).Code != "forbidden" {
		t.Fatalf("list without the scope: %d %s", rec.Code, rec.Body.String())
	}
	// A made-up token is refused, including on the unversioned-style prefix.
	if rec = call(t, h, http.MethodGet, "/v1/credential", bearer(mw.APITokenPrefix+"nope"), nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("made-up token: %d", rec.Code)
	}
}

func TestWhoMayManageTokens(t *testing.T) {
	h, _, _ := testRouterWithStore(t)
	body := map[string]any{"name": "x", "scopes": []string{"read:cameras"}}

	cases := []struct {
		name    string
		method  string
		path    string
		headers map[string]string
		body    any
		want    int
	}{
		{"no credential", http.MethodPost, "/v1/accounts/1/tokens", nil, body, http.StatusUnauthorized},
		{"viewer creates", http.MethodPost, "/v1/accounts/1/tokens", as("victor"), body, http.StatusForbidden},
		{"viewer lists", http.MethodGet, "/v1/accounts/1/tokens", as("victor"), nil, http.StatusForbidden},
		{"stranger creates", http.MethodPost, "/v1/accounts/1/tokens", as("bob"), body, http.StatusNotFound},
		{"stranger lists", http.MethodGet, "/v1/accounts/1/tokens", as("bob"), nil, http.StatusNotFound},
		{"account without API access", http.MethodPost, "/v1/accounts/2/tokens", as("bob"), body, http.StatusForbidden},
		{"staff creates for any account", http.MethodPost, "/v1/accounts/1/tokens", staff(), body, http.StatusCreated},
		{"staff, missing account", http.MethodPost, "/v1/accounts/99/tokens", staff(), body, http.StatusNotFound},
		{"account admin sets API access", http.MethodPut, "/v1/accounts/2/api-access", as("bob"), map[string]any{"enabled": true}, http.StatusForbidden},
		{"viewer reads API access", http.MethodGet, "/v1/accounts/1/api-access", as("victor"), nil, http.StatusOK},
		{"stranger reads API access", http.MethodGet, "/v1/accounts/1/api-access", as("bob"), nil, http.StatusNotFound},
		{"staff, API access on missing account", http.MethodPut, "/v1/accounts/99/api-access", staff(), map[string]any{"enabled": true}, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := call(t, h, tc.method, tc.path, tc.headers, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body.String())
			}
			if rec.Code >= 400 {
				decodeError(t, rec) // envelope with the request id
			}
		})
	}
}

func TestCreateTokenValidation(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)

	bad := []map[string]any{
		{"scopes": []string{"read:cameras"}},                                  // no name
		{"name": "   ", "scopes": []string{"read:cameras"}},                   // blank name
		{"name": strings.Repeat("n", 81), "scopes": []string{"read:cameras"}}, // long name
		{"name": "x", "scopes": []string{}},                                   // no scopes
		{"name": "x", "scopes": []string{"admin"}},                            // admin is never a token scope
		{"name": "x", "scopes": []string{"read:everything"}},                  // unknown
		{"name": "x", "scopes": []string{"read:cameras"}, "expires_at": past},
	}
	for i, b := range bad {
		rec := call(t, h, http.MethodPost, "/v1/accounts/1/tokens", as("alice"), b)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("bad[%d]: status = %d, want 422 (%s)", i, rec.Code, rec.Body.String())
		}
		if e := decodeError(t, rec); e.Code != "validation_failed" || len(e.Fields) == 0 {
			t.Fatalf("bad[%d]: error = %+v", i, e)
		}
	}
	if len(store.tokens) != 0 {
		t.Fatalf("%d tokens were created by invalid requests", len(store.tokens))
	}

	rec := call(t, h, http.MethodPost, "/v1/accounts/1/tokens", as("alice"), map[string]any{"name": "x", "scopes": []string{"read:cameras"}, "expires_at": future})
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"expires_at"`) {
		t.Fatalf("with expiry: %d %s", rec.Code, rec.Body.String())
	}

	// Not JSON.
	req := httptest.NewRequest(http.MethodPost, "/v1/accounts/1/tokens", strings.NewReader("name=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Test-User", "alice")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("form body: status = %d, want 415 (%s)", rr.Code, rr.Body.String())
	}
}

func TestTokenCap(t *testing.T) {
	h, _, _ := testRouterWithStore(t)
	for i := 0; i < maxLiveTokens; i++ {
		mustCreate(t, h, "read:cameras")
	}
	rec := call(t, h, http.MethodPost, "/v1/accounts/1/tokens", as("alice"), map[string]any{"name": "one too many", "scopes": []string{"read:cameras"}})
	if rec.Code != http.StatusConflict {
		t.Fatalf("over the cap: %d %s", rec.Code, rec.Body.String())
	}
}
