package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds all application configuration loaded from environment variables.
type Config struct {
	Port             string
	DatabaseURL      string
	RedisURL         string
	SentryDSN        string
	LogtoEndpoint    string
	LogtoAPIResource string
	CORSOrigins      []string

	// Sign-in token checking (AUTH_*, all optional). Unset, they are what a
	// Logto instance at LogtoEndpoint needs, so nothing changes until one is
	// set. See AGENTS.md, "Sign-in provider settings".
	//
	// AuthIssuer is the exact `iss` expected; AuthJWKSURL where the signing
	// keys are (empty only when AUTH_ISSUER is set without AUTH_JWKS_URL:
	// the API then reads it from the issuer's openid-configuration);
	// AuthAudience the expected `aud` (empty skips the check); AuthAdminClaim
	// and AuthAdminValue the claim and the value in it that mean NationCam
	// staff.
	AuthIssuer     string
	AuthJWKSURL    string
	AuthAudience   string
	AuthAdminClaim string
	AuthAdminValue string

	// Restreamer (optional — empty RestreamerURL disables stream management).
	RestreamerURL  string
	RestreamerUser string
	RestreamerPass string
	StreamerAPIKey string

	// AzuraCast (optional — empty AzuracastURL disables the audio-channel picker).
	AzuracastURL string

	// Logto machine-to-machine app (optional — empty LogtoM2MAppID or
	// LogtoM2MAppSecret disables the /admin/* Logto management endpoints).
	LogtoM2MAppID     string
	LogtoM2MAppSecret string

	// OpsAPIKey (optional) enables X-API-Key access to the /admin/* routes,
	// for Home to read Logto user/role data without a Logto sign-in.
	OpsAPIKey string

	// UploadsDir is where uploaded branding assets are written and served from.
	UploadsDir string

	// SnapshotsDir is where the snapshot archive (one still per camera every
	// 15 minutes) is written and served from.
	SnapshotsDir string
	// ArchiveFastConcurrency is how many stills the snapshot archive's fast
	// lane (cameras photographed every 1 or 5 minutes, DAN-208) fetches at
	// once. 0 = the job's default (4). Env: ARCHIVE_FAST_CONCURRENCY.
	ArchiveFastConcurrency int

	// LightningEnabled runs the GOES GLM lightning job (default true);
	// LightningBucket is the NOAA Open Data bucket it reads (default
	// noaa-goes19 — GOES-East).
	LightningEnabled bool
	LightningBucket  string

	// HLSSigningKey is the HMAC key for signed HLS proxy URLs and player
	// tokens (DAN-242). Empty means a random per-process key: URLs work
	// until the next restart and never across replicas.
	HLSSigningKey string

	// SiteAPIKey is the website's own credential for /api/v1 (SITE_API_KEY):
	// the web server sends "Bearer nc_site_<key>" and may then call the
	// public catalogue. Held without the prefix. Empty means the credential
	// does not exist.
	SiteAPIKey string

	// SiteRateLimit is how many requests a minute the website's credential
	// may make for one visitor (SITE_RATE_LIMIT). 0, the value when it is
	// unset or not a positive number, uses the API's default
	// (apiv1.DefaultSiteRate).
	SiteRateLimit int

	// LegacyRoutes keeps the deprecated unversioned JSON routes answering
	// (LEGACY_ROUTES, default on). Off makes them answer 410; media and
	// /api/v1 are not affected.
	LegacyRoutes bool

	// Card payments (DAN-627), all optional. Card payment exists only when
	// the first three are all set; with any of them empty the server runs
	// exactly as it does without them ("card payment is not set up").
	//
	// StripeSecretKey is the API key (STRIPE_SECRET_KEY; a restricted key is
	// enough), StripeWebhookSecret the signing secret of the webhook endpoint
	// (STRIPE_WEBHOOK_SECRET), StripePrices which Stripe price is which plan
	// (STRIPE_PRICES, "essential=price_…,pro=price_…,premium=price_…").
	// None of the three is ever logged.
	StripeSecretKey     string
	StripeWebhookSecret string
	StripePrices        string
	// StripeAutomaticTax has Stripe work out tax at checkout
	// (STRIPE_AUTOMATIC_TAX, default false).
	StripeAutomaticTax bool
	// BillingReturnOrigin is the website's origin Stripe sends a customer
	// back to (BILLING_RETURN_ORIGIN, default https://nationcam.com). The
	// paths are the server's own; nothing of a return address comes from a
	// request.
	BillingReturnOrigin string

	// Weather recording (DAN-587).
	//
	// WeatherRecorderEnabled runs the recorder (WEATHER_RECORDER_ENABLED,
	// default true); false is the kill switch.
	WeatherRecorderEnabled bool
	// OpenMeteoAPIKey is a commercial Open-Meteo key (OPEN_METEO_API_KEY).
	// The recorder calls Open-Meteo only when it is set: the free API's terms
	// do not allow commercial use. The same key moves the live weather,
	// conditions, air-quality and marine fetches to the customer hosts
	// (handler.SetOpenMeteoKey). Never logged.
	OpenMeteoAPIKey string
	// WeatherRecorderSources is the sources the recorder may use
	// (WEATHER_RECORDER_SOURCES, default "open-meteo,nws,goes-glm").
	WeatherRecorderSources string
	// NWSUserAgentContact is who the recorder says it is to api.weather.gov
	// (NWS_USER_AGENT_CONTACT, default nationcam.com): a site or a shared
	// mailbox, never a person's own address.
	NWSUserAgentContact string

	// Self-hosted Umami analytics reader (all optional; never logged).
	UmamiAPIURL    string
	UmamiWebsiteID string
	UmamiUsername  string
	UmamiPassword  string
}

// Load reads configuration from environment variables with sensible defaults.
func Load() (*Config, error) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}

	origins := os.Getenv("CORS_ORIGINS")
	var corsList []string
	if origins != "" {
		for _, o := range strings.Split(origins, ",") {
			corsList = append(corsList, strings.TrimSpace(o))
		}
	}

	logtoEndpoint := envOr("LOGTO_ENDPOINT", "http://localhost:3301")
	logtoAPIResource := os.Getenv("LOGTO_API_RESOURCE")
	logtoBase := strings.TrimRight(logtoEndpoint, "/")

	// The keys' address follows the issuer: with neither set it is Logto's;
	// with only the issuer set it is left empty and discovered from it.
	authIssuer := strings.TrimSpace(os.Getenv("AUTH_ISSUER"))
	authJWKSURL := strings.TrimSpace(os.Getenv("AUTH_JWKS_URL"))
	if authJWKSURL == "" && authIssuer == "" {
		authJWKSURL = logtoBase + "/oidc/jwks"
	}
	if authIssuer == "" {
		authIssuer = logtoBase + "/oidc"
	}

	return &Config{
		Port:             envOr("PORT", "8080"),
		DatabaseURL:      dbURL,
		RedisURL:         envOr("REDIS_URL", "redis://localhost:6379/0"),
		SentryDSN:        strings.TrimSpace(os.Getenv("SENTRY_DSN")),
		LogtoEndpoint:    logtoEndpoint,
		LogtoAPIResource: logtoAPIResource,
		CORSOrigins:      corsList,

		AuthIssuer:     authIssuer,
		AuthJWKSURL:    authJWKSURL,
		AuthAudience:   envOr("AUTH_AUDIENCE", logtoAPIResource),
		AuthAdminClaim: envOr("AUTH_ADMIN_CLAIM", "scope"),
		AuthAdminValue: envOr("AUTH_ADMIN_VALUE", "admin"),

		RestreamerURL:  os.Getenv("RESTREAMER_URL"),
		RestreamerUser: os.Getenv("RESTREAMER_USER"),
		RestreamerPass: os.Getenv("RESTREAMER_PASS"),
		StreamerAPIKey: os.Getenv("STREAMER_API_KEY"),

		AzuracastURL: os.Getenv("AZURACAST_URL"),

		LogtoM2MAppID:     os.Getenv("LOGTO_M2M_APP_ID"),
		LogtoM2MAppSecret: os.Getenv("LOGTO_M2M_APP_SECRET"),
		OpsAPIKey:         os.Getenv("OPS_API_KEY"),

		UploadsDir:             envOr("UPLOADS_DIR", "/app/data/uploads"),
		SnapshotsDir:           envOr("SNAPSHOTS_DIR", "/app/data/snapshots"),
		ArchiveFastConcurrency: envPositiveInt("ARCHIVE_FAST_CONCURRENCY"),

		LightningEnabled: envBool("LIGHTNING_ENABLED", true),
		LightningBucket:  envOr("LIGHTNING_BUCKET", "noaa-goes19"),

		HLSSigningKey: os.Getenv("HLS_SIGNING_KEY"),

		// Either form is taken: the bare key, or the key as the web server
		// sends it.
		SiteAPIKey: strings.TrimPrefix(strings.TrimSpace(os.Getenv("SITE_API_KEY")), "nc_site_"),

		SiteRateLimit: envPositiveInt("SITE_RATE_LIMIT"),
		LegacyRoutes:  envBool("LEGACY_ROUTES", true),

		StripeSecretKey:     strings.TrimSpace(os.Getenv("STRIPE_SECRET_KEY")),
		StripeWebhookSecret: strings.TrimSpace(os.Getenv("STRIPE_WEBHOOK_SECRET")),
		StripePrices:        strings.TrimSpace(os.Getenv("STRIPE_PRICES")),
		StripeAutomaticTax:  envBool("STRIPE_AUTOMATIC_TAX", false),
		BillingReturnOrigin: strings.TrimSpace(os.Getenv("BILLING_RETURN_ORIGIN")),

		WeatherRecorderEnabled: envBool("WEATHER_RECORDER_ENABLED", true),
		OpenMeteoAPIKey:        strings.TrimSpace(os.Getenv("OPEN_METEO_API_KEY")),
		WeatherRecorderSources: strings.TrimSpace(os.Getenv("WEATHER_RECORDER_SOURCES")),
		NWSUserAgentContact:    strings.TrimSpace(os.Getenv("NWS_USER_AGENT_CONTACT")),

		UmamiAPIURL:    strings.TrimSpace(os.Getenv("UMAMI_API_URL")),
		UmamiWebsiteID: strings.TrimSpace(os.Getenv("UMAMI_WEBSITE_ID")),
		UmamiUsername:  strings.TrimSpace(os.Getenv("UMAMI_USERNAME")),
		UmamiPassword:  strings.TrimSpace(os.Getenv("UMAMI_PASSWORD")),
	}, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// envPositiveInt reads a whole number above zero; anything else is 0, which
// callers treat as "use the default".
func envPositiveInt(key string) int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// envBool reads a boolean flag: "false", "0", "no" and "off" (any case) are
// false, "true", "1", "yes" and "on" are true, anything else is the fallback.
func envBool(key string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "false", "0", "no", "off":
		return false
	case "true", "1", "yes", "on":
		return true
	}
	return fallback
}
