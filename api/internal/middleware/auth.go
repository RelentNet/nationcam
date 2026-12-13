package middleware

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
)

type contextKey string

// UserIDKey is the context key for the authenticated user's Logto subject.
const UserIDKey contextKey = "user_id"

// scopesKey is the context key for the token's `scope` claim as text. It is
// kept only for the "admin access denied" log line; the staff decision is
// under adminKey.
const scopesKey contextKey = "scopes"

// adminKey is the context key for the staff decision (a bool) made once, when
// the token was validated, from the configured claim and value.
const adminKey contextKey = "admin"

// adminScope is the name of the NationCam staff permission, as error bodies
// spell it. Which claim carries it, and under what value, is configuration
// (AUTH_ADMIN_CLAIM / AUTH_ADMIN_VALUE); the defaults below are how Logto
// conveys it: the `admin` permission of the API resource, in `scope`. See
// AGENTS.md, "Sign-in provider settings".
const adminScope = "admin"

// Defaults for the staff claim: Logto's API-resource permission.
const (
	DefaultAdminClaim = "scope"
	DefaultAdminValue = "admin"
)

// DefaultUserIDClaim is the claim the authenticated user id is read from
// unless AUTH_USER_ID_CLAIM names another.
const DefaultUserIDClaim = "sub"

// AuthOptions says how sign-in tokens are checked. Nothing in it is specific
// to one sign-in provider.
type AuthOptions struct {
	// Issuer is the exact `iss` a token must carry.
	Issuer string
	// JWKSURL is where the signing keys are. Empty means: read it from the
	// issuer's openid-configuration (`jwks_uri`) the first time it is needed.
	JWKSURL string
	// Audience is the expected `aud`; empty disables the check.
	Audience string
	// AdminClaim is the claim that carries the staff permission and
	// AdminValue the value in it that means NationCam staff. Empty means the
	// defaults above.
	AdminClaim string
	AdminValue string
	// UserIDClaim is the claim whose string value is the authenticated user
	// id. Empty means `sub`. A token in which it is missing, empty or not a
	// string is identified by its `sub` instead.
	//
	// SECURITY: the claim named here MUST be one users cannot edit
	// themselves (written only by the sign-in provider, from a value only
	// staff can set). Whoever can choose its value can become any user.
	UserIDClaim string
}

// Auth validates sign-in JWTs against the provider's published signing keys.
type Auth struct {
	jwksURL    string // empty until discovered, when it was not configured
	issuer     string
	audience   string // expected aud; empty disables the aud check
	adminClaim string
	adminValue string
	userClaim  string
	mu         sync.RWMutex
	keySet     *jose.JSONWebKeySet
	fetched    time.Time
}

// NewAuth creates an Auth middleware that validates tokens from the given Logto
// endpoint. apiResource is the Logto API resource indicator expected in the
// token's aud claim (empty string skips audience validation).
func NewAuth(logtoEndpoint, apiResource string) *Auth {
	base := strings.TrimRight(logtoEndpoint, "/")
	return NewAuthWithOptions(AuthOptions{
		Issuer:   base + "/oidc",
		JWKSURL:  base + "/oidc/jwks",
		Audience: apiResource,
	})
}

// NewAuthWithOptions creates an Auth middleware from explicit settings. It
// makes no network call: keys (and, when JWKSURL is empty, their address) are
// fetched on the first token, so a provider that is down cannot stop the
// server from starting. Until they can be fetched every token fails and the
// request is treated as signed out.
func NewAuthWithOptions(o AuthOptions) *Auth {
	a := &Auth{
		jwksURL:    o.JWKSURL,
		issuer:     o.Issuer,
		audience:   o.Audience,
		adminClaim: strings.TrimSpace(o.AdminClaim),
		adminValue: strings.TrimSpace(o.AdminValue),
		userClaim:  strings.TrimSpace(o.UserIDClaim),
	}
	if a.userClaim == "" {
		a.userClaim = DefaultUserIDClaim
	}
	if a.adminClaim == "" {
		a.adminClaim = DefaultAdminClaim
	}
	if a.adminValue == "" {
		a.adminValue = DefaultAdminValue
	}
	return a
}

// claimHasValue is the one test for "does this claim grant this permission".
// A claim may be a space-delimited string (how `scope` is sent) or a JSON
// array of strings (how groups and roles are usually sent); an array element
// must equal the value exactly, so a group name may contain spaces. Any other
// shape, or a missing claim, grants nothing.
func claimHasValue(raw json.RawMessage, want string) bool {
	if want == "" || len(raw) == 0 {
		return false
	}
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return one == want || slices.Contains(strings.Fields(one), want)
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil {
		return slices.Contains(many, want)
	}
	return false
}

// userIDFromClaims is the one place the authenticated user id is decided: the
// configured claim when it is a non-empty string, else `sub`. With neither
// the id is empty, which RequireUser refuses, exactly as a token without
// `sub` always was.
func userIDFromClaims(all map[string]json.RawMessage, claim, sub string) string {
	if claim == "" || claim == DefaultUserIDClaim {
		return sub
	}
	var id string
	if err := json.Unmarshal(all[claim], &id); err == nil && id != "" {
		return id
	}
	return sub
}

// claimText renders a string or string-array claim as text, for the log.
func claimText(raw json.RawMessage) string {
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return one
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil {
		return strings.Join(many, " ")
	}
	return ""
}

// Authenticate is middleware that extracts and validates the JWT, setting user info in context.
// If no token is present, the request proceeds as unauthenticated.
func (a *Auth) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := extractBearerToken(r)
		// An account API token is not a sign-in token: it is checked by the
		// v1 API against its own table, and means nothing to the unversioned
		// routes, where the request stays anonymous.
		if token == "" || strings.HasPrefix(token, APITokenPrefix) || strings.HasPrefix(token, SiteKeyPrefix) {
			next.ServeHTTP(w, r)
			return
		}

		claims, err := a.validateToken(r.Context(), token)
		if err != nil {
			slog.Warn("invalid token", "error", err)
			next.ServeHTTP(w, r)
			return
		}

		ctx := context.WithValue(r.Context(), UserIDKey, claims.UserID)
		ctx = context.WithValue(ctx, scopesKey, claims.Scope)
		ctx = context.WithValue(ctx, adminKey, claims.Admin)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// APITokenPrefix starts every account API token, so one can be told from a
// sign-in token without parsing it (and found by secret scanners).
const APITokenPrefix = "nc_live_"

// SiteKeyPrefix starts the website's own credential (SITE_API_KEY). Like an
// account token it is checked by the v1 API and means nothing anywhere else.
const SiteKeyPrefix = "nc_site_"

// RequireAdmin rejects any request whose validated access token does not carry
// the staff permission (IsAdmin). Unauthenticated requests carry no decision
// and are therefore rejected too — this fails closed.
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsAdmin(r.Context()) {
			scopes, _ := r.Context().Value(scopesKey).(string)
			slog.Warn("admin access denied",
				"user_id", UserID(r.Context()), "path", r.URL.Path, "scopes", scopes)
			http.Error(w, `{"error":"forbidden","detail":"missing required permission: `+adminScope+`"}`, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireUser rejects any request that does not carry a validated Logto
// access token with a subject — any scope will do. It backs the owner
// endpoints (/me/*), where the token's `sub` is the owner id, so a token
// without one is refused even though it verified: there would be nobody to
// own the row. Unauthenticated and invalid-token requests reach here with no
// subject in context (Authenticate lets them through as anonymous) and get
// the same 401.
func RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if UserID(r.Context()) == "" {
			http.Error(w, `{"error":"unauthorized","detail":"sign in required"}`, http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// UserID extracts the authenticated user ID from the request context.
func UserID(ctx context.Context) string {
	id, _ := ctx.Value(UserIDKey).(string)
	return id
}

// IsAdmin reports whether the validated token in ctx carries the NationCam
// staff permission. It is the single staff decision: RequireAdmin,
// RequireAPIKeyOrAdmin, GET /me and the v1 principal's admin scope all read
// it, so they cannot disagree. The decision itself is made once, in
// validateToken, by claimHasValue on the configured claim and value.
func IsAdmin(ctx context.Context) bool {
	admin, _ := ctx.Value(adminKey).(bool)
	return admin
}

// WithScopes returns ctx as Authenticate would set it for a token whose
// `scope` claim is the given space-delimited text, under the default staff
// settings (the value `admin` in `scope`). Exported for handler tests that
// stub the auth context instead of minting tokens.
func WithScopes(ctx context.Context, scopes string) context.Context {
	raw, _ := json.Marshal(scopes)
	ctx = context.WithValue(ctx, scopesKey, scopes)
	return context.WithValue(ctx, adminKey, claimHasValue(raw, DefaultAdminValue))
}

type tokenClaims struct {
	Subject   string   `json:"sub"`
	Issuer    string   `json:"iss"`
	Audience  audience `json:"aud"`
	Expiry    int64    `json:"exp"`
	NotBefore int64    `json:"nbf"`

	// UserID is the authenticated user id: the configured claim
	// (AUTH_USER_ID_CLAIM), else Subject.
	UserID string `json:"-"`
	// Scope is the token's `scope` claim as text (the permissions the
	// provider granted), kept for the denied-admin log line.
	Scope string `json:"-"`
	// Admin is the staff decision: the configured claim holds the
	// configured value.
	Admin bool `json:"-"`
}

// audience accepts both the string and array forms of the JWT aud claim.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var single string
	if err := json.Unmarshal(b, &single); err == nil {
		*a = audience{single}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return err
	}
	*a = audience(many)
	return nil
}

// clockSkewLeeway tolerates small clock drift between Logto and the API.
const clockSkewLeeway = 60 * time.Second

func (a *Auth) validateToken(ctx context.Context, rawToken string) (*tokenClaims, error) {
	keys, err := a.getKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch JWKS: %w", err)
	}

	tok, err := jose.ParseSigned(rawToken, []jose.SignatureAlgorithm{jose.RS256, jose.ES256, jose.ES384})
	if err != nil {
		return nil, fmt.Errorf("parse JWT: %w", err)
	}

	// Try each key until one works.
	var payload []byte
	for _, key := range keys.Keys {
		payload, err = tok.Verify(key)
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("verify JWT: %w", err)
	}

	var claims tokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, fmt.Errorf("decode claims: %w", err)
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(payload, &all); err != nil {
		return nil, fmt.Errorf("decode claims: %w", err)
	}
	claims.Scope = claimText(all["scope"])
	claims.Admin = claimHasValue(all[a.adminClaim], a.adminValue)
	claims.UserID = userIDFromClaims(all, a.userClaim, claims.Subject)

	now := time.Now()
	if claims.Expiry == 0 {
		return nil, fmt.Errorf("token has no exp claim")
	}
	if now.After(time.Unix(claims.Expiry, 0).Add(clockSkewLeeway)) {
		return nil, fmt.Errorf("token expired at %s", time.Unix(claims.Expiry, 0))
	}
	if claims.NotBefore != 0 && now.Add(clockSkewLeeway).Before(time.Unix(claims.NotBefore, 0)) {
		return nil, fmt.Errorf("token not valid yet (nbf %s)", time.Unix(claims.NotBefore, 0))
	}
	if claims.Issuer != a.issuer {
		return nil, fmt.Errorf("unexpected issuer %q (want %q)", claims.Issuer, a.issuer)
	}
	if a.audience != "" {
		found := false
		for _, aud := range claims.Audience {
			if aud == a.audience {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("token audience %v does not include %q", claims.Audience, a.audience)
		}
	}

	return &claims, nil
}

func (a *Auth) getKeys(ctx context.Context) (*jose.JSONWebKeySet, error) {
	a.mu.RLock()
	if a.keySet != nil && time.Since(a.fetched) < 1*time.Hour {
		defer a.mu.RUnlock()
		return a.keySet, nil
	}
	a.mu.RUnlock()

	a.mu.Lock()
	defer a.mu.Unlock()

	// Double-check after acquiring write lock.
	if a.keySet != nil && time.Since(a.fetched) < 1*time.Hour {
		return a.keySet, nil
	}

	if a.jwksURL == "" {
		u, err := discoverJWKSURL(ctx, a.issuer)
		if err != nil {
			return nil, fmt.Errorf("discover JWKS URL: %w", err)
		}
		a.jwksURL = u
		slog.Info("sign-in keys address discovered", "issuer", a.issuer, "jwks_url", u)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.jwksURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderDocument))
	if err != nil {
		return nil, err
	}

	var ks jose.JSONWebKeySet
	if err := json.Unmarshal(body, &ks); err != nil {
		return nil, err
	}

	a.keySet = &ks
	a.fetched = time.Now()
	return a.keySet, nil
}

// maxProviderDocument bounds how much of a key set or discovery document is
// read.
const maxProviderDocument = 1 << 20

// discoveryTimeout bounds one read of the issuer's openid-configuration.
const discoveryTimeout = 10 * time.Second

// discoverJWKSURL reads `jwks_uri` from the issuer's OpenID Connect discovery
// document, {issuer}/.well-known/openid-configuration. The issuer may or may
// not end in a slash. The document must name the same issuer (ignoring that
// slash), as OpenID Connect Discovery requires, so a mistyped AUTH_ISSUER
// cannot silently take keys from somewhere else.
func discoverJWKSURL(ctx context.Context, issuer string) (string, error) {
	base := strings.TrimRight(issuer, "/")
	if base == "" {
		return "", fmt.Errorf("no issuer configured")
	}
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/.well-known/openid-configuration", nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("openid-configuration answered %d", resp.StatusCode)
	}
	var doc struct {
		Issuer  string `json:"issuer"`
		JWKSURI string `json:"jwks_uri"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxProviderDocument)).Decode(&doc); err != nil {
		return "", fmt.Errorf("decode openid-configuration: %w", err)
	}
	if strings.TrimRight(doc.Issuer, "/") != base {
		return "", fmt.Errorf("openid-configuration is for issuer %q, not %q", doc.Issuer, issuer)
	}
	if !strings.HasPrefix(doc.JWKSURI, "https://") && !strings.HasPrefix(doc.JWKSURI, "http://") {
		return "", fmt.Errorf("openid-configuration has no usable jwks_uri")
	}
	return doc.JWKSURI, nil
}

func extractBearerToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return ""
	}
	return strings.TrimPrefix(auth, "Bearer ")
}
