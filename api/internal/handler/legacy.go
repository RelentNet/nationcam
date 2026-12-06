package handler

import (
	"log/slog"
	"net/http"
	"strings"

	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/go-chi/chi/v5"
)

// The unversioned JSON routes are deprecated (DAN-584): /api/v1 replaces
// them and the web app no longer calls them. They still answer exactly as
// before; deprecatedRoutes only marks each call (two response headers and
// one log line) so the owner can see who still uses them, and can switch
// them off with LEGACY_ROUTES=off before the code is deleted.
//
// Media is not deprecated and is never touched here: streams, stills,
// uploads, the ad click redirect, the stream proxy and the health check keep
// their unversioned addresses for good (docs/api-v1-conventions.md).

const (
	// legacySuccessor is the Link header on a deprecated route: where the
	// replacement is described. The public address, since the web proxy adds
	// /api in front of this process.
	legacySuccessor = `</api/v1/openapi.json>; rel="successor-version"`

	legacyGoneDetail = "This unversioned route has been retired. Use /api/v1 instead; it is described at /api/v1/openapi.json."
)

// mediaRoutes are the unversioned route patterns that stay, as chi reports
// them. A new unversioned route is deprecated unless it is listed here;
// TestLegacyRouteClasses fails until a new route is put in one list or the
// other.
var mediaRoutes = map[string]bool{
	"/health":       true,
	"/stream-proxy": true,

	"/hls/{video_id}/index.m3u8": true,
	"/hls/{video_id}/poster.jpg": true,
	"/hls/{video_id}/{segment}":  true,
	"/videos/{id}/stream-token":  true,

	"/videos/{stateSlug}/{sublocationSlug}/{slug}/snapshot.jpg": true,
	"/videos/{stateSlug}/{sublocationSlug}/{slug}/stream.m3u8":  true,
	"/snapshots/*": true,

	// A member's images. The two JSON frame lists beside them are
	// deprecated: the web app reads /v1/cameras/{id}/frames instead.
	"/private/videos/{id}/snapshot.jpg":        true,
	"/private/videos/{id}/frames/{day}/{file}": true,

	"/uploads":   true, // the multipart upload
	"/uploads/*": true,

	"/ads/{id}/click": true, // a redirect a visitor follows, not JSON
}

// isMediaRoute reports whether a matched route pattern is media.
func isMediaRoute(pattern string) bool { return mediaRoutes[pattern] }

// deprecatedRoutes marks every unversioned JSON route as deprecated. With
// enabled false (LEGACY_ROUTES=off) those routes answer 410 instead of
// running. /v1, media and requests that match no route pass through
// untouched either way.
//
// It must be installed with Use on the root router: it asks that router
// which route the request will reach before the handler runs, because the
// headers have to be set before the handler writes.
func deprecatedRoutes(enabled bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			pattern, ok := legacyPattern(r)
			if !ok || isMediaRoute(pattern) {
				next.ServeHTTP(w, r)
				return
			}

			w.Header().Set("Deprecation", "true")
			w.Header().Add("Link", legacySuccessor)
			// Booleans only: a key or a token never reaches the log.
			slog.Info("deprecated route called",
				"method", r.Method,
				"route", pattern,
				"request_id", mw.RequestIDFrom(r.Context()),
				"user_agent", r.UserAgent(),
				"api_key", r.Header.Get("X-API-Key") != "" || r.URL.Query().Get("apikey") != "",
				"bearer", hasBearer(r),
				"served", enabled,
			)

			if !enabled {
				writeJSON(w, http.StatusGone, map[string]string{
					"error":     "gone",
					"detail":    legacyGoneDetail,
					"successor": "/api/v1/openapi.json",
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// legacyPattern returns the route pattern an unversioned request will reach
// ("/videos/{id}/approve", never the path with its ids). ok is false for
// /v1, for a preflight and for a request no route matches.
func legacyPattern(r *http.Request) (pattern string, ok bool) {
	path := r.URL.Path
	if path == "/v1" || strings.HasPrefix(path, "/v1/") || r.Method == http.MethodOptions {
		return "", false
	}
	rctx := chi.RouteContext(r.Context())
	if rctx == nil || rctx.Routes == nil {
		return "", false
	}
	// A scratch context, so the real routing that follows starts clean.
	pattern = rctx.Routes.Find(chi.NewRouteContext(), r.Method, path)
	if pattern == "" {
		return "", false
	}
	// A mounted group's own root reads "/me/".
	if len(pattern) > 1 {
		pattern = strings.TrimSuffix(pattern, "/")
	}
	return pattern, true
}

func hasBearer(r *http.Request) bool {
	const prefix = "bearer "
	h := r.Header.Get("Authorization")
	return len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix)
}
