package middleware

import (
	"log/slog"
	"net/http"

	"github.com/felixge/httpsnoop"
)

// Logger is HTTP middleware that logs each request using slog.
func Logger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Preserve optional interfaces for streaming handlers inside Logger.
		metrics := httpsnoop.CaptureMetrics(next, w, r)

		slog.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", metrics.Code,
			"duration", metrics.Duration.String(),
			"remote", r.RemoteAddr,
			"request_id", RequestIDFrom(r.Context()),
		)
	})
}
