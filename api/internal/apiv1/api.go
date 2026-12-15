// Package apiv1 is the versioned, documented API (DAN-584). Every operation
// is registered as a typed value; the OpenAPI 3.1 document, request checking,
// the error shape and the scope check all come from those values, so the
// documentation cannot drift from what the server runs.
//
// Conventions: docs/api-v1-conventions.md.
package apiv1

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/brandon-relentnet/nationcam/api/internal/analytics"
	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// Version is the API's own version, shown in the spec.
const Version = "1.0.0"

// PublicPath is where the outside world reaches this API: the web server
// proxies /api/* to this process, which serves it at /v1.
const PublicPath = "/api/v1"

// Deps is what the v1 API needs from the rest of the server.
type Deps struct {
	Store Store

	// PlaybackURL turns a camera's stored source into the address a player
	// uses. nil leaves the stored source as it is.
	PlaybackURL func(cameraID int32, src string) string

	// StreamState asks the streaming server whether a running camera is
	// sending video: "live", "offline" or "unknown". nil when there is no
	// streaming server to ask; cameras that should be running are then
	// "unknown".
	StreamState func(ctx context.Context, streamID string, cameraID int32) string

	// Streams starts, stops and removes camera streams. nil when there is no
	// streaming server.
	Streams Streams

	// Limits bounds how many cameras an account may hold and add.
	Limits Limits

	// CatalogChanged is called after a camera is added, changed or removed,
	// so cached public listings are dropped. May be nil.
	CatalogChanged func(ctx context.Context)

	// RateLimits bounds how fast one credential may call the API.
	RateLimits RateLimits

	// Snapshots is the archive of stills. nil when there is none: the frame
	// lists are then empty.
	Snapshots *archive.Store

	// ArchiveStats returns what the capture job has measured per camera
	// since the server started. nil when there is no job: 503.
	ArchiveStats func() archive.StatsSnapshot

	// ArchiveUsage returns the archive's latest disk-use measurement; false
	// before the first one. nil when there is no job: 503.
	ArchiveUsage func() (archive.Usage, bool)

	// WeatherRecorder returns the weather recorder as it stands (DAN-587).
	// nil when this server has none: 503.
	WeatherRecorder func(ctx context.Context) (siteweather.Health, error)

	// WeatherBackfill fills one recorded location's weather gaps in a span
	// (DAN-577 step 5). nil when this server cannot: 503.
	WeatherBackfill func(ctx context.Context, locationID int32, from, to time.Time) (siteweather.FillResult, error)

	// Still returns a camera's latest still as a JPEG, width pixels wide (0
	// for full size), or ErrNoStill. nil when stills are not available.
	Still func(ctx context.Context, cameraID int32, width int) ([]byte, error)

	// Resize scales a JPEG down to width pixels wide.
	Resize func(jpeg []byte, width int) ([]byte, error)

	// Payments is the card-payment seam (DAN-627): the payment provider and
	// whether its prices were checked. nil, or without a provider, is "card
	// payment is not set up", the state the server ships in: the operations
	// that need the provider answer 503 and a company account a customer
	// makes is exempt with no plan, exactly like one staff make. Self-serve
	// (such an account starts unpaid and becomes useful by paying) is on
	// exactly when Payments.Ready() is: see selfServe.
	Payments *billing.Payments

	// ReturnOrigin is the website's origin the payment provider sends a
	// customer back to (BILLING_RETURN_ORIGIN). "" is DefaultReturnOrigin.
	ReturnOrigin string

	// Now is the clock billing reads an account's state by. nil is time.Now.
	Now func() time.Time

	// Notifier is told when staff freeze or reactivate an account. nil: no
	// one is told.
	Notifier billing.Notifier

	// Tx runs fn against one database transaction and commits when it
	// returns nil. The server always sets it; left nil (tests), fn runs
	// against Store directly.
	Tx func(ctx context.Context, fn func(q Store) error) error

	// Directory reads the sign-in provider's users and roles for staff. nil
	// when its management connection is not configured.
	Directory Directory

	// SiteKey is the website's own credential (SITE_API_KEY), without its
	// nc_site_ prefix. "" means the credential does not exist.
	SiteKey string

	// What the public catalogue needs from the rest of the server. Each is
	// the logic the unversioned public routes already run, so the two cannot
	// disagree; all may be nil (tests), which leaves that part out.

	// Cache keeps catalogue answers between requests. nil: nothing is kept.
	Cache Cache

	// PosterURL is the public address of a camera's latest still, or "" for
	// a camera that has none (one that is not on the streaming server).
	PosterURL func(cameraID int32, src, stillSrc string) string

	// RecordView counts one view of a public camera's page.
	RecordView func(ctx context.Context, stateSlug, locationSlug, cameraSlug string)

	// LocationFeed answers one of a public location's readings (FeedWeather,
	// FeedConditions, FeedLightning, FeedAlerts) as the unversioned route
	// does: its status and its JSON.
	LocationFeed func(ctx context.Context, feed, locationSlug string) (status int, body []byte)

	// SiteFeed answers one reading (FeedWeather, FeedConditions, FeedLightning,
	// FeedStrikes, FeedAlerts) for a location read by id, worked out for its
	// coordinates by the same code as the public routes (DAN-588). The caller
	// has already been allowed to see the location; nothing behind this takes
	// a slug. nil: 503.
	SiteFeed func(ctx context.Context, feed string, site Site) (status int, body []byte)

	// AudioStations lists the stations for a camera's player; cameraID 0
	// means no camera.
	AudioStations func(ctx context.Context, cameraID int32) []AudioStation

	// Ad picks the ad to show for a page, or nil when nothing is sold.
	Ad func(ctx context.Context, q AdQuery) (*db.ResolveAdsRow, error)

	// CheckSubmission applies the public form's rules and returns the row to
	// store, or what is wrong with it.
	CheckSubmission func(s Submission) (row db.CreateSubmissionParams, problem string)

	// SubmissionAllowed is the form's own site-wide limit; false means over
	// it. nil: no limit beyond the credential's.
	SubmissionAllowed func() bool

	// What content admin needs.

	// Content checks an ad, a field note, an event or an audio station before
	// it is written, as the unversioned routes do. A rule left nil answers 503.
	Content ContentRules

	// ContentChanged is called after a content write with the family that
	// changed (FamilyAds, ...), so cached public answers are dropped. May be nil.
	ContentChanged func(ctx context.Context, family string)

	// StreamAdmin manages streams on the streaming server directly. nil when
	// there is no streaming server.
	StreamAdmin StreamAdmin

	// PersonalAccount returns the id of a person's own account, making it
	// (with them as its admin) if they have none yet. nil: 503.
	PersonalAccount func(ctx context.Context, userID string) (int32, error)

	// Analytics returns the staff analytics report (Postgres ad/business
	// counts plus Umami web traffic when configured). nil: 503.
	Analytics func(ctx context.Context, days int) (*analytics.Report, error)
}

// Mount registers the v1 API on r, which must be the router for the /v1
// prefix, and returns it so tests can inspect the spec.
func Mount(r chi.Router, d Deps) huma.API {
	store := d.Store
	if d.Tx == nil {
		d.Tx = func(_ context.Context, fn func(q Store) error) error { return fn(store) }
	}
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
		"Every operation needs a credential; this document itself does not. " +
		"Each credential has a per-minute request limit: every response carries RateLimit-Limit, RateLimit-Remaining and RateLimit-Reset (seconds), " +
		"and a request over the limit answers 429 with Retry-After."
	cfg.Servers = []*huma.Server{{URL: PublicPath}}
	// The order here is the order the developers page lists the groups in.
	cfg.Tags = []*huma.Tag{
		{Name: "Credential", Description: "Check what a token or session is."},
		{Name: "Cameras", Description: "An account's cameras: list, read, add, edit, pause, resume, delete, and whether each is sending video."},
		{Name: "Locations", Description: "The places cameras are grouped under, and the states they are in."},
		{Name: "Archive", Description: "Stills: the latest frame of a camera and the frames kept from earlier."},
		{Name: "Site conditions", Description: "Weather, satellite-detected lightning and National Weather Service alerts at an account's own locations, private ones included, by location id. The lightning data is informational only: not a certified safety system."},
		{Name: "Accounts", Description: "The accounts a credential can reach, and the plans an account can be on."},
		{Name: "Billing", Description: "Where an account stands with its payments: in service, past due, frozen or ended. Members read it; an account's admin starts and manages a card payment where the server takes them; NationCam staff change everything else. Sign-in only, except get-billing-config (any credential) and the payment provider's own webhook."},
		{Name: "Members", Description: "Who belongs to an account, what they may see, and invitations."},
		{Name: "Tokens", Description: "An account's API tokens. Creating and revoking is done by a signed-in admin."},
		{Name: "Webhooks", Description: "Addresses that are told when something changes."},
		{Name: "Catalogue", Description: "The public catalogue: what nationcam.com shows everyone. Public cameras, locations and states by slug, with weather, field notes, events, ads and the contact form. Any credential may call these; no scope is needed."},
		{Name: "Staff", Description: "What only NationCam staff do: review, visibility, accounts, every camera and location, and who can sign in. Sign-in only; no token can call these."},
		{Name: "Content", Description: "What NationCam staff publish around the cameras: ads, field notes, events and audio stations, the inbox of public forms, and streams on the streaming server. Sign-in only; no token can call these."},
	}
	cfg.OpenAPIPath = "/openapi" // serves /openapi.json and /openapi.yaml
	cfg.DocsPath = ""            // the developers page lives in the web app
	cfg.SchemasPath = ""
	cfg.CreateHooks = nil // no "$schema" links in response bodies
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		securityScheme: {
			Type:        "http",
			Scheme:      "bearer",
			Description: "An account API token, or the session of a signed-in person. (The NationCam website has a credential of its own, which reaches only the Catalogue operations.) Sent as `Authorization: Bearer …`. A token is a server-side secret: never put one in a browser or a URL.",
		},
	}

	api := humachi.New(r, cfg)
	api.UseMiddleware(memberCache) // before authorize: a refusal is covered too
	api.UseMiddleware(authorize(api, store, d.RateLimits, d.SiteKey))

	registerCredential(api)
	registerTokens(api, store)
	registerCameras(api, d)
	registerCameraWrites(api, d)
	registerLocations(api, d)
	registerMembers(api, d)
	registerPlans(api)
	registerArchive(api, d)
	registerFrameConditions(api, d)
	registerWebhooks(api, d)
	registerStaff(api, d)
	registerCapture(api, d)
	registerWeatherRecorder(api, d)
	registerWeatherBackfill(api, d)
	registerSiteConditions(api, d)
	registerStaffAccounts(api, d)
	registerBilling(api, d)
	registerPayments(api, d)
	registerStaffCatalog(api, d)
	registerStaffUsers(api, d)
	registerStaffAnalytics(api, d)
	registerCatalogue(api, d)
	registerCatalogueContent(api, d)
	registerContent(api, d)
	// Say in the document which operations only a signed-in person can call,
	// so the developers page does not offer them to token holders.
	for _, item := range api.OpenAPI().Paths {
		for _, op := range []*huma.Operation{item.Get, item.Post, item.Put, item.Patch, item.Delete} {
			if op != nil && op.Metadata["session_only"] == true {
				if op.Extensions == nil {
					op.Extensions = map[string]any{}
				}
				op.Extensions["x-session-only"] = true
			}
			// And which ones a sign-in session is not rate-limited on.
			if op != nil && op.Metadata[metaSessionUncounted] == true {
				if op.Extensions == nil {
					op.Extensions = map[string]any{}
				}
				op.Extensions["x-session-uncounted"] = true
			}
		}
	}
	registerMCP(r, api)
	return api
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
