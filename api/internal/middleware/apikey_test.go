package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestRequireAPIKeyOrAdmin exercises the real Authenticate ->
// RequireAPIKeyOrAdmin chain: the key gets in, an admin sign-in gets in, and
// a sign-in without the admin permission does not.
func TestRequireAPIKeyOrAdmin(t *testing.T) {
	auth, signer, done := testIssuer(t)
	defer done()

	token := func(scope string) string {
		return signToken(t, signer, map[string]any{
			"sub":   "user-1",
			"iss":   auth.issuer,
			"aud":   "https://api.nationcam.com",
			"exp":   time.Now().Add(time.Hour).Unix(),
			"scope": scope,
		})
	}

	cases := []struct {
		name       string
		configured string
		header     string
		query      string
		token      string
		wantCode   int
	}{
		{name: "key in header", configured: "s3cret", header: "s3cret", wantCode: http.StatusOK},
		{name: "key in query", configured: "s3cret", query: "s3cret", wantCode: http.StatusOK},
		{name: "wrong key", configured: "s3cret", header: "nope", wantCode: http.StatusUnauthorized},
		{name: "no credentials", configured: "s3cret", wantCode: http.StatusUnauthorized},
		{name: "admin sign-in", configured: "s3cret", token: token("openid admin"), wantCode: http.StatusOK},
		{name: "signed in without admin", configured: "s3cret", token: token("openid profile"), wantCode: http.StatusForbidden},
		{name: "scope is a prefix of admin", configured: "s3cret", token: token("admin:read"), wantCode: http.StatusForbidden},
		{name: "wrong key with non-admin sign-in", configured: "s3cret", header: "nope", token: token("openid"), wantCode: http.StatusForbidden},
		{name: "wrong key with admin sign-in", configured: "s3cret", header: "nope", token: token("admin"), wantCode: http.StatusOK},
		{name: "garbage token", configured: "s3cret", token: "not-a-jwt", wantCode: http.StatusUnauthorized},
		{name: "key unset, no credentials", configured: "", wantCode: http.StatusUnauthorized},
		{name: "key unset, non-admin sign-in", configured: "", token: token("openid"), wantCode: http.StatusForbidden},
		{name: "key unset, admin sign-in", configured: "", token: token("admin"), wantCode: http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := auth.Authenticate(RequireAPIKeyOrAdmin(tc.configured)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			})))

			target := "/streams"
			if tc.query != "" {
				target += "?apikey=" + tc.query
			}
			req := httptest.NewRequest(http.MethodDelete, target, nil)
			if tc.header != "" {
				req.Header.Set("X-API-Key", tc.header)
			}
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantCode {
				t.Fatalf("expected status %d, got %d (body %q)", tc.wantCode, rec.Code, rec.Body.String())
			}
		})
	}
}
