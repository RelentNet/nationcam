package middleware

import (
	"encoding/json"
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
		panics    bool
		wantEvent string
	}{
		{"success", 200, false, ""},
		{"client error", 403, false, ""},
		{"server error", 503, false, "HTTPError"},
		{"panic", 0, true, "panic"},
		{"panic after headers", 502, true, "panic"},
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
				if tc.panics {
					panic("sensitive panic")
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
			if tc.panics && tc.status != 0 {
				wantAbort = http.ErrAbortHandler
			}
			if aborted != wantAbort {
				t.Fatalf("got panic %v, want %v", aborted, wantAbort)
			}
			if tc.status == 0 {
				if rec.Code != 500 || strings.Contains(rec.Body.String(), "sensitive") {
					t.Fatalf("panic response: %d %s", rec.Code, rec.Body)
				}
			} else if rec.Code != tc.status || !tc.panics && rec.Body.String() != "sensitive response" {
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
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("unchanged") })
	defer func() {
		if recover() != "unchanged" {
			t.Fatal("disabled middleware intercepted the panic")
		}
	}()
	reportErrors(sentry.NewNoopClient(), next).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
}
