package middleware

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/getsentry/sentry-go"
	"github.com/go-chi/chi/v5"
)

func TestReportErrors(t *testing.T) {
	t.Setenv("SENTRY_DSN", "")
	var events []*sentry.Event
	client, err := sentry.NewClient(sentry.ClientOptions{
		BeforeSend: func(e *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			events = append(events, e)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name      string
		status    int
		panicWith any
		wantEvent string
	}{
		{"success", 200, nil, ""},
		{"client error", 403, nil, ""},
		{"server error", 503, nil, "HTTPError"},
		{"panic", 0, "sensitive panic", "panic"},
		{"panic after headers", 502, "sensitive panic", "panic"},
		{"abort after server error", 502, http.ErrAbortHandler, "HTTPError"},
		{"abort after success", 200, http.ErrAbortHandler, ""},
		{"abort before headers", 0, http.ErrAbortHandler, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events = nil
			router := chi.NewRouter()
			router.Use(RequestID, Logger, func(next http.Handler) http.Handler {
				return reportErrors(client, next)
			})
			router.Post("/streams/{id}", func(w http.ResponseWriter, r *http.Request) {
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				if tc.panicWith != nil {
					panic(tc.panicWith)
				}
				_, _ = w.Write([]byte("sensitive response"))
			})
			req := httptest.NewRequest("POST", "/streams/sensitive?key=sensitive", strings.NewReader("sensitive body"))
			req.Header.Set("Authorization", "Bearer sensitive")
			rec := httptest.NewRecorder()
			var aborted any
			func() {
				defer func() { aborted = recover() }()
				router.ServeHTTP(rec, req)
			}()
			var wantAbort error
			if tc.panicWith == http.ErrAbortHandler || (tc.panicWith != nil && tc.status != 0) {
				wantAbort = http.ErrAbortHandler
			}
			if aborted != wantAbort {
				t.Fatalf("got panic %v, want %v", aborted, wantAbort)
			}
			if tc.status == 0 && tc.panicWith == http.ErrAbortHandler {
				if rec.Body.Len() != 0 || rec.Code != 200 {
					t.Fatal("abort wrote an error response")
				}
			} else if tc.status == 0 {
				if rec.Code != 500 || strings.Contains(rec.Body.String(), "sensitive") {
					t.Fatalf("panic response: %d %s", rec.Code, rec.Body)
				}
			} else if rec.Code != tc.status || tc.panicWith == nil && rec.Body.String() != "sensitive response" {
				t.Fatalf("response changed: %d %s", rec.Code, rec.Body)
			}
			if tc.wantEvent == "" {
				if len(events) != 0 {
					t.Fatal("unexpected report")
				}
				return
			}
			if len(events) != 1 || len(events[0].Exception) != 1 {
				t.Fatalf("expected one exception, got %v", events)
			}
			event := events[0]
			ex := event.Exception[0]
			if ex.Type != tc.wantEvent || ex.Stacktrace == nil || len(ex.Stacktrace.Frames) == 0 {
				t.Fatalf("missing exception or stack: %+v", ex)
			}
			if event.Transaction != "POST /streams/{id}" || event.Tags["request_id"] != rec.Header().Get(RequestIDHeader) ||
				event.Tags["http.status_code"] != strconv.Itoa(rec.Code) {
				t.Errorf("unexpected metadata: %q %v", event.Transaction, event.Tags)
			}
			data, err := json.Marshal(event)
			if err != nil || strings.Contains(string(data), "sensitive") {
				t.Fatalf("unsafe event or encoding error: %v", err)
			}
		})
	}
}

func TestReportErrorsDisabled(t *testing.T) {
	next := http.NewServeMux()
	if reportErrors(nil, next) != next {
		t.Fatal("nil client wrapped the handler")
	}
	if reportErrors(sentry.NewNoopClient(), next) != next {
		t.Fatal("disabled client wrapped the handler")
	}
}

type streamRecorder struct {
	*httptest.ResponseRecorder
	hijacked bool
}

func (w *streamRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.hijacked = true
	return nil, nil, http.ErrNotSupported
}

func (w *streamRecorder) ReadFrom(src io.Reader) (int64, error) {
	return w.Body.ReadFrom(src)
}

func TestReportErrorsWriterInterfaces(t *testing.T) {
	t.Setenv("SENTRY_DSN", "")
	client, err := sentry.NewClient(sentry.ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hub := sentry.CurrentHub()
	previous := hub.Client()
	t.Cleanup(func() { hub.BindClient(previous) })

	for _, enabled := range []bool{false, true} {
		t.Run("enabled="+strconv.FormatBool(enabled), func(t *testing.T) {
			hub.BindClient(sentry.NewNoopClient())
			if enabled {
				hub.BindClient(client)
			}
			// Exercise the same outer wrappers as the production router.
			rec := &streamRecorder{ResponseRecorder: httptest.NewRecorder()}
			handler := RequestID(Logger(ReportErrors(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.(http.Flusher).Flush()
				if _, err := w.(io.ReaderFrom).ReadFrom(strings.NewReader("frame")); err != nil {
					t.Fatal(err)
				}
				if _, _, err := w.(http.Hijacker).Hijack(); err != http.ErrNotSupported {
					t.Fatalf("unexpected hijack error: %v", err)
				}
			}))))
			handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
			if !rec.Flushed || rec.Body.String() != "frame" || !rec.hijacked {
				t.Fatal("stream operations did not reach the underlying writer")
			}

			plain := struct{ http.ResponseWriter }{httptest.NewRecorder()}
			handler = Logger(ReportErrors(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, flush := w.(http.Flusher)
				_, hijack := w.(http.Hijacker)
				_, readFrom := w.(io.ReaderFrom)
				if flush || hijack || readFrom {
					t.Fatal("wrapper advertised unsupported interfaces")
				}
			})))
			handler.ServeHTTP(plain, httptest.NewRequest("GET", "/", nil))
		})
	}
}
