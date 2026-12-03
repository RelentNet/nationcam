package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
)

// A 500 must not carry the internal error text, and must carry the request
// id in both the header and the body so a caller can quote it.
func TestWriteInternalErrorHidesTheCause(t *testing.T) {
	secret := `pq: relation "videos" does not exist at 10.0.3.7:5432`
	h := mw.RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeInternalError(w, r, errors.New(secret))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/states", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "videos") || strings.Contains(rec.Body.String(), "10.0.3.7") {
		t.Fatalf("body leaks the cause: %s", rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	id := rec.Header().Get(mw.RequestIDHeader)
	if id == "" || body["request_id"] != id {
		t.Fatalf("request id: header %q, body %q", id, body["request_id"])
	}
	if body["error"] != "internal error" {
		t.Fatalf("error = %q", body["error"])
	}
}
