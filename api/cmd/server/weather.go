package main

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/brandon-relentnet/nationcam/api/internal/config"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/handler"
	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// newWeatherRecorder builds the weather recorder (DAN-587) from the
// configuration, or nil when it is switched off. It says at boot which
// sources it will use and which it leaves out, and why. The Open-Meteo key is
// never logged.
func newWeatherRecorder(cfg *config.Config, pool *pgxpool.Pool, lightningStore *lightning.Store) *siteweather.Job {
	if !cfg.WeatherRecorderEnabled {
		slog.Info("weather recorder disabled (WEATHER_RECORDER_ENABLED)")
		return nil
	}
	hasKey := cfg.OpenMeteoAPIKey != ""
	sources, notes := siteweather.EffectiveSources(cfg.WeatherRecorderSources, hasKey, lightningStore != nil)
	for _, n := range notes {
		slog.Info("weather recorder: " + n)
	}
	slog.Info("weather recorder configured", "sources", sources, "open_meteo_key", hasKey)

	q := db.New(pool)
	job := &siteweather.Job{
		Store:   siteweather.PG{Q: q},
		Sources: sources,
		ListSites: func(ctx context.Context) ([]siteweather.Site, []siteweather.Uncovered, error) {
			rows, err := q.ListRecorderSites(ctx)
			if err != nil {
				return nil, nil, err
			}
			sites, uncovered := recorderSites(rows)
			return sites, uncovered, nil
		},
		Stations:     &siteweather.NWS{UserAgent: siteweather.NWSUserAgent(cfg.NWSUserAgentContact)},
		Alerts:       handler.RecorderAlerts(siteweather.NWSUserAgent(cfg.NWSUserAgentContact)),
		OpenMeteoKey: hasKey,
	}
	// Open-Meteo exists for the recorder only with a commercial key.
	if hasKey {
		job.Model = &siteweather.OpenMeteo{APIKey: cfg.OpenMeteoAPIKey}
	}
	// A nil *lightning.Store must stay a nil interface.
	if lightningStore != nil {
		job.Lightning = lightningStore
	}
	return job
}

// weatherRecorderHealth is the recorder as the staff API reads it. With the
// recorder switched off it says so rather than answering nothing.
func weatherRecorderHealth(job *siteweather.Job) func(context.Context) (siteweather.Health, error) {
	if job == nil {
		return func(context.Context) (siteweather.Health, error) { return siteweather.Health{}, nil }
	}
	return job.Health
}
