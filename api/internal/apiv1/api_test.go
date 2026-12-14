package apiv1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
)

// openOperations are the only v1 operations that may be called without a
// credential. Adding to this list is a decision, not a convenience.
var openOperations = map[string]bool{
	// Stripe cannot hold a credential of ours: the signature on the body is
	// the check, made before anything is read (payments.go).
	"receive-stripe-webhook": true,
}

// testRouter mounts v1 the way the server does, with a stand-in for the
// Authenticate middleware: X-Test-User signs a person in, X-Test-Scopes sets
// their token scopes.
func testRouter(t *testing.T) (http.Handler, huma.API) {
	t.Helper()
	h, api, _ := testRouterWithStore(t)
	return h, api
}

func testRouterWithStore(t *testing.T) (http.Handler, huma.API, *fakeStore) {
	t.Helper()
	store := newFakeStore()
	var api huma.API
	store.fs = &fakeStreams{}
	h := routerFor(t, Deps{
		Store: store, PlaybackURL: testPlaybackURL, StreamState: store.streamState,
		Streams: store.fs, Limits: Limits{MaxCameras: 7, CamerasPerDay: 2},
		CatalogChanged: func(context.Context) { store.changes++ },
	}, &api)
	return h, api, store
}

// routerFor mounts v1 with the given dependencies; apiOut, if given, receives
// the API so a test can read the spec.
func routerFor(t *testing.T, d Deps, apiOut ...*huma.API) http.Handler {
	t.Helper()
	r := chi.NewRouter()
	r.Use(mw.RequestID)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			if u := r.Header.Get("X-Test-User"); u != "" {
				ctx = context.WithValue(ctx, mw.UserIDKey, u)
				ctx = mw.WithScopes(ctx, r.Header.Get("X-Test-Scopes"))
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	})
	r.Route("/v1", func(r chi.Router) {
		api := Mount(r, d)
		for _, out := range apiOut {
			*out = api
		}
	})
	return r
}

func do(t *testing.T, h http.Handler, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) ErrorBody {
	t.Helper()
	var e struct {
		Error ErrorBody `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
		t.Fatalf("error body is not the envelope: %v (%s)", err, rec.Body.String())
	}
	if e.Error.RequestID == "" || e.Error.RequestID != rec.Header().Get(mw.RequestIDHeader) {
		t.Fatalf("request id: body %q, header %q", e.Error.RequestID, rec.Header().Get(mw.RequestIDHeader))
	}
	return e.Error
}

func TestSpecIsServedWithoutACredential(t *testing.T) {
	h, _ := testRouter(t)
	rec := do(t, h, http.MethodGet, "/v1/openapi.json", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var spec struct {
		OpenAPI string `json:"openapi"`
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
		Paths map[string]map[string]struct {
			OperationID string                `json:"operationId"`
			Security    []map[string][]string `json:"security"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.HasPrefix(spec.OpenAPI, "3.1") {
		t.Fatalf("openapi = %q, want 3.1.x", spec.OpenAPI)
	}
	if len(spec.Servers) != 1 || spec.Servers[0].URL != PublicPath {
		t.Fatalf("servers = %+v, want %s", spec.Servers, PublicPath)
	}
	if spec.Paths["/credential"]["get"].OperationID != "get-credential" {
		t.Fatalf("get-credential missing from the spec: %+v", spec.Paths)
	}
	if strings.Contains(rec.Body.String(), "$schema") {
		t.Fatal("spec carries $schema links; they were meant to be off")
	}
}

func TestCredential(t *testing.T) {
	h, _ := testRouter(t)

	rec := do(t, h, http.MethodGet, "/v1/credential", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no credential: status = %d, want 401", rec.Code)
	}
	if e := decodeError(t, rec); e.Code != "unauthorized" {
		t.Fatalf("code = %q, want unauthorized", e.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("error Content-Type = %q", ct)
	}

	rec = do(t, h, http.MethodGet, "/v1/credential", map[string]string{"X-Test-User": "user-1", "X-Test-Scopes": "openid admin"})
	if rec.Code != http.StatusOK {
		t.Fatalf("signed in: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Kind   string `json:"kind"`
		UserID string `json:"user_id"`
		Admin  bool   `json:"admin"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Kind != "session" || body.UserID != "user-1" || !body.Admin {
		t.Fatalf("body = %+v", body)
	}
	if strings.Contains(rec.Body.String(), "$schema") {
		t.Fatal("response carries a $schema link")
	}
}

func TestUnknownPathsUseTheEnvelope(t *testing.T) {
	h, _ := testRouter(t)
	rec := do(t, h, http.MethodGet, "/v1/nope", nil)
	if rec.Code != http.StatusNotFound || decodeError(t, rec).Code != "not_found" {
		t.Fatalf("unknown path: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(t, h, http.MethodDelete, "/v1/credential", map[string]string{"X-Test-User": "user-1"})
	if rec.Code != http.StatusMethodNotAllowed || decodeError(t, rec).Code != "method_not_allowed" {
		t.Fatalf("wrong method: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAdminScopeNeedsStaff(t *testing.T) {
	tok := &Principal{Kind: "token", AccountID: 1, Scopes: []string{"read:cameras"}}
	if !tok.allows([]string{"read:cameras"}) || !tok.allows(nil) {
		t.Fatal("a token was refused a scope it holds")
	}
	if tok.allows([]string{"read:cameras", "write:cameras"}) {
		t.Fatal("a token passed a scope it does not hold")
	}
	if (&Principal{Kind: "token", Admin: true, Scopes: []string{ScopeAdmin}}).allows([]string{ScopeAdmin}) {
		t.Fatal("a token passed the admin scope")
	}
	p := &Principal{Kind: "session", UserID: "u"}
	if p.allows([]string{ScopeAdmin}) {
		t.Fatal("a non-staff session passed the admin scope")
	}
	if !p.allows([]string{"read:cameras"}) || !p.allows(nil) {
		t.Fatal("a session was refused a non-admin scope")
	}
	if !(&Principal{Kind: "session", Admin: true}).allows([]string{ScopeAdmin}) {
		t.Fatal("staff was refused the admin scope")
	}
}

func TestInternalErrorsHideTheCause(t *testing.T) {
	e := newError("req_x", http.StatusInternalServerError, `pq: relation "videos" does not exist`).(*ErrorResponse)
	if e.Err.Message != "internal error" || e.Err.Code != "internal" || len(e.Err.Fields) != 0 {
		t.Fatalf("500 body = %+v", e.Err)
	}
}

// Every operation in the spec must demand a credential unless it is named in
// openOperations, and every route chi serves under /v1 must be in the spec:
// nothing undocumented, nothing accidentally open.
func TestEveryOperationIsDocumentedAndGuarded(t *testing.T) {
	r := chi.NewRouter()
	var api huma.API
	r.Route("/v1", func(r chi.Router) { api = Mount(r, Deps{Store: newFakeStore()}) })
	spec := api.OpenAPI()

	documented := map[string]bool{}
	for path, item := range spec.Paths {
		for method, op := range map[string]*huma.Operation{
			http.MethodGet: item.Get, http.MethodPost: item.Post, http.MethodPut: item.Put,
			http.MethodPatch: item.Patch, http.MethodDelete: item.Delete,
		} {
			if op == nil {
				continue
			}
			documented[method+" /v1"+path] = true
			guarded := false
			for _, alt := range op.Security {
				if _, ok := alt[securityScheme]; ok {
					guarded = true
				}
			}
			if !guarded && !openOperations[op.OperationID] {
				t.Errorf("%s %s (%s) needs no credential and is not in openOperations", method, path, op.OperationID)
			}
			if len(op.Tags) > 0 && !slices.ContainsFunc(spec.Tags, func(t *huma.Tag) bool { return t.Name == op.Tags[0] }) {
				t.Errorf("%s %s has tag %q, which is not in the spec's tag list (api.go)", method, path, op.Tags[0])
			}
			if op.OperationID == "" || op.Summary == "" || len(op.Tags) == 0 {
				t.Errorf("%s %s is missing an operation id, a summary or a tag", method, path)
			}
		}
	}

	err := chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.TrimSuffix(route, "/")
		if strings.HasPrefix(route, "/v1/openapi") || route == "/v1/mcp" { // the connector checks credentials itself: mcp_test.go
			return nil
		}
		if !documented[method+" "+route] {
			t.Errorf("%s %s is served but not in the spec", method, route)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(documented) == 0 {
		t.Fatal("the spec has no operations")
	}
}
