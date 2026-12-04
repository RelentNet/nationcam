package apiv1

import (
	"context"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
)

// securityScheme is the name of the one credential scheme in the spec.
const securityScheme = "credential"

// ScopeAdmin is NationCam staff. Sign-in only.
const ScopeAdmin = "admin"

// Principal is who is calling, whatever they presented. Handlers and the
// scope check read this and nothing else, so adding API tokens (or changing
// the sign-in provider) changes only how a Principal is made.
type Principal struct {
	Kind   string // "session" today; "token" once account tokens exist
	UserID string // the signed-in person; empty for a token
	Admin  bool   // NationCam staff
}

// principalFrom reads the caller from what the Authenticate middleware put in
// the context. It returns nil for a request with no valid credential.
func principalFrom(ctx context.Context) *Principal {
	id := mw.UserID(ctx)
	if id == "" {
		return nil
	}
	return &Principal{Kind: "session", UserID: id, Admin: mw.IsAdmin(ctx)}
}

// allows reports whether the principal may call an operation that needs the
// given scopes. A session is a person using the interface: what they may do
// to an account is decided by their membership, inside the operation, exactly
// as today, so at this layer a session passes every scope but admin.
func (p *Principal) allows(scopes []string) bool {
	if slices.Contains(scopes, ScopeAdmin) {
		return p.Admin
	}
	return true
}

// requires marks an operation as needing a credential with these scopes. An
// operation with no scopes still needs a credential; only operations that
// never call requires are open, and the router test lists those by name.
func requires(scopes ...string) []map[string][]string {
	if scopes == nil {
		scopes = []string{}
	}
	return []map[string][]string{{securityScheme: scopes}}
}

type principalKey struct{}

// authorize enforces what each operation declared with requires.
func authorize(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		var scopes []string
		needs := false
		for _, alt := range ctx.Operation().Security {
			if s, ok := alt[securityScheme]; ok {
				needs, scopes = true, s
			}
		}
		if !needs {
			next(ctx)
			return
		}
		p := principalFrom(ctx.Context())
		if p == nil {
			ctx.SetHeader("WWW-Authenticate", "Bearer")
			huma.WriteErr(api, ctx, http.StatusUnauthorized, "a valid credential is required")
			return
		}
		if !p.allows(scopes) {
			huma.WriteErr(api, ctx, http.StatusForbidden, "this credential does not have the scope this operation needs")
			return
		}
		next(huma.WithValue(ctx, principalKey{}, p))
	}
}

// caller returns the principal authorize attached. It is never nil inside an
// operation registered with requires.
func caller(ctx context.Context) *Principal {
	p, _ := ctx.Value(principalKey{}).(*Principal)
	return p
}
