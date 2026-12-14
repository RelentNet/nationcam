package middleware

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/getsentry/sentry-go"
	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
)

// ReportErrors runs inside RequestID and Logger. Without a configured client
// panic handling stays with net/http.
func ReportErrors(next http.Handler) http.Handler {
	return reportErrors(sentry.CurrentHub().Client(), next)
}

func reportErrors(client *sentry.Client, next http.Handler) http.Handler {
	if !client.IsEnabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &errorWriter{WrapResponseWriter: chimw.NewWrapResponseWriter(w, r.ProtoMajor)}
		defer func() {
			p := recover()
			if p == http.ErrAbortHandler {
				panic(p)
			}
			if p == nil && sw.stack == nil {
				return
			}

			status := sw.Status()
			committed := status != 0
			kind := "HTTPError"
			detail := strconv.Itoa(status)
			if p != nil {
				slog.Error("request panicked", "request_id", RequestIDFrom(r.Context()))
				if !committed {
					status = http.StatusInternalServerError
					http.Error(w, http.StatusText(status), status)
				}
				// Panic values can contain arbitrary application data.
				kind = "panic"
				detail = fmt.Sprintf("%T", p)
				sw.stack = sentry.NewStacktrace()
			}

			// Only send the route template. Raw requests can contain signed
			// stream URLs, invite codes, credentials and uploaded media.
			event := sentry.NewEvent()
			event.Level = sentry.LevelError
			event.Transaction = r.Method + " " + chi.RouteContext(r.Context()).RoutePattern()
			event.Exception = []sentry.Exception{{
				Type:       kind,
				Value:      detail + " on " + event.Transaction,
				Stacktrace: sw.stack,
			}}
			event.Tags = map[string]string{
				"http.status_code": strconv.Itoa(status),
				"request_id":       RequestIDFrom(r.Context()),
			}
			client.CaptureEvent(event, nil, nil)
			if p != nil && committed {
				// A partial response cannot be turned into a 500. Abort it.
				panic(http.ErrAbortHandler)
			}
		}()
		next.ServeHTTP(sw, r)
	})
}

type errorWriter struct {
	chimw.WrapResponseWriter
	stack *sentry.Stacktrace
}

func (w *errorWriter) WriteHeader(status int) {
	// Save the handler's stack before it unwinds. Defer submission so a
	// subsequent panic replaces the 5xx report instead of duplicating it.
	if w.Status() == 0 && status >= 500 && status < 600 {
		w.stack = sentry.NewStacktrace()
	}
	w.WrapResponseWriter.WriteHeader(status)
}
