package handler

import (
	"context"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/analytics"
	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
	"github.com/brandon-relentnet/nationcam/api/internal/logtoadmin"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// v1StillClient fetches stills for /api/v1; one client so its connections
// are reused.
var v1StillClient = NewSnapshotClient()

// NewRouter builds the Chi router with all routes and middleware.
// rc may be nil if Restreamer is not configured (stream routes are not mounted).
// proxyExtraHosts are hosts the stream proxy may fetch from in addition to
// video sources stored in the database (e.g. the Restreamer host).
// la may be nil if the Logto M2M app is not configured (/admin/* routes are
// not mounted); opsAPIKey is the ops key accepted alongside a Logto sign-in
// for those routes (empty disables the key, leaving only Logto sign-in).
// lightningStore may be nil (LIGHTNING_ENABLED=false) — the route still
// mounts and answers 503.
// siteAPIKey is the website's own /api/v1 credential (SITE_API_KEY, without
// its nc_site_ prefix); empty means that credential does not exist.
// siteRatePerMinute is that credential's allowance per visitor
// (SITE_RATE_LIMIT; 0 uses apiv1.DefaultSiteRate).
// legacyRoutes false (LEGACY_ROUTES=off) makes every deprecated unversioned
// JSON route answer 410; media and /v1 are not affected (legacy.go).
// archiveStats is the capture job's per-camera counters, read by the staff
// API; nil (tests) reads as empty.
// payments is the card-payment seam (DAN-627); nil means card payment is not
// set up, the state the server ships in. billingReturnOrigin is the website's
// origin the payment provider sends customers back to ("" for the default).
// weatherRecorder is the weather recorder as staff see it (DAN-587); nil
// (tests) makes that operation answer 503. weatherBackfill is its staff gap
// fill of one location (DAN-577 step 5); nil answers 503 the same way.
func NewRouter(pool *pgxpool.Pool, c *cache.Cache, auth *mw.Auth, corsOrigins []string, rc *restreamer.Client, streamerAPIKey string, proxyExtraHosts []string, azuracastURL string, uploadsDir string, snapshots *archive.Store, la *logtoadmin.Client, opsAPIKey string, lightningStore *lightning.Store, siteAPIKey string, siteRatePerMinute int, legacyRoutes bool, archiveStats *archive.Stats, archiveUsage *archive.UsageTracker, payments *billing.Payments, billingReturnOrigin string, weatherRecorder func(context.Context) (siteweather.Health, error), weatherBackfill func(ctx context.Context, locationID int32, from, to time.Time) (siteweather.FillResult, error), analyticsSvc *analytics.Service) *chi.Mux {
	r := chi.NewRouter()

	// Global middleware.
	// RequestID is first so the id is on every response, including ones the
	// later middleware writes, and in the request log line.
	r.Use(mw.RequestID)
	r.Use(mw.Logger)
	r.Use(mw.ReportErrors)
	r.Use(mw.CORS(corsOrigins))
	r.Use(auth.Authenticate)
	// Marks the unversioned JSON routes deprecated (and, switched off, answers
	// 410 for them). Last, so everything above behaves as it always has.
	r.Use(deprecatedRoutes(legacyRoutes))

	// After a camera or a location changes account or visibility, a stream a
	// billing freeze had stopped is started if the camera is now in service
	// (DAN-627): see billing.Syncer.
	follow := streamsFollow(pool, rc)

	// Health.
	r.Get("/health", Health(pool, c))

	// The versioned, documented API (DAN-584). Everything below this block is
	// the unversioned surface: media, which stays, and the JSON routes, which
	// are deprecated (legacy.go). New operations go in apiv1, not here.
	// The public form's limiter is made here because /v1's catalogue shares
	// it with POST /submissions below: one budget, whichever route is used.
	// ponytail: NewRateLimiter is a global (not per-IP) window, matching the
	// streams limiter. Ceiling: one abuser can exhaust the shared budget for
	// everyone. Add a per-IP limiter if public spam becomes a problem.
	submitRL := mw.NewRateLimiter(30, time.Minute)

	r.Route("/v1", func(r chi.Router) {
		apiv1.Mount(r, v1Catalogue(apiv1.Deps{
			Store:       db.New(pool),
			PlaybackURL: hlsPublicSrc,
			StreamState: streamStateProber(rc, time.Now),
			Streams:     v1Streams(rc),
			Limits:      ownerLimits,
			// Card payment (DAN-627, the payment step). nil until the
			// STRIPE_* settings are all there: a company account a customer
			// makes is then not billed, like one staff make. With a provider
			// whose prices were checked, it starts unpaid and pays by card.
			Payments:        payments,
			ReturnOrigin:    billingReturnOrigin,
			CatalogChanged:  func(ctx context.Context) { invalidateCatalog(ctx, c) },
			Tx:              v1Tx(pool),
			Notifier:        billing.LogNotifier{Q: db.New(pool)},
			RateLimits:      apiv1.RateLimits{SitePerMinute: siteRatePerMinute, Hit: v1RateCounter(c)},
			Snapshots:       snapshots,
			ArchiveStats:    archiveStats.Snapshot,
			ArchiveUsage:    archiveUsage.Get,
			WeatherRecorder: weatherRecorder,
			WeatherBackfill: weatherBackfill,
			Directory:       v1Directory(la, c),
			Resize:          resizeJPEG,
			Still: func(ctx context.Context, id int32, width int) ([]byte, error) {
				img, err := privateStill(ctx, pgHLSStore{pool}, c, v1StillClient, id, width)
				return []byte(img), err
			},
			SiteKey:        siteAPIKey,
			Content:        v1ContentRules(),
			ContentChanged: v1ContentChanged(c),
			StreamAdmin:    v1StreamAdmin(rc),
			PersonalAccount: func(ctx context.Context, userID string) (int32, error) {
				return ensurePersonalAccount(ctx, newOwnerStore(pool), userID)
			},
			Analytics: func() func(ctx context.Context, days int) (*analytics.Report, error) {
				if analyticsSvc == nil {
					return nil
				}
				return analyticsSvc.Report
			}(),
		}, pool, c, azuracastURL, lightningStore, submitRL))
	})

	// States.
	r.Get("/states", ListStates(pool, c))
	r.Get("/states/{slug}", GetState(pool, c))
	r.With(mw.RequireAdmin).Post("/states", CreateState(pool, c))
	r.With(mw.RequireAdmin).Put("/states/{id}", UpdateState(pool, c))
	r.With(mw.RequireAdmin).Delete("/states/{slug}", DeleteState(pool, c))
	r.With(mw.RequireAdmin).Get("/states/paginated", ListStatesPaginated(pool, c))

	// Sublocations.
	r.Get("/states/{slug}/sublocations", ListSublocationsByState(pool, c))
	r.Get("/sublocations/{slug}", GetSublocation(pool, c))
	r.Get("/sublocations/{slug}/weather", GetWeather(pool, c))
	r.Get("/sublocations/{slug}/conditions", GetConditions(pool, c))
	r.With(mw.RequireAdmin).Post("/sublocations", CreateSublocation(pool, c))
	r.With(mw.RequireAdmin).Put("/sublocations/{id}", UpdateSublocation(pool, c))
	r.With(mw.RequireAdmin).Delete("/sublocations/{id}", DeleteSublocation(pool, c))
	r.With(mw.RequireAdmin).Get("/sublocations/paginated", ListSublocationsPaginated(pool, c))

	// Videos.
	r.Get("/videos", ListVideos(pool, c))
	r.Get("/videos/{stateSlug}/{sublocationSlug}/{slug}", GetVideo(pool, c))
	r.Get("/videos/{stateSlug}/{sublocationSlug}/{slug}/snapshot.jpg", CameraSnapshot(pool, c))
	r.Get("/videos/{stateSlug}/{sublocationSlug}/{slug}/stream.m3u8", CameraStream(pool))
	r.With(mw.RequireAdmin).Post("/videos", CreateVideo(pool, c))
	r.With(mw.RequireAdmin).Put("/videos/{id}", UpdateVideo(pool, c))
	r.With(mw.RequireAdmin).Delete("/videos/{id}", DeleteVideo(pool, c))
	r.With(mw.RequireAdmin).Get("/videos/paginated", ListVideosPaginated(pool, c))

	// Uploads — host-local object storage for location branding. Serving is
	// public and read-only; uploading is admin-only.
	r.Get("/uploads/*", ServeUploads(uploadsDir).ServeHTTP)
	r.With(mw.RequireAdmin).Post("/uploads", UploadAsset(uploadsDir))

	// Stream proxy — proxies known HLS manifests/segments to bypass CORS.
	r.Get("/stream-proxy", StreamProxy(pool, proxyExtraHosts))

	// HLS proxy (DAN-241) — Restreamer manifests/segments, Referer/Origin-gated.
	hlsManifest, hlsSegment, hlsPoster := HLS(pool, c)
	r.Get("/hls/{video_id}/index.m3u8", hlsManifest)
	r.Get("/hls/{video_id}/poster.jpg", hlsPoster)
	r.Get("/hls/{video_id}/{segment}", hlsSegment)
	// DAN-242 — short-lived player token for the proxy above (never cached).
	r.Get("/videos/{id}/stream-token", HLSStreamToken(pool))

	// Audio channels — DB-backed stations (DAN-47) merged with the AzuraCast
	// station list for the player's audio picker. Returns [] (never an error)
	// when both are unset/unreachable. AudioStations does its own Redis
	// caching (keyed by ?video_id, unlike cachedHandler's fixed key) so a
	// scoped result never leaks into another camera's request.
	r.Get("/audio/stations", AudioStations(pool, c, azuracastURL))
	r.With(mw.RequireAdmin).Get("/audio/stations/all", ListAudioStations(pool))
	r.With(mw.RequireAdmin).Post("/audio/stations", CreateAudioStation(pool, c))
	r.With(mw.RequireAdmin).Put("/audio/stations/{id}", UpdateAudioStation(pool, c))
	r.With(mw.RequireAdmin).Delete("/audio/stations/{id}", DeleteAudioStation(pool, c))

	// Streams (Restreamer proxy) — only mounted if configured.
	// Accepts X-API-Key (external tools) or an admin sign-in (admin console).
	if rc != nil && streamerAPIKey != "" {
		rl := mw.NewRateLimiter(10, time.Minute)
		r.Route("/streams", func(r chi.Router) {
			r.Use(mw.RequireAPIKeyOrAdmin(streamerAPIKey))
			r.Get("/", ListStreams(rc))
			r.With(mw.RateLimit(rl)).Post("/", CreateStream(rc))
			r.Get("/{id}", GetStream(rc))
			r.Delete("/{id}", DeleteStream(rc))
			r.Post("/{id}/restart", RestartStream(rc))
		})
	}

	// Ads. /ads/next is public and on the playback hot path; the two tracking
	// endpoints are public because the viewer's player calls them directly.
	r.Get("/ads/next", AdsNext(pool, c))
	r.Get("/ads/banner", AdsBanner(pool, c))
	r.Post("/ads/{id}/impression", RecordAdImpression(pool))
	r.Get("/ads/{id}/click", RecordAdClick(pool))
	r.With(mw.RequireAdmin).Get("/ads", ListAds(pool))
	r.With(mw.RequireAdmin).Post("/ads", CreateAd(pool, c))
	r.With(mw.RequireAdmin).Put("/ads/{id}", UpdateAd(pool, c))
	r.With(mw.RequireAdmin).Delete("/ads/{id}", DeleteAd(pool, c))

	// Submissions. POST is the public contact / "Add Your Camera" form — rate
	// limited and body-capped (it is unauthenticated). Reading and marking
	// handled are admin-only. submitRL is made above, with /v1.
	r.With(mw.RateLimit(submitRL)).Post("/submissions", CreateSubmission(pool))
	r.With(mw.RequireAdmin).Get("/submissions", ListSubmissions(pool))
	r.With(mw.RequireAdmin).Patch("/submissions/{id}", UpdateSubmission(pool))

	// ── Field notes (DAN-25) ──────────────────────────────────────
	// A lightweight blog written in the dashboard, published at /notes. GET
	// endpoints are public and cached like other GETs; the scoped listings
	// (?video_id=|sublocation_id=|state_id=) back the related-notes block on a
	// camera/sublocation/state page. Admin CRUD mirrors ads.
	r.Get("/posts", ListPosts(pool, c))
	r.Get("/posts/{slug}", GetPostBySlug(pool, c))
	r.With(mw.RequireAdmin).Get("/posts/all", ListAllPosts(pool))
	r.With(mw.RequireAdmin).Post("/posts", CreatePost(pool, c))
	r.With(mw.RequireAdmin).Put("/posts/{id}", UpdatePost(pool, c))
	r.With(mw.RequireAdmin).Delete("/posts/{id}", DeletePost(pool, c))

	// ── Snapshot archive (DAN-22) ─────────────────────────────────
	// Per-camera stills captured every 15 minutes by archive.Job. The two JSON
	// listings are public and cached like other GETs; the files themselves are
	// served read-only from the snapshots volume with an immutable cache header.
	r.Get("/videos/{stateSlug}/{sublocationSlug}/{slug}/frames", ListFrames(pool, c, snapshots))
	r.Get("/videos/{stateSlug}/{sublocationSlug}/{slug}/frames/days", ListFrameDays(pool, c, snapshots))
	// A private camera's frames 404 here (DAN-205); they are served by the
	// authenticated /private/videos routes below.
	r.Get("/snapshots/*", ServeSnapshots(snapshots, VideoArchiveOwner(pool)).ServeHTTP)

	// ── Private cameras (DAN-205) ─────────────────────────────────
	// Bearer + CanViewCamera: a camera's latest still and archived frames
	// for account members and NationCam admins (any camera they can view,
	// private or not). The live stream goes through /videos/{id}/stream-token
	// and /hls like a public camera. Admins set visibility and list every
	// camera (GET /videos/paginated carries visibility).
	mountPrivateRoutes(r, pgHLSStore{pool}, c, snapshots, NewSnapshotClient())
	r.With(mw.RequireAdmin).Put("/videos/{id}/visibility", thenStreamsFollow(SetVideoVisibility(db.New(pool), c), follow))
	r.With(mw.RequireAdmin).Put("/sublocations/{id}/visibility", thenStreamsFollow(SetSublocationVisibility(db.New(pool), c), follow))
	// Camera projection (DAN-567): how a multi-sensor camera is dewarped.
	r.With(mw.RequireAdmin).Put("/videos/{id}/projection", SetVideoProjection(db.New(pool), c))

	// ── Events (DAN-27) ────────────────────────────────────────────
	// Hosts' events shown on the cameras that can watch them and on the
	// sitewide /events page. GET endpoints are public and cached like other
	// GETs; the scoped listings (?video_id=|sublocation_id=) back the
	// "Upcoming" block on a camera/sublocation page. Admin CRUD mirrors posts.
	r.Get("/events", ListEvents(pool, c))
	r.With(mw.RequireAdmin).Get("/events/all", ListAllEvents(pool))
	r.With(mw.RequireAdmin).Post("/events", CreateEvent(pool, c))
	r.With(mw.RequireAdmin).Put("/events/{id}", UpdateEvent(pool, c))
	r.With(mw.RequireAdmin).Delete("/events/{id}", DeleteEvent(pool, c))

	// ── Logto management connection (DAN-37) ───────────────────────
	// Read-only view into Logto's users/roles via a machine-to-machine app,
	// for the admin console's Users panel and for Home. Mounted only when
	// the M2M app is configured; guarded the same way as /streams —
	// RequireAPIKeyOrAdmin accepts either the ops API key or an admin
	// sign-in.
	if la != nil && la.Configured() {
		r.Route("/admin", func(r chi.Router) {
			r.Use(mw.RequireAPIKeyOrAdmin(opsAPIKey))
			r.Get("/users", AdminListUsers(la, c))
			r.Get("/users/stats", AdminUserStats(la, c))
			r.Get("/roles", AdminListRoles(la, c))
		})
	}

	// ── Lightning (DAN-34) ─────────────────────────────────────────
	// Satellite lightning status per sublocation from NOAA GOES-19 GLM,
	// evaluated per request against lightning.Job's in-memory buffer. Not
	// Redis-cached: the answer changes by the second and the store is
	// already in memory. 404 without coordinates, 503 when the feed is stale.
	r.Get("/sublocations/{slug}/lightning", GetLightning(LightningSiteFromDB(pool), lightningStore))

	// ── NWS active alerts (DAN-35) ─────────────────────────────────
	// Active National Weather Service watches/warnings for a sublocation's
	// coordinates (api.weather.gov, no auth — a User-Agent with contact info
	// is required instead), most severe first. 404 without coordinates; an
	// upstream failure or timeout answers { alerts: [] } rather than an
	// error. Cached 5 min in Redis (alerts:{slug}).
	r.Get("/sublocations/{slug}/alerts", GetAlerts(AlertsSiteFromDB(pool), c))

	// ── Owner accounts and review (DAN-39) ─────────────────────────
	// Any signed-in Logto user (RequireUser: valid token with a subject, any
	// scope) can submit their own sublocations and cameras under /me; both
	// enter review and stay out of every public endpoint until an admin
	// approves them from /review. Nothing under /me is Redis-cached (per
	// user); every write flushes the public catalog caches. POST /me/videos
	// creates a Restreamer process, so it shares the streams limiter pattern
	// on top of the per-account limits in status.go. rc may be nil (Restreamer
	// not configured): creating a camera then answers 503, and pause/resume/
	// delete on a camera that has a stream id do too.
	owners := newOwnerStore(pool)
	mountOwnerRoutes(r, owners, c, rc, snapshots, follow)

	return r
}

// mountOwnerRoutes wires the /me and review endpoints; split out so the
// handler tests can mount them on a fake store without the rest of NewRouter.
func mountOwnerRoutes(r chi.Router, owners ownerStore, c *cache.Cache, rc *restreamer.Client, snapshots *archive.Store, follow func(context.Context)) {
	r.Route("/me", func(r chi.Router) {
		r.Use(mw.RequireUser)
		r.Get("/", GetMe(owners))
		r.Get("/sublocations", ListMySublocations(owners))
		r.Post("/sublocations", CreateMySublocation(owners, c))
		r.Put("/sublocations/{id}", UpdateMySublocation(owners, c))
		r.Delete("/sublocations/{id}", DeleteMySublocation(owners, c))
		r.Get("/videos", ListMyVideos(owners))
		r.Get("/videos/status", ListMyVideoStatus(owners, rc))
		r.With(mw.RateLimit(mw.NewRateLimiter(10, time.Minute))).Post("/videos", CreateMyVideo(owners, c, rc))
		r.Put("/videos/{id}", UpdateMyVideo(owners, c))
		r.Post("/videos/{id}/pause", PauseMyVideo(owners, c, rc))
		r.Post("/videos/{id}/resume", ResumeMyVideo(owners, c, rc))
		r.Delete("/videos/{id}", DeleteMyVideo(owners, c, rc))
		r.Get("/accounts", ListMyAccounts(owners))
	})

	// ── Accounts, members and invites (DAN-381) ──────────────────
	// Signed-in users; the handlers check account-admin (or NationCam
	// admin) themselves, and any member may remove themselves. Not cached.
	r.With(mw.RequireUser).Get("/accounts/{id}/members", ListAccountMembers(owners))
	r.With(mw.RequireUser).Put("/accounts/{id}/members/{user_id}", UpdateAccountMember(owners))
	r.With(mw.RequireUser).Delete("/accounts/{id}/members/{user_id}", DeleteAccountMember(owners))
	r.With(mw.RequireUser).Post("/accounts/{id}/invites", CreateInvite(owners))
	r.With(mw.RequireUser, mw.RateLimit(mw.NewRateLimiter(30, time.Minute))).Post("/invites/accept", AcceptInvite(owners))
	// NationCam admin: every account, new accounts, ownership moves (these
	// two flush the public catalog caches).
	r.With(mw.RequireAdmin).Get("/accounts", ListAllAccounts(owners))
	r.With(mw.RequireAdmin).Post("/accounts", CreateAccount(owners))
	r.With(mw.RequireAdmin).Put("/accounts/{id}", RenameAccount(owners))
	r.With(mw.RequireAdmin).Delete("/accounts/{id}", DeleteAccount(owners))
	r.With(mw.RequireAdmin).Put("/videos/{id}/account", thenStreamsFollow(AssignVideoAccount(owners, c, snapshots), follow))
	r.With(mw.RequireAdmin).Put("/sublocations/{id}/account", thenStreamsFollow(AssignSublocationAccount(owners, c, snapshots), follow))

	r.With(mw.RequireAdmin).Get("/review", ReviewQueue(owners))
	r.With(mw.RequireAdmin).Post("/videos/{id}/approve", ApproveVideo(owners, c))
	r.With(mw.RequireAdmin).Post("/videos/{id}/reject", RejectVideo(owners, c, rc))
	r.With(mw.RequireAdmin).Post("/sublocations/{id}/approve", ApproveSublocation(owners, c))
	r.With(mw.RequireAdmin).Post("/sublocations/{id}/reject", RejectSublocation(owners, c, rc))
}
