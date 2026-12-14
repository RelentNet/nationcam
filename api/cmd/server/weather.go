package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/brandon-relentnet/nationcam/api/internal/config"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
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
	// One NWS client for the stations and the alerts, so a 429 from either
	// pauses both.
	nws := &siteweather.NWS{UserAgent: siteweather.NWSUserAgent(cfg.NWSUserAgentContact)}
	job := &siteweather.Job{
		Store:   siteweather.PG{Q: q, DB: pool},
		Sources: sources,
		ListSites: func(ctx context.Context) ([]siteweather.Site, []siteweather.Uncovered, error) {
			rows, err := q.ListRecorderSites(ctx)
			if err != nil {
				return nil, nil, err
			}
			sites, uncovered := recorderSites(rows)
			return sites, uncovered, nil
		},
		Stations:       nws,
		Alerts:         nws.Alerts,
		StationHistory: nws,
		Fills:          siteweather.PG{Q: q, DB: pool},
		OpenMeteoKey:   hasKey,
	}
	// Open-Meteo exists for the recorder, and for its gap fill, only with a
	// commercial key.
	if hasKey {
		om := &siteweather.OpenMeteo{APIKey: cfg.OpenMeteoAPIKey}
		job.Model, job.PastModel = om, om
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

// weatherBackfill is the staff gap fill of one location (DAN-577 step 5);
// nil without a recorder, which the operation answers with 503.
func weatherBackfill(job *siteweather.Job) func(ctx context.Context, locationID int32, from, to time.Time) (siteweather.FillResult, error) {
	if job == nil || !job.CanFill() {
		return nil
	}
	return job.Backfill
}
