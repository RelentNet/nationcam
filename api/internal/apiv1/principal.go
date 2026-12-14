package apiv1

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
)

// securityScheme is the name of the one credential scheme in the spec.
const securityScheme = "credential"

// ScopeAdmin is NationCam staff. Sign-in only: no token can hold it.
const ScopeAdmin = "admin"

// TokenScopes are the scopes an account token may hold, in the order the
// documentation lists them. Some name operations that are not built yet; a
// token can be issued with them now and gains those operations as they ship.
var TokenScopes = []string{
	"read:cameras", "write:cameras",
	"read:locations", "write:locations",
	"read:archive",
	"read:weather",
	"read:members", "write:members",
	"read:tokens",
	"read:webhooks", "write:webhooks",
}

// Principal is who is calling, whatever they presented. Operations and the
// scope check read this and nothing else, so the sign-in provider can change
// without touching them.
type Principal struct {
	Kind      string   // "session" (a signed-in person), "token" (an account API token) or "site" (the website itself)
	UserID    string   // the signed-in person; empty for a token and for the website
	Admin     bool     // NationCam staff; only ever true for a session
	AccountID int32    // the token's account; 0 otherwise
	TokenID   int32    // 0 unless a token
	Scopes    []string // the token's scopes; nil otherwise
	Visitor   string   // for the website: whose page view this request is for, as the web server reported it
}

// The website's own credential (docs/api-v1-conventions.md, "Catalogue").
const (
	kindSite = "site"

	// siteVisitorHeader is where the web server says which visitor a request
	// is for. It is read only together with the website's credential.
	siteVisitorHeader = "X-Site-Visitor"

	// sharedVisitor is the bucket for website requests that name no visitor.
	// It is every such request at once, so it gets sharedSiteFactor times
	// one visitor's allowance (ratelimit.go).
	sharedVisitor = "shared"

	// maxVisitorLen bounds what is kept of the visitor value: it becomes part
	// of a counter's key.
	maxVisitorLen = 64
)

// Tags the credential check knows by name.
const (
	tagCredential = "Credential"
	tagCatalogue  = "Catalogue"
)

// siteVisitor tidies the visitor value the web server sent. No value means
// the shared bucket, which has ten times the per-visitor allowance.
func siteVisitor(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return sharedVisitor
	}
	if len(v) > maxVisitorLen {
		// Keep the key short without merging different long values.
		return hashToken(v)[:maxVisitorLen]
	}
	return v
}

// mayCall reports whether the principal may call an operation with these tags
// and scopes. The website's credential reaches the catalogue and the
// credential check and nothing else, whatever the operation needs; everyone
// else is decided by scope.
func (p *Principal) mayCall(tags, scopes []string) bool {
	if p.Kind == kindSite {
		return slices.Contains(tags, tagCatalogue) || slices.Contains(tags, tagCredential)
	}
	return p.allows(scopes)
}

// allows reports whether the principal may call an operation that needs the
// given scopes.
//
// A token must hold every scope, and can never pass admin. A session is a
// person using the interface: what they may do to an account is decided by
// their membership, inside the operation, exactly as today, so at this layer
// a session passes every scope but admin.
func (p *Principal) allows(scopes []string) bool {
	if slices.Contains(scopes, ScopeAdmin) {
		return p.Kind == "session" && p.Admin
	}
	if p.Kind == kindSite {
		return len(scopes) == 0
	}
	if p.Kind == "token" {
		for _, s := range scopes {
			if !slices.Contains(p.Scopes, s) {
				return false
			}
		}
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

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// touchEvery bounds how often a token's last-used time is written.
const touchEvery = time.Minute

type principalKey struct{}

// authorize enforces what each operation declared with requires. siteKey is
// the website's credential without its prefix; "" means there is none.
func authorize(api huma.API, store Store, limits RateLimits, siteKey string) func(huma.Context, func(huma.Context)) {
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

		var p *Principal
		bearer, _ := strings.CutPrefix(ctx.Header("Authorization"), "Bearer ")
		switch {
		case strings.HasPrefix(bearer, mw.SiteKeyPrefix):
			// Compared in constant time, so a wrong key does not say how
			// much of it was right. With no key configured the credential
			// does not exist.
			given := strings.TrimPrefix(bearer, mw.SiteKeyPrefix)
			if siteKey != "" && subtle.ConstantTimeCompare([]byte(given), []byte(siteKey)) == 1 {
				p = &Principal{Kind: kindSite, Visitor: siteVisitor(ctx.Header(siteVisitorHeader))}
			}
		case strings.HasPrefix(bearer, mw.APITokenPrefix):
			row, err := store.GetLiveAPITokenByHash(ctx.Context(), hashToken(bearer))
			switch {
			case isNotFound(err):
				// Unknown, revoked, expired, or the account lost API access:
				// one answer for all, so nothing is learned by probing.
			case err != nil:
				huma.WriteErr(api, ctx, http.StatusInternalServerError, "token lookup failed", err)
				return
			default:
				p = &Principal{Kind: "token", AccountID: row.AccountID, TokenID: row.TokenID, Scopes: row.Scopes}
				if !row.LastUsedAt.Valid || time.Since(row.LastUsedAt.Time) > touchEvery {
					if err := store.TouchAPIToken(ctx.Context(), row.TokenID); err != nil {
						slog.Warn("api token: could not record use", "token_id", row.TokenID, "error", err)
					}
				}
			}
		default:
			if id := mw.UserID(ctx.Context()); id != "" {
				p = &Principal{Kind: "session", UserID: id, Admin: mw.IsAdmin(ctx.Context())}
			}
		}

		if p == nil {
			ctx.SetHeader("WWW-Authenticate", "Bearer")
			huma.WriteErr(api, ctx, http.StatusUnauthorized, "a valid credential is required")
			return
		}
		if !p.mayCall(ctx.Operation().Tags, scopes) {
			msg := "this credential does not have the scope this operation needs"
			if p.Kind == kindSite {
				msg = "the website's credential can call only the catalogue operations"
			}
			huma.WriteErr(api, ctx, http.StatusForbidden, msg)
			return
		}
		if counted(ctx.Operation(), p) && !limits.allow(ctx, p) {
			huma.WriteErr(api, ctx, http.StatusTooManyRequests, "too many requests: this credential is over its limit for the minute; see the RateLimit headers")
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

// fail is how an operation returns an error: the envelope, with the request
// id of this request.
func fail(ctx context.Context, status int, msg string, errs ...error) error {
	return newError(mw.RequestIDFrom(ctx), status, msg, errs...)
}
