package middleware

import (
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
)

// RequireAPIKey returns middleware that validates an API key from the
// X-API-Key header or apikey query parameter. Uses constant-time
// comparison to prevent timing attacks.
func RequireAPIKey(key string) func(http.Handler) http.Handler {
	keyBytes := []byte(key)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			provided := r.Header.Get("X-API-Key")
			if provided == "" {
				provided = r.URL.Query().Get("apikey")
			}

			if provided == "" || subtle.ConstantTimeCompare([]byte(provided), keyBytes) != 1 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid or missing API key"})
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RequireAPIKeyOrAdmin returns middleware that passes if EITHER:
//   - the X-API-Key header (or apikey query parameter) matches the expected
//     key, OR
//   - the request carries a validated access token with the admin permission
//     (the same test RequireAdmin applies).
//
// This lets the stream and user-directory endpoints be used by both external
// tools (API key) and the admin console (admin sign-in). A signed-in user
// without the admin permission is refused with 403: being signed in is not
// enough, because customer accounts sign in too.
func RequireAPIKeyOrAdmin(key string) func(http.Handler) http.Handler {
	keyBytes := []byte(key)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Check API key first (X-API-Key header or query param). An
			// empty configured key never matches, so an unset key cannot be
			// satisfied by sending an empty one.
			provided := r.Header.Get("X-API-Key")
			if provided == "" {
				provided = r.URL.Query().Get("apikey")
			}
			if provided != "" && subtle.ConstantTimeCompare([]byte(provided), keyBytes) == 1 {
				next.ServeHTTP(w, r)
				return
			}

			// Fall back to an admin sign-in (set by Authenticate middleware).
			if IsAdmin(r.Context()) {
				next.ServeHTTP(w, r)
				return
			}

			w.Header().Set("Content-Type", "application/json")
			if UserID(r.Context()) != "" {
				slog.Warn("admin access denied",
					"user_id", UserID(r.Context()), "path", r.URL.Path)
				w.WriteHeader(http.StatusForbidden)
				json.NewEncoder(w).Encode(map[string]string{
					"error":  "forbidden",
					"detail": "missing required permission: " + adminScope,
				})
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]string{"error": "authentication required (API key or admin sign in)"})
		})
	}
}
