package middleware

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// A provider that, like Authentik, has one issuer per application with its
// own key and discovery addresses.
const (
	appPath       = "/application/o/nationcam"
	appJWKSPath   = appPath + "/jwks/"
	appConfigPath = appPath + "/.well-known/openid-configuration"
	appClientID   = "nationcam-client-id"
)

type testProvider struct {
	srv       *httptest.Server
	signer    jose.Signer
	issuer    string // with the trailing slash, as the tokens carry it
	discovery atomic.Value
	hits      atomic.Int32 // openid-configuration requests
}

// newTestProvider serves a key set and a discovery document at per-application
// addresses. p.discovery holds the handler for the discovery document, so a
// test can break it.
func newTestProvider(t *testing.T) *testProvider {
	t.Helper()

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jwk := jose.JSONWebKey{Key: &priv.PublicKey, KeyID: "test-key", Algorithm: string(jose.ES256), Use: "sig"}

	p := &testProvider{}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case appJWKSPath:
			json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{jwk}})
		case appConfigPath:
			p.hits.Add(1)
			p.discovery.Load().(http.HandlerFunc)(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.srv.Close)
	p.issuer = p.srv.URL + appPath + "/"
	p.discovery.Store(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{
			"issuer":   p.issuer,
			"jwks_uri": p.srv.URL + appJWKSPath,
		})
	}))

	p.signer, err = jose.NewSigner(
		jose.SigningKey{Algorithm: jose.ES256, Key: priv},
		(&jose.SignerOptions{}).WithHeader("kid", "test-key"),
	)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// token mints a token of this provider; extra claims are added or, when nil,
// removed.
func (p *testProvider) token(t *testing.T, extra map[string]any) string {
	t.Helper()
	claims := map[string]any{
		"sub": "user-1",
		"iss": p.issuer,
		"aud": appClientID,
		"exp": time.Now().Add(time.Hour).Unix(),
	}
	for k, v := range extra {
		if v == nil {
			delete(claims, k)
			continue
		}
		claims[k] = v
	}
	return signToken(t, p.signer, claims)
}

// probe runs a request through Authenticate and reports what a handler behind
// it would see.
func probe(a *Auth, token string) (user string, admin bool) {
	h := a.Authenticate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, admin = UserID(r.Context()), IsAdmin(r.Context())
	}))
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(httptest.NewRecorder(), req)
	return user, admin
}

// With nothing but the Logto endpoint and API resource, the derived settings
// are the ones the API has always used.
func TestNewAuthLogtoDefaults(t *testing.T) {
	for _, endpoint := range []string{"https://auth.nationcam.com", "https://auth.nationcam.com/"} {
		a := NewAuth(endpoint, "https://api.nationcam.com")
		if a.issuer != "https://auth.nationcam.com/oidc" {
			t.Errorf("%s: issuer = %q", endpoint, a.issuer)
		}
		if a.jwksURL != "https://auth.nationcam.com/oidc/jwks" {
			t.Errorf("%s: jwksURL = %q", endpoint, a.jwksURL)
		}
		if a.audience != "https://api.nationcam.com" {
			t.Errorf("%s: audience = %q", endpoint, a.audience)
		}
		if a.adminClaim != "scope" || a.adminValue != "admin" {
			t.Errorf("%s: staff = %q in %q, want admin in scope", endpoint, a.adminValue, a.adminClaim)
		}
	}
}

func TestClaimHasValue(t *testing.T) {
	cases := []struct {
		raw, want string
		ok        bool
	}{
		{`"admin"`, "admin", true},
		{`"openid profile admin email"`, "admin", true},
		{`"openid  admin\temail"`, "admin", true},
		{`"admin:read"`, "admin", false},
		{`"administrators"`, "admin", false},
		{`["staff","admin"]`, "admin", true},
		{`["NationCam Staff"]`, "NationCam Staff", true},
		{`"NationCam Staff"`, "NationCam Staff", true},
		{`["NationCam Staff"]`, "Staff", false}, // an array element is one name, not split
		{`["admin:read"]`, "admin", false},
		{`[]`, "admin", false},
		{`""`, "admin", false},
		{`null`, "admin", false},
		{``, "admin", false},
		{`true`, "true", false},
		{`1`, "1", false},
		{`{"admin":true}`, "admin", false},
		{`["admin",1]`, "admin", false}, // not an array of strings
		{`"admin"`, "", false},
	}
	for _, tc := range cases {
		if got := claimHasValue(json.RawMessage(tc.raw), tc.want); got != tc.ok {
			t.Errorf("claimHasValue(%s, %q) = %v, want %v", tc.raw, tc.want, got, tc.ok)
		}
	}
}

// Staff conveyed as a `groups` array: staff when the API is configured to
// read it, not staff under the default settings (which read `scope`), and
// the scope claim stops granting staff once another claim is configured.
func TestStaffFromGroupsClaim(t *testing.T) {
	p := newTestProvider(t)
	opts := AuthOptions{Issuer: p.issuer, JWKSURL: p.srv.URL + appJWKSPath, Audience: appClientID}

	byDefault := NewAuthWithOptions(opts)
	opts.AdminClaim, opts.AdminValue = "groups", "NationCam Staff"
	byGroups := NewAuthWithOptions(opts)

	staff := p.token(t, map[string]any{"groups": []string{"Customers", "NationCam Staff"}, "scope": "openid profile"})
	customer := p.token(t, map[string]any{"groups": []string{"Customers"}})
	noGroups := p.token(t, nil)
	scopeAdmin := p.token(t, map[string]any{"scope": "openid admin", "groups": []string{"Customers"}})
	groupNamedAdmin := p.token(t, map[string]any{"groups": []string{"admin"}})

	cases := []struct {
		name  string
		auth  *Auth
		token string
		admin bool
	}{
		{"groups configured, staff group", byGroups, staff, true},
		{"groups configured, other group", byGroups, customer, false},
		{"groups configured, no groups claim", byGroups, noGroups, false},
		{"groups configured, admin only in scope", byGroups, scopeAdmin, false},
		{"default, staff group", byDefault, staff, false},
		{"default, group named admin", byDefault, groupNamedAdmin, false},
		{"default, admin in scope", byDefault, scopeAdmin, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			user, admin := probe(tc.auth, tc.token)
			if user != "user-1" {
				t.Fatalf("user = %q, want user-1 (the token should verify)", user)
			}
			if admin != tc.admin {
				t.Fatalf("IsAdmin = %v, want %v", admin, tc.admin)
			}
		})
	}

	// RequireAdmin and RequireAPIKeyOrAdmin gate on that same decision.
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	for name, gate := range map[string]func(http.Handler) http.Handler{
		"RequireAdmin":         RequireAdmin,
		"RequireAPIKeyOrAdmin": RequireAPIKeyOrAdmin("ops-key"),
	} {
		for token, want := range map[string]int{staff: http.StatusOK, customer: http.StatusForbidden, scopeAdmin: http.StatusForbidden} {
			req := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			byGroups.Authenticate(gate(ok)).ServeHTTP(rec, req)
			if rec.Code != want {
				t.Errorf("%s: status %d, want %d", name, rec.Code, want)
			}
		}
	}
}

// A custom claim sent as a space-delimited string works like an array.
func TestStaffFromStringClaim(t *testing.T) {
	p := newTestProvider(t)
	a := NewAuthWithOptions(AuthOptions{
		Issuer: p.issuer, JWKSURL: p.srv.URL + appJWKSPath, Audience: appClientID,
		AdminClaim: "nc_roles", AdminValue: "staff",
	})

	for roles, want := range map[string]bool{"staff": true, "viewer staff": true, "viewer": false, "staffing": false} {
		if _, admin := probe(a, p.token(t, map[string]any{"nc_roles": roles})); admin != want {
			t.Errorf("nc_roles=%q: IsAdmin = %v, want %v", roles, admin, want)
		}
	}
	// And `scope` itself may arrive as an array.
	def := NewAuthWithOptions(AuthOptions{Issuer: p.issuer, JWKSURL: p.srv.URL + appJWKSPath, Audience: appClientID})
	if user, admin := probe(def, p.token(t, map[string]any{"scope": []string{"openid", "admin"}})); user == "" || !admin {
		t.Errorf("scope as an array: user %q admin %v, want a signed-in admin", user, admin)
	}
}

// The token checks are the same whatever provider is configured.
func TestConfiguredProviderRejections(t *testing.T) {
	p := newTestProvider(t)
	a := NewAuthWithOptions(AuthOptions{
		Issuer: p.issuer, JWKSURL: p.srv.URL + appJWKSPath, Audience: appClientID,
		AdminClaim: "groups", AdminValue: "NationCam Staff",
	})
	now := time.Now()
	staff := []string{"NationCam Staff"}

	cases := []struct {
		name    string
		extra   map[string]any
		wantErr string
	}{
		{name: "valid"},
		{name: "wrong issuer", extra: map[string]any{"iss": "https://evil.example.com" + appPath + "/"}, wantErr: "issuer"},
		{name: "issuer without its trailing slash", extra: map[string]any{"iss": strings.TrimRight(p.issuer, "/")}, wantErr: "issuer"},
		{name: "wrong audience", extra: map[string]any{"aud": "another-client"}, wantErr: "audience"},
		{name: "no audience", extra: map[string]any{"aud": nil}, wantErr: "audience"},
		{name: "expired", extra: map[string]any{"exp": now.Add(-time.Hour).Unix()}, wantErr: "expired"},
		{name: "no exp", extra: map[string]any{"exp": nil}, wantErr: "no exp claim"},
		{name: "not yet valid", extra: map[string]any{"nbf": now.Add(time.Hour).Unix()}, wantErr: "not valid yet"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]any{"groups": staff}
			for k, v := range tc.extra {
				extra[k] = v
			}
			token := p.token(t, extra)
			_, err := a.validateToken(context.Background(), token)
			user, admin := probe(a, token)
			if tc.wantErr == "" {
				if err != nil || user != "user-1" || !admin {
					t.Fatalf("err %v, user %q, admin %v; want a signed-in admin", err, user, admin)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
			}
			// A rejected token is nobody: not signed in, never staff.
			if user != "" || admin {
				t.Fatalf("rejected token reached the handler as user %q admin %v", user, admin)
			}
		})
	}

	// A token signed by another provider's key is rejected too.
	other := newTestProvider(t)
	forged := signToken(t, other.signer, map[string]any{
		"sub": "user-1", "iss": p.issuer, "aud": appClientID, "groups": staff,
		"exp": now.Add(time.Hour).Unix(),
	})
	if user, admin := probe(a, forged); user != "" || admin {
		t.Fatalf("token signed with a foreign key accepted: user %q admin %v", user, admin)
	}
}

// With an issuer and no keys address, the address comes from the issuer's
// openid-configuration, whether or not the configured issuer ends in a slash,
// and is read once.
func TestJWKSDiscovery(t *testing.T) {
	for _, name := range []string{"issuer with trailing slash", "issuer without trailing slash"} {
		t.Run(name, func(t *testing.T) {
			p := newTestProvider(t)
			if strings.Contains(name, "without") {
				// The provider names itself without the slash, and so do
				// its tokens.
				p.issuer = strings.TrimRight(p.issuer, "/")
			}
			a := NewAuthWithOptions(AuthOptions{Issuer: p.issuer, Audience: appClientID})

			for range 3 {
				if user, _ := probe(a, p.token(t, nil)); user != "user-1" {
					t.Fatalf("user = %q, want user-1", user)
				}
			}
			if a.jwksURL != p.srv.URL+appJWKSPath {
				t.Errorf("jwksURL = %q, want the discovered %q", a.jwksURL, p.srv.URL+appJWKSPath)
			}
			if n := p.hits.Load(); n != 1 {
				t.Errorf("openid-configuration read %d times, want 1", n)
			}
		})
	}
}

// A discovery that fails leaves the API running and every sign-in token
// refused: RequireUser answers 401, RequireAdmin 403, and once the provider
// answers properly tokens work again without a restart.
func TestJWKSDiscoveryFailsClosed(t *testing.T) {
	broken := map[string]http.HandlerFunc{
		"server error": func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "down", http.StatusBadGateway)
		},
		"not JSON": func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("<html>maintenance</html>"))
		},
		"no jwks_uri": func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]string{"issuer": "http://" + r.Host + appPath + "/"})
		},
		"another issuer's document": func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]string{
				"issuer":   "https://evil.example.com" + appPath + "/",
				"jwks_uri": "http://" + r.Host + appJWKSPath,
			})
		},
	}
	for name, handler := range broken {
		t.Run(name, func(t *testing.T) {
			p := newTestProvider(t)
			working := p.discovery.Load()
			p.discovery.Store(handler)

			// Constructing the middleware makes no network call, so the
			// server starts whatever state the provider is in.
			a := NewAuthWithOptions(AuthOptions{Issuer: p.issuer, Audience: appClientID})
			if p.hits.Load() != 0 {
				t.Fatal("NewAuthWithOptions contacted the provider")
			}

			token := p.token(t, map[string]any{"scope": "admin"})
			ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
			status := func(gate func(http.Handler) http.Handler) int {
				req := httptest.NewRequest(http.MethodGet, "/me", nil)
				req.Header.Set("Authorization", "Bearer "+token)
				rec := httptest.NewRecorder()
				a.Authenticate(gate(ok)).ServeHTTP(rec, req)
				return rec.Code
			}
			if got := status(RequireUser); got != http.StatusUnauthorized {
				t.Errorf("RequireUser: %d, want 401", got)
			}
			if got := status(RequireAdmin); got != http.StatusForbidden {
				t.Errorf("RequireAdmin: %d, want 403", got)
			}
			if got := status(RequireAPIKeyOrAdmin("ops-key")); got != http.StatusUnauthorized {
				t.Errorf("RequireAPIKeyOrAdmin: %d, want 401", got)
			}
			if a.jwksURL != "" {
				t.Errorf("jwksURL = %q after a failed discovery, want none", a.jwksURL)
			}

			p.discovery.Store(working)
			if got := status(RequireAdmin); got != http.StatusOK {
				t.Errorf("after the provider recovered: %d, want 200", got)
			}
		})
	}

	// A provider that cannot be reached at all.
	p := newTestProvider(t)
	token := p.token(t, nil)
	p.srv.Close()
	a := NewAuthWithOptions(AuthOptions{Issuer: p.issuer, Audience: appClientID})
	if user, admin := probe(a, token); user != "" || admin {
		t.Errorf("unreachable provider: user %q admin %v, want nobody", user, admin)
	}
}

// WithScopes stubs the default settings: staff is `admin` in `scope`.
func TestWithScopesUsesDefaultRule(t *testing.T) {
	for scopes, want := range map[string]bool{"admin": true, "openid admin": true, "openid": false, "": false, "admin:read": false} {
		if got := IsAdmin(WithScopes(context.Background(), scopes)); got != want {
			t.Errorf("WithScopes(%q): IsAdmin = %v, want %v", scopes, got, want)
		}
	}
}

// The user id comes from the configured claim when the token carries it as a
// non-empty string, and from `sub` otherwise. Under the default settings the
// claim is ignored.
func TestUserIDFromConfiguredClaim(t *testing.T) {
	p := newTestProvider(t)
	opts := AuthOptions{Issuer: p.issuer, JWKSURL: p.srv.URL + appJWKSPath, Audience: appClientID}

	byDefault := NewAuthWithOptions(opts)
	opts.UserIDClaim = "nc_uid"
	byClaim := NewAuthWithOptions(opts)
	opts.UserIDClaim = "sub"
	bySub := NewAuthWithOptions(opts)

	if byDefault.userClaim != "sub" || byClaim.userClaim != "nc_uid" {
		t.Fatalf("userClaim = %q / %q, want sub / nc_uid", byDefault.userClaim, byClaim.userClaim)
	}

	cases := []struct {
		name  string
		auth  *Auth
		extra map[string]any
		want  string
	}{
		{"default ignores the claim", byDefault, map[string]any{"nc_uid": "legacy-1"}, "user-1"},
		{"sub named explicitly", bySub, map[string]any{"nc_uid": "legacy-1"}, "user-1"},
		{"claim present", byClaim, map[string]any{"nc_uid": "legacy-1"}, "legacy-1"},
		{"claim not trimmed", byClaim, map[string]any{"nc_uid": " legacy 1 "}, " legacy 1 "},
		{"claim absent", byClaim, nil, "user-1"},
		{"claim empty", byClaim, map[string]any{"nc_uid": ""}, "user-1"},
		{"claim a number", byClaim, map[string]any{"nc_uid": 42}, "user-1"},
		{"claim an array", byClaim, map[string]any{"nc_uid": []string{"legacy-1"}}, "user-1"},
		{"claim an object", byClaim, map[string]any{"nc_uid": map[string]any{"id": "legacy-1"}}, "user-1"},
		{"claim present, no sub", byClaim, map[string]any{"nc_uid": "legacy-1", "sub": nil}, "legacy-1"},
		{"neither", byClaim, map[string]any{"sub": nil}, ""},
		{"default, no sub", byDefault, map[string]any{"nc_uid": "legacy-1", "sub": nil}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if user, _ := probe(tc.auth, p.token(t, tc.extra)); user != tc.want {
				t.Fatalf("user = %q, want %q", user, tc.want)
			}
		})
	}

	// A token with neither claim is refused by RequireUser, as one without
	// `sub` always was; one identified by the claim alone gets through.
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	for token, want := range map[string]int{
		p.token(t, map[string]any{"sub": nil}):                       http.StatusUnauthorized,
		p.token(t, map[string]any{"sub": nil, "nc_uid": "legacy-1"}): http.StatusOK,
	} {
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		byClaim.Authenticate(RequireUser(ok)).ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("RequireUser: status %d, want %d", rec.Code, want)
		}
	}

	// The claim is only read from a token that verified.
	bad := p.token(t, map[string]any{"nc_uid": "legacy-1", "aud": "someone-else"})
	if user, _ := probe(byClaim, bad); user != "" {
		t.Errorf("wrong audience: user = %q, want none", user)
	}
}
