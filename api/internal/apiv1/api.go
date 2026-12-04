// Package apiv1 is the versioned, documented API (DAN-584). Every operation
// is registered as a typed value; the OpenAPI 3.1 document, request checking,
// the error shape and the scope check all come from those values, so the
// documentation cannot drift from what the server runs.
//
// Conventions: docs/api-v1-conventions.md.
package apiv1

import (
	"encoding/json"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

// Version is the API's own version, shown in the spec.
const Version = "1.0.0"

// PublicPath is where the outside world reaches this API: the web server
// proxies /api/* to this process, which serves it at /v1.
const PublicPath = "/api/v1"

// Mount registers the v1 API on r, which must be the router for the /v1
// prefix, and returns it so tests can inspect the spec.
func Mount(r chi.Router, store Store) huma.API {
	installErrors()

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeRawError(w, r, http.StatusNotFound, "no such operation")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeRawError(w, r, http.StatusMethodNotAllowed, "this path does not support that method")
	})

	cfg := huma.DefaultConfig("NationCam API", Version)
	cfg.Info.Description = "Everything the NationCam interface does, as an API. " +
		"JSON bodies, times in ISO 8601 UTC, an X-Request-Id on every response. " +
		"Every operation needs a credential; this document itself does not."
	cfg.Servers = []*huma.Server{{URL: PublicPath}}
	cfg.OpenAPIPath = "/openapi" // serves /openapi.json and /openapi.yaml
	cfg.DocsPath = ""            // the developers page lives in the web app
	cfg.SchemasPath = ""
	cfg.CreateHooks = nil // no "$schema" links in response bodies
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		securityScheme: {
			Type:        "http",
			Scheme:      "bearer",
			Description: "An account API token, or the session of a signed-in person. Sent as `Authorization: Bearer …`. A token is a server-side secret: never put one in a browser or a URL.",
		},
	}

	api := humachi.New(r, cfg)
	api.UseMiddleware(authorize(api, store))

	registerCredential(api)
	registerTokens(api, store)
	return api
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
