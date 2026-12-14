package config

import "testing"

func TestLegacyRoutesAndSiteRateLimit(t *testing.T) {
	t.Setenv("DATABASE_URL", "host=x")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.LegacyRoutes {
		t.Error("LEGACY_ROUTES unset: want on")
	}
	if cfg.SiteRateLimit != 0 {
		t.Errorf("SITE_RATE_LIMIT unset: %d, want 0 (the API's default)", cfg.SiteRateLimit)
	}

	for value, want := range map[string]bool{"off": false, "OFF": false, "false": false, "on": true, "nonsense": true} {
		t.Setenv("LEGACY_ROUTES", value)
		if cfg, _ := Load(); cfg.LegacyRoutes != want {
			t.Errorf("LEGACY_ROUTES=%q: %v, want %v", value, cfg.LegacyRoutes, want)
		}
	}
	for value, want := range map[string]int{"2500": 2500, " 60 ": 60, "0": 0, "-5": 0, "many": 0} {
		t.Setenv("SITE_RATE_LIMIT", value)
		if cfg, _ := Load(); cfg.SiteRateLimit != want {
			t.Errorf("SITE_RATE_LIMIT=%q: %d, want %d", value, cfg.SiteRateLimit, want)
		}
	}
}

// With no AUTH_* variable set, sign-in tokens are checked exactly as they
// were when the Logto addresses were built into the code.
func TestAuthDefaultsAreLogto(t *testing.T) {
	t.Setenv("DATABASE_URL", "host=x")
	for _, k := range []string{"AUTH_ISSUER", "AUTH_JWKS_URL", "AUTH_AUDIENCE", "AUTH_ADMIN_CLAIM", "AUTH_ADMIN_VALUE"} {
		t.Setenv(k, "") // as docker-compose passes an unset variable
	}

	for _, endpoint := range []string{"https://auth.nationcam.com", "https://auth.nationcam.com/"} {
		t.Setenv("LOGTO_ENDPOINT", endpoint)
		t.Setenv("LOGTO_API_RESOURCE", "https://api.nationcam.com")
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		want := [5]string{"https://auth.nationcam.com/oidc", "https://auth.nationcam.com/oidc/jwks", "https://api.nationcam.com", "scope", "admin"}
		if got := [5]string{cfg.AuthIssuer, cfg.AuthJWKSURL, cfg.AuthAudience, cfg.AuthAdminClaim, cfg.AuthAdminValue}; got != want {
			t.Errorf("LOGTO_ENDPOINT=%s:\n got %v\nwant %v", endpoint, got, want)
		}
		if cfg.LogtoEndpoint != endpoint || cfg.LogtoAPIResource != "https://api.nationcam.com" {
			t.Errorf("LOGTO_* changed: %q %q", cfg.LogtoEndpoint, cfg.LogtoAPIResource)
		}
	}

	// No API resource: the audience check stays off, as before.
	t.Setenv("LOGTO_API_RESOURCE", "")
	if cfg, _ := Load(); cfg.AuthAudience != "" {
		t.Errorf("AuthAudience = %q with no LOGTO_API_RESOURCE, want empty", cfg.AuthAudience)
	}
}

func TestAuthOverrides(t *testing.T) {
	t.Setenv("DATABASE_URL", "host=x")
	t.Setenv("LOGTO_ENDPOINT", "https://auth.nationcam.com")
	t.Setenv("LOGTO_API_RESOURCE", "https://api.nationcam.com")
	const issuer = "https://id.example.com/application/o/nationcam/"

	// Issuer alone: used exactly as given, and the keys' address is left to
	// discovery rather than pointed at Logto.
	t.Setenv("AUTH_ISSUER", issuer)
	cfg, _ := Load()
	if cfg.AuthIssuer != issuer || cfg.AuthJWKSURL != "" {
		t.Errorf("issuer only: issuer %q jwks %q, want %q and empty", cfg.AuthIssuer, cfg.AuthJWKSURL, issuer)
	}
	if cfg.AuthAudience != "https://api.nationcam.com" {
		t.Errorf("issuer only: audience %q, want the Logto API resource", cfg.AuthAudience)
	}

	t.Setenv("AUTH_JWKS_URL", issuer+"jwks/")
	t.Setenv("AUTH_AUDIENCE", "client-id")
	t.Setenv("AUTH_ADMIN_CLAIM", "groups")
	t.Setenv("AUTH_ADMIN_VALUE", "NationCam Staff")
	cfg, _ = Load()
	want := [5]string{issuer, issuer + "jwks/", "client-id", "groups", "NationCam Staff"}
	if got := [5]string{cfg.AuthIssuer, cfg.AuthJWKSURL, cfg.AuthAudience, cfg.AuthAdminClaim, cfg.AuthAdminValue}; got != want {
		t.Errorf("all set:\n got %v\nwant %v", got, want)
	}

	// Keys' address alone: the issuer is still Logto's.
	t.Setenv("AUTH_ISSUER", "")
	if cfg, _ = Load(); cfg.AuthIssuer != "https://auth.nationcam.com/oidc" || cfg.AuthJWKSURL != issuer+"jwks/" {
		t.Errorf("jwks only: issuer %q jwks %q", cfg.AuthIssuer, cfg.AuthJWKSURL)
	}
}

func TestWeatherRecorderSettings(t *testing.T) {
	t.Setenv("DATABASE_URL", "host=x")
	for _, k := range []string{"WEATHER_RECORDER_ENABLED", "OPEN_METEO_API_KEY", "WEATHER_RECORDER_SOURCES", "NWS_USER_AGENT_CONTACT"} {
		t.Setenv(k, "") // as docker-compose passes an unset variable
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.WeatherRecorderEnabled || cfg.OpenMeteoAPIKey != "" || cfg.WeatherRecorderSources != "" || cfg.NWSUserAgentContact != "" {
		t.Errorf("unset: %+v", cfg)
	}

	t.Setenv("WEATHER_RECORDER_ENABLED", "false")
	t.Setenv("OPEN_METEO_API_KEY", " key ")
	t.Setenv("WEATHER_RECORDER_SOURCES", "nws,goes-glm")
	t.Setenv("NWS_USER_AGENT_CONTACT", "ops@nationcam.com")
	cfg, _ = Load()
	if cfg.WeatherRecorderEnabled || cfg.OpenMeteoAPIKey != "key" || cfg.WeatherRecorderSources != "nws,goes-glm" || cfg.NWSUserAgentContact != "ops@nationcam.com" {
		t.Errorf("set: enabled %v sources %q contact %q", cfg.WeatherRecorderEnabled, cfg.WeatherRecorderSources, cfg.NWSUserAgentContact)
	}
}
