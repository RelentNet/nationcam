package apiv1

import "github.com/danielgtaylor/huma/v2"

// Member data must never be kept by a browser or a shared cache, whether the
// answer is the reading or a refusal (a 401, 403, 404, 422 or 503 can still
// tell a cache something about a private location). memberCacheRule is the
// one place that says which operations are member data and what
// Cache-Control they carry; memberCache sets it on the response before
// anything else runs, so every answer of those operations carries it. A
// handler's own Cache-Control output field, where it has one, writes the
// same value again on success.

// memberCacheRules: every operation tagged "Site conditions" is
// `private, no-store` unless listed here.
var memberCacheRules = map[string]func(huma.Context) string{
	"get-location-lightning":          func(huma.Context) string { return "no-store" },
	"list-location-lightning-strikes": func(huma.Context) string { return "no-store" },
	"get-camera-frame-conditions":     func(huma.Context) string { return sitePrivateCache },
	// The frame list is unchanged without include=conditions; with it, it
	// carries stored conditions and is member data like the single frame's.
	"list-camera-frames": func(ctx huma.Context) string {
		if ctx.Query("include") == "conditions" {
			return sitePrivateCache
		}
		return ""
	},
}

// memberCacheRule is the Cache-Control an operation's every response must
// carry, or "" for none.
func memberCacheRule(ctx huma.Context) string {
	op := ctx.Operation()
	if op == nil {
		return ""
	}
	if rule, ok := memberCacheRules[op.OperationID]; ok {
		return rule(ctx)
	}
	for _, t := range op.Tags {
		if t == tagSite {
			return sitePrivateCache
		}
	}
	return ""
}

// memberCache is registered ahead of authorize, so a refused credential is
// covered too.
func memberCache(ctx huma.Context, next func(huma.Context)) {
	if v := memberCacheRule(ctx); v != "" {
		ctx.SetHeader("Cache-Control", v)
	}
	next(ctx)
}
