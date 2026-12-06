package apiv1

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Rate limits (docs/api-v1-conventions.md). One fixed window per credential:
// a token is counted on its own, a signed-in person on their own, and the
// website per visitor. The spec itself is not counted.
const (
	rateWindow = time.Minute

	// DefaultTokenRate is how many requests one API token may make a minute.
	DefaultTokenRate = 120
	// DefaultSessionRate is the same for a signed-in person. It is higher
	// because one screen of the web app makes many calls.
	DefaultSessionRate = 600
	// DefaultSiteRate is how many requests the website may make a minute for
	// one visitor. The website's credential is one key shared by every page
	// view, so it is counted per visitor, not per credential. One server-
	// rendered page makes 6 to 15 catalogue calls, so this is 120 or more
	// pages a minute from one address: room for a search crawler, which reads
	// around 30. SITE_RATE_LIMIT changes it.
	DefaultSiteRate = 1800

	// sharedSiteFactor is how many visitors' worth of requests the website
	// may make a minute when it names no visitor. Those requests all land in
	// one bucket (a proxy that sends no address header puts every render
	// there), so at one visitor's allowance a single busy minute would
	// throttle the whole site.
	sharedSiteFactor = 10
)

// metaSessionUncounted marks an operation that a sign-in session may call
// without it counting against the session's requests a minute. It is for the
// two operations that answer one image: a screen of the web app (the member
// still viewer, the Overwatch wall) asks for one per thumbnail, which would
// spend the allowance on pictures. The credential and the camera check still
// apply, and an account token is counted as for any other operation.
const metaSessionUncounted = "session_uncounted"

// counted reports whether this call by this principal counts against its
// limit. It reads the operation's metadata, never its path.
func counted(op *huma.Operation, p *Principal) bool {
	return !(p.Kind == "session" && op != nil && op.Metadata[metaSessionUncounted] == true)
}

// RateLimits configures the per-credential limits. A zero rate uses the
// default; Hit nil turns limiting off (tests, or no Redis).
type RateLimits struct {
	TokenPerMinute   int
	SessionPerMinute int
	SitePerMinute    int // per visitor

	// Hit counts one request in the current window for key and returns the
	// window's count so far. Backed by Redis so the count holds across
	// restarts and instances.
	Hit func(ctx context.Context, key string, window time.Duration, now time.Time) (int64, error)

	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

func (r RateLimits) limitFor(p *Principal) (key string, limit int) {
	if p.Kind == kindSite {
		limit = r.SitePerMinute
		if limit == 0 {
			limit = DefaultSiteRate
		}
		if p.Visitor == sharedVisitor {
			limit *= sharedSiteFactor
		}
		return "v1:rate:s:" + p.Visitor, limit
	}
	if p.Kind == "token" {
		limit = r.TokenPerMinute
		if limit == 0 {
			limit = DefaultTokenRate
		}
		return fmt.Sprintf("v1:rate:t:%d", p.TokenID), limit
	}
	limit = r.SessionPerMinute
	if limit == 0 {
		limit = DefaultSessionRate
	}
	return "v1:rate:u:" + p.UserID, limit
}

// allow counts this request and sets the RateLimit headers. It reports false
// when the caller is over the limit. If the counter cannot be reached the
// request is let through: a Redis outage must not take the API down with it.
func (r RateLimits) allow(ctx huma.Context, p *Principal) bool {
	if r.Hit == nil {
		return true
	}
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	key, limit := r.limitFor(p)
	n, err := r.Hit(ctx.Context(), key, rateWindow, now)
	if err != nil {
		slog.Warn("v1 rate limit: counter unavailable, letting the request through", "error", err)
		return true
	}
	reset := int(rateWindow.Seconds()) - int(now.Unix()%int64(rateWindow.Seconds()))
	remaining := limit - int(n)
	if remaining < 0 {
		remaining = 0
	}
	ctx.SetHeader("RateLimit-Limit", strconv.Itoa(limit))
	ctx.SetHeader("RateLimit-Remaining", strconv.Itoa(remaining))
	ctx.SetHeader("RateLimit-Reset", strconv.Itoa(reset))
	if int(n) > limit {
		ctx.SetHeader("Retry-After", strconv.Itoa(reset))
		return false
	}
	return true
}
