package middleware

import (
	"bufio"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"

	"github.com/felixge/httpsnoop"
	"github.com/getsentry/sentry-go"
	"github.com/go-chi/chi/v5"
)

// ReportErrors runs inside RequestID and Logger. Without a configured client
// panic handling stays with net/http.
func ReportErrors(next http.Handler) http.Handler {
	return reportErrors(sentry.CurrentHub().Client(), next)
}

func reportErrors(client *sentry.Client, next http.Handler) http.Handler {
	if client == nil || !client.IsEnabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var response errorResponse
		defer func() {
			p := recover()
			// An intentional abort isn't a crash. Keep any 5xx already
			// written by the handler, then pass the abort back to net/http.
			if p == http.ErrAbortHandler && response.stack == nil {
				panic(p)
			}
			if p == nil && response.stack == nil {
				return
			}

			status := response.status
			committed := status != 0
			kind := "HTTPError"
			detail := strconv.Itoa(status)
			if p != nil && p != http.ErrAbortHandler {
				slog.Error("request panicked", "request_id", RequestIDFrom(r.Context()))
				if !committed {
					status = http.StatusInternalServerError
					http.Error(w, http.StatusText(status), status)
				}
				// Panic values can contain arbitrary application data.
				kind = "panic"
				detail = fmt.Sprintf("%T", p)
				response.stack = sentry.NewStacktrace()
			}

			// Only send the route template. Raw requests can contain signed
			// stream URLs, invite codes, credentials and uploaded media.
			event := sentry.NewEvent()
			event.Level = sentry.LevelError
			event.Transaction = r.Method + " " + chi.RouteContext(r.Context()).RoutePattern()
			event.Exception = []sentry.Exception{{
				Type:       kind,
				Value:      detail + " on " + event.Transaction,
				Stacktrace: response.stack,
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
		next.ServeHTTP(response.wrap(w), r)
	})
}

type errorResponse struct {
	status int
	stack  *sentry.Stacktrace
}

func (s *errorResponse) commit(status int) {
	if s.status != 0 || (status < 200 && status != http.StatusSwitchingProtocols) {
		return
	}
	s.status = status
	// Capture the handler stack before it unwinds, but submit only once.
	if status >= 500 && status < 600 {
		s.stack = sentry.NewStacktrace()
	}
}

// Wrap preserves the underlying writer's optional interfaces. Track implicit
// commits too, so a later panic never appends an error to a stream.
func (s *errorResponse) wrap(w http.ResponseWriter) http.ResponseWriter {
	return httpsnoop.Wrap(w, httpsnoop.Hooks{
		WriteHeader: func(next httpsnoop.WriteHeaderFunc) httpsnoop.WriteHeaderFunc {
			return func(code int) {
				next(code)
				s.commit(code)
			}
		},
		Write: func(next httpsnoop.WriteFunc) httpsnoop.WriteFunc {
			return func(b []byte) (int, error) {
				s.commit(http.StatusOK)
				return next(b)
			}
		},
		Flush: func(next httpsnoop.FlushFunc) httpsnoop.FlushFunc {
			return func() {
				s.commit(http.StatusOK)
				next()
			}
		},
		FlushError: func(next httpsnoop.FlushErrorFunc) httpsnoop.FlushErrorFunc {
			return func() error {
				s.commit(http.StatusOK)
				return next()
			}
		},
		ReadFrom: func(next httpsnoop.ReadFromFunc) httpsnoop.ReadFromFunc {
			return func(src io.Reader) (int64, error) {
				s.commit(http.StatusOK)
				return next(src)
			}
		},
		Hijack: func(next httpsnoop.HijackFunc) httpsnoop.HijackFunc {
			return func() (net.Conn, *bufio.ReadWriter, error) {
				conn, rw, err := next()
				if err == nil {
					s.commit(http.StatusSwitchingProtocols)
				}
				return conn, rw, err
			}
		},
	})
}
