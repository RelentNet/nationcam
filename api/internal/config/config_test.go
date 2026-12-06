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
