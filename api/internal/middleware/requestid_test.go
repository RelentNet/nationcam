package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestID(t *testing.T) {
	var seen string
	h := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = RequestIDFrom(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))

	cases := []struct {
		name     string
		incoming string
		keep     bool
	}{
		{name: "none sent", incoming: "", keep: false},
		{name: "plain id is kept", incoming: "client-abc_123.4", keep: true},
		{name: "too short", incoming: "abc", keep: false},
		{name: "too long", incoming: strings.Repeat("a", 65), keep: false},
		{name: "spaces", incoming: "abc def ghi", keep: false},
		{name: "log injection", incoming: "abcdefgh\nlevel=ERROR", keep: false},
		{name: "markup", incoming: "<script>alert(1)</script>", keep: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/health", nil)
			if tc.incoming != "" {
				req.Header.Set(RequestIDHeader, tc.incoming)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			got := rec.Header().Get(RequestIDHeader)
			if got == "" {
				t.Fatal("no X-Request-Id on the response")
			}
			if got != seen {
				t.Fatalf("header %q differs from context %q", got, seen)
			}
			if tc.keep && got != tc.incoming {
				t.Fatalf("id = %q, want the caller's %q", got, tc.incoming)
			}
			if !tc.keep && (got == tc.incoming || !strings.HasPrefix(got, "req_") || len(got) != 28) {
				t.Fatalf("id = %q, want a fresh req_ id", got)
			}
		})
	}
}

func TestRequestIDsDiffer(t *testing.T) {
	if a, b := newRequestID(), newRequestID(); a == b {
		t.Fatalf("two ids were equal: %q", a)
	}
}
