package config

import "testing"

func TestLegacyRoutes(t *testing.T) {
	t.Setenv("DATABASE_URL", "host=x")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.LegacyRoutes {
		t.Error("LEGACY_ROUTES unset: want on")
	}

	for value, want := range map[string]bool{"off": false, "OFF": false, "false": false, "on": true, "nonsense": true} {
		t.Setenv("LEGACY_ROUTES", value)
		if cfg, _ := Load(); cfg.LegacyRoutes != want {
			t.Errorf("LEGACY_ROUTES=%q: %v, want %v", value, cfg.LegacyRoutes, want)
		}
	}
}
