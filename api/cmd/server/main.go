package main

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/analytics"
	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/config"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/handler"
	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
	"github.com/brandon-relentnet/nationcam/api/internal/logtoadmin"
	"github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
	dbschema "github.com/brandon-relentnet/nationcam/api/sql"
	"github.com/getsentry/sentry-go"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/brandon-relentnet/nationcam/api/internal/webhooks"
)

func sentryOptions(dsn string) sentry.ClientOptions {
	return sentry.ClientOptions{
		Dsn: dsn,
		Release: cmp.Or(
			strings.TrimSpace(os.Getenv("SENTRY_RELEASE")),
			strings.TrimSpace(os.Getenv("SOURCE_COMMIT")),
			strings.TrimSpace(os.Getenv("BUILD_SENTRY_RELEASE")),
			strings.TrimSpace(os.Getenv("BUILD_SOURCE_COMMIT")),
		),
		SendDefaultPII: false,
		EnableTracing:  false,
	}
}

func main() {
	// Structured logging.
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// ── Load config ────────────────────────────────────────────────
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	slog.Info("config loaded",
		"port", cfg.Port,
		"logto_endpoint", cfg.LogtoEndpoint,
	)

	// ── Connect to PostgreSQL ──────────────────────────────────────
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		return err
	}
	slog.Info("postgres connected")

	// ── Run schema migration (idempotent — safe on every startup) ──
	if _, err := pool.Exec(ctx, dbschema.Schema); err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	slog.Info("schema migration complete")

	// ── Connect to Redis ───────────────────────────────────────────
	redisCache, err := cache.New(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer redisCache.Close()
	slog.Info("redis connected")

	// ── Auth middleware ─────────────────────────────────────────────
	auth := middleware.NewAuthWithOptions(middleware.AuthOptions{
		Issuer:     cfg.AuthIssuer,
		JWKSURL:    cfg.AuthJWKSURL,
		Audience:   cfg.AuthAudience,
		AdminClaim: cfg.AuthAdminClaim,
		AdminValue: cfg.AuthAdminValue,
	})
	slog.Info("sign-in token checking configured",
		"issuer", cfg.AuthIssuer, "jwks_url", cfg.AuthJWKSURL, "audience", cfg.AuthAudience,
		"admin_claim", cfg.AuthAdminClaim, "admin_value", cfg.AuthAdminValue)

	// ── Restreamer client (optional) ───────────────────────────────
	var rc *restreamer.Client
	if cfg.RestreamerURL != "" {
		rc = restreamer.NewClient(cfg.RestreamerURL, cfg.RestreamerUser, cfg.RestreamerPass)
		slog.Info("restreamer client configured", "url", cfg.RestreamerURL)
	}

	// ── Build router ───────────────────────────────────────────────
	var proxyExtraHosts []string
	if cfg.RestreamerURL != "" {
		if u, err := url.Parse(cfg.RestreamerURL); err == nil && u.Hostname() != "" {
			proxyExtraHosts = append(proxyExtraHosts, u.Hostname())
		}
	}
	if cfg.AzuracastURL != "" {
		slog.Info("azuracast configured", "url", cfg.AzuracastURL)
	}
	uploadsDir := handler.ResolveUploadsDir(cfg.UploadsDir)
	slog.Info("uploads dir ready", "dir", uploadsDir)
	snapshots := &archive.Store{Dir: archive.ResolveDir(cfg.SnapshotsDir)}
	slog.Info("snapshots dir ready", "dir", snapshots.Dir)

	// ── Logto management (M2M) client (optional) ───────────────────
	// Backs the /admin/users and /admin/roles endpoints. Disabled — and
	// those routes not mounted — unless both the app id and secret are set.
	// Never logs the secret.
	logtoAdminClient := logtoadmin.NewClient(cfg.LogtoEndpoint, cfg.LogtoM2MAppID, cfg.LogtoM2MAppSecret)
	if logtoAdminClient.Configured() {
		slog.Info("logto management API configured")
	} else {
		slog.Info("logto management API not configured (set LOGTO_M2M_APP_ID and LOGTO_M2M_APP_SECRET to enable /admin/* routes)")
	}

	// ── Lightning store (DAN-34) ───────────────────────────────────
	// The in-memory buffer of recent GOES GLM flashes near our sublocations.
	// Loaded from its Redis mirror first so a restart does not blank the
	// status; the job below keeps it current. nil when disabled — the route
	// still mounts and answers 503.
	var lightningStore *lightning.Store
	if cfg.LightningEnabled {
		lightningStore = lightning.NewStore()
		if n, err := lightningStore.Load(ctx, redisCache, time.Now()); err != nil {
			slog.Warn("lightning: mirror load failed", "error", err)
		} else {
			slog.Info("lightning store loaded", "flashes", n, "last_key", lightningStore.LastKey())
		}
	}

	// ── Signed HLS URLs (DAN-242) ──────────────────────────────────
	// Never logs the key. Unset: a random per-process key, so streams still
	// play (tokens are issued and checked by this process) but every issued
	// URL dies on restart and fails on any other replica.
	generated, err := handler.SetHLSSigningKey(cfg.HLSSigningKey)
	if err != nil {
		slog.Error("hls signing key", "error", err)
		os.Exit(1)
	}
	if generated {
		slog.Warn("HLS_SIGNING_KEY not set: using a random per-process key; signed stream URLs stop working on restart and across replicas")
	} else if len(cfg.HLSSigningKey) < 32 {
		slog.Warn("HLS_SIGNING_KEY is shorter than 32 characters; use 32+ random characters")
	}

	// ── Open-Meteo commercial key ─────────────────────────────────
	// One key for the weather recorder and the live weather, conditions,
	// air-quality and marine fetches: set, they all use Open-Meteo's
	// customer hosts; unset, the live fetches use the free hosts as before.
	// Never logs the key.
	handler.SetOpenMeteoKey(cfg.OpenMeteoAPIKey)
	slog.Info("open-meteo", "customer_hosts", cfg.OpenMeteoAPIKey != "")

	// ── The website's own /api/v1 credential (DAN-584) ─────────────
	// Never logs the key.
	switch {
	case cfg.SiteAPIKey == "":
		slog.Info("SITE_API_KEY not set: the website's credential for /api/v1 is off")
	case len(cfg.SiteAPIKey) < 32:
		slog.Warn("SITE_API_KEY is shorter than 32 characters; use 32+ random characters")
	default:
		slog.Info("the website's credential for /api/v1 is on")
	}

	if cfg.LegacyRoutes {
		slog.Info("LEGACY_ROUTES on: the unversioned JSON routes answer, marked deprecated; each call logs \"deprecated route called\"")
	} else {
		slog.Info("LEGACY_ROUTES off: the unversioned JSON routes answer 410; media and /v1 are not affected")
	}

	// What the capture job measures per camera; the staff API reads it.
	archiveStats := archive.NewStats()
	// The archive's disk use per account, measured daily by the job; loaded
	// from its Redis mirror first so a restart does not blank it.
	archiveUsage := archive.NewUsageTracker()
	if ok, err := archiveUsage.Load(ctx, redisCache); err != nil {
		slog.Warn("snapshot archive: usage mirror load failed", "error", err)
	} else if ok {
		slog.Info("snapshot archive: last disk-use measurement loaded")
	}

	// ── Card payments (DAN-627, optional) ──────────────────────────
	// nil unless STRIPE_SECRET_KEY, STRIPE_WEBHOOK_SECRET and STRIPE_PRICES
	// are all set: the server then runs exactly as it does without them.
	payments := newPayments(cfg)

	if cfg.SentryDSN != "" {
		if err := sentry.Init(sentryOptions(cfg.SentryDSN)); err != nil {
			// A parse error can contain the DSN. Keep the API available.
			slog.Warn("could not initialize Sentry, error reporting disabled")
		} else {
			defer sentry.Flush(2 * time.Second)
		}
	}

	// ── Weather recorder (DAN-587) ─────────────────────────────────
	// Every 15 minutes: what the weather was at each location of an account
	// whose plan records it. nil when WEATHER_RECORDER_ENABLED is off.
	recorder := newWeatherRecorder(cfg, pool, lightningStore)

	// ── Staff analytics (Postgres + optional self-hosted Umami) ────
	umamiClient := analytics.NewUmamiClient(cfg.UmamiAPIURL, cfg.UmamiWebsiteID, cfg.UmamiUsername, cfg.UmamiPassword)
	slog.Info("analytics", "umami_configured", umamiClient != nil)
	analyticsSvc := &analytics.Service{Pool: pool}
	if umamiClient != nil {
		analyticsSvc.Traffic = umamiClient
	}

	router := handler.NewRouter(pool, redisCache, auth, cfg.CORSOrigins, rc, cfg.StreamerAPIKey, proxyExtraHosts, cfg.AzuracastURL, uploadsDir, snapshots, logtoAdminClient, cfg.OpsAPIKey, lightningStore, cfg.SiteAPIKey, cfg.SiteRateLimit, cfg.LegacyRoutes, archiveStats, archiveUsage, payments, billingReturnOrigin(cfg.BillingReturnOrigin), weatherRecorderHealth(recorder), weatherBackfill(recorder), analyticsSvc)

	// ── Snapshot archive job ───────────────────────────────────────
	// One watermarked still per active camera every 15 minutes (every 1 or 5
	// for a camera set faster on a plan that allows it, in a lane of its
	// own), plus hourly retention by each account's plan and a daily
	// measurement of disk use. Account cameras are filed in their account's
	// area of the archive (DAN-585); frames found in the wrong area are moved
	// when the job starts and before each retention pass. Runs on the server's root context, so cancelling it below is
	// what stops the job; jobDone lets shutdown wait for in-flight captures.
	snapshotClient := handler.NewSnapshotClient()
	job := &archive.Job{
		Store: snapshots,
		ListSources: func(ctx context.Context) ([]archive.Source, error) {
			// Active cameras only — never paused (not capturing), pending or
			// rejected ones (DAN-39).
			rows, err := db.New(pool).ListArchiveSources(ctx)
			if err != nil {
				return nil, err
			}
			return archiveSources(rows), nil
		},
		FastConcurrency: cfg.ArchiveFastConcurrency,
		Stats:           archiveStats,
		Capture: func(ctx context.Context, s archive.Source) ([]byte, error) {
			return handler.StillFor(ctx, snapshotClient, s.Src, s.StillSrc, s.Projection)
		},
		// How long each account's photos are kept (DAN-586) and which
		// account each camera belongs to (DAN-585). Read before every
		// reconcile and retention pass; if it fails, the job moves nothing
		// and deletes nothing of an account's in that pass.
		Policies: func(ctx context.Context) (archive.Policies, error) {
			q := db.New(pool)
			accounts, err := q.ListAccountRetention(ctx)
			if err != nil {
				return archive.Policies{}, err
			}
			cameras, err := q.ListCameraRetention(ctx)
			if err != nil {
				return archive.Policies{}, err
			}
			return retentionPolicies(accounts, cameras), nil
		},
		Usage:       archiveUsage,
		UsageMirror: redisCache,
	}
	jobDone := make(chan struct{})
	go func() {
		defer close(jobDone)
		job.Run(ctx)
	}()

	// ── Webhook sender (DAN-584) ───────────────────────────────────
	// Delivers events /api/v1 queued in webhook_deliveries. It stops with
	// ctx; a delivery cut off mid-send is retried after its lease runs out.
	go (&webhooks.Sender{Q: db.New(pool), Client: webhooks.SafeClient()}).Run(ctx)

	// ── Billing job (DAN-627) ──────────────────────────────────────
	// Once an hour: invoice accounts whose paid period ended go past due,
	// past-due accounts past their grace are frozen, frozen accounts past
	// their hold are ended; a frozen account's private streams are stopped
	// and a reactivated one's started. It stops with ctx. Each move is its
	// own short transaction, so nothing is left half done.
	go (&billing.Job{
		Store:    db.New(pool),
		Tx:       billingTx(pool),
		Streams:  billingStreams(rc),
		Notifier: billing.LogNotifier{Q: db.New(pool)},
	}).Run(ctx)

	// With a payment provider: check its prices against the plan table (which
	// is what turns self-serve on), then re-read every card account once, so
	// events missed while the server was down are caught up with.
	if payments.Configured() {
		go startPayments(ctx, payments, billing.Reconciler{
			Store:    db.New(pool),
			Tx:       reconcileTx(pool),
			Provider: payments.Provider,
			Streams:  billingStreams(rc),
			Notifier: billing.LogNotifier{Q: db.New(pool)},
		}, 5*time.Minute)
	}

	// It stops with ctx; a pass cut off mid-way writes nothing more, which
	// reads as what it is: the recorder was not running.
	if recorder != nil {
		go recorder.Run(ctx)
	}

	// ── Lightning job (DAN-34) ─────────────────────────────────────
	// Every minute: list the current GLM hour prefix on NOAA's public S3
	// bucket, fetch what is new, keep the flashes near any sublocation with
	// coordinates, mirror to Redis. Same lifecycle as the snapshot job.
	lightningDone := make(chan struct{})
	if lightningStore != nil {
		s3 := lightning.NewS3Client(cfg.LightningBucket)
		ljob := &lightning.Job{
			Store:   lightningStore,
			Lister:  s3,
			Fetcher: s3,
			Mirror:  redisCache,
			ListSites: func(ctx context.Context) ([]lightning.Site, error) {
				return listLightningSites(ctx, pool)
			},
		}
		slog.Info("lightning job configured", "bucket", cfg.LightningBucket)
		go func() {
			defer close(lightningDone)
			ljob.Run(ctx)
		}()
	} else {
		close(lightningDone)
		slog.Info("lightning job disabled")
	}

	// ── HTTP server ────────────────────────────────────────────────
	srv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: router,
		// ReadHeaderTimeout (not ReadTimeout) — Slowloris protection without
		// capping how long a slow client gets to send a whole request body.
		// ReadTimeout bounded headers+body together at 10s, which was fine
		// for tiny image uploads but killed a multi-MB video upload (POST
		// /uploads, size already bounded per-handler by MaxBytesReader) on
		// anything but a fast connection.
		ReadHeaderTimeout: 10 * time.Second,
		// WriteTimeout also spans body-read time (Go counts it from end of
		// headers to end of response), so it has to fit a slow connection
		// reading the full 20MB /uploads cap, not just writing a response.
		WriteTimeout: 90 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// ── Graceful shutdown ──────────────────────────────────────────
	errCh := make(chan error, 1)
	go func() {
		slog.Info("server listening", "addr", srv.Addr)
		errCh <- srv.ListenAndServe()
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-quit:
		slog.Info("shutdown signal received", "signal", sig)
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			return err
		}
	}

	// Give in-flight requests 10 seconds to finish.
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	slog.Info("shutting down server")
	err = srv.Shutdown(shutdownCtx)

	// Stop the archive job and wait for in-flight captures (each bounded by
	// its own timeout) so a still is never left half-written on the volume.
	cancel()
	select {
	case <-jobDone:
	case <-shutdownCtx.Done():
		slog.Warn("snapshot archive did not stop in time")
	}
	select {
	case <-lightningDone:
	case <-shutdownCtx.Done():
		slog.Warn("lightning job did not stop in time")
	}
	return err
}

// listLightningSites is the lightning job's site list: every sublocation
// with coordinates, read through the paginated sqlc query in pages of 500.
func listLightningSites(ctx context.Context, pool *pgxpool.Pool) ([]lightning.Site, error) {
	const page = 500
	q := db.New(pool)
	var sites []lightning.Site
	for offset := int32(0); ; offset += page {
		rows, err := q.ListSublocationsPaginated(ctx, db.ListSublocationsPaginatedParams{Limit: page, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, s := range rows {
			if s.Lat.Valid && s.Lng.Valid {
				sites = append(sites, lightning.Site{Slug: s.Slug, Lat: s.Lat.Float64, Lon: s.Lng.Float64})
			}
		}
		if len(rows) < page {
			return sites, nil
		}
	}
}
