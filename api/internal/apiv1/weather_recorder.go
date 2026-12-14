package apiv1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// The weather recorder, as staff see it (DAN-587). What is recorded, for
// whom and from where is internal/siteweather's; this only shows it.

// WeatherSourceHealth is how one weather source has done since the server
// last started.
type WeatherSourceHealth struct {
	Source      string     `json:"source" doc:"open-meteo: a weather model's value for the location's coordinates. nws: a measurement at the nearest National Weather Service station. goes-glm: satellite-detected lightning (NOAA GOES); informational only. nws-alerts: the fetch of NWS alerts in force, which is counted here but stored as alerts, not samples" example:"nws"`
	LastOKAt    *time.Time `json:"last_ok_at,omitempty" doc:"The last pass in which the source gave at least one sample; absent if it has not yet"`
	OK          int64      `json:"ok" doc:"Samples taken, one per location per pass"`
	Failed      int64      `json:"failed" doc:"Samples that could not be taken. Each is stored as a gap, with its reason"`
	PausedUntil *time.Time `json:"paused_until,omitempty" doc:"Set while the source is left alone because it answered 429 (too many requests); every sample until then is a gap. Absent otherwise"`
}

// WeatherSiteGaps is how many samples failed at one location lately.
type WeatherSiteGaps struct {
	LocationID int32 `json:"location_id"`
	Gaps       int   `json:"gaps" doc:"Samples that failed in the last 24 hours, over every source"`
}

// WeatherUncovered is a location that would be recorded but cannot be.
type WeatherUncovered struct {
	LocationID int32  `json:"location_id"`
	AccountID  *int32 `json:"account_id,omitempty" doc:"The account of the camera that makes the location one to record"`
}

// WeatherRecorder is the weather recorder as it stands.
type WeatherRecorder struct {
	Enabled               bool                  `json:"enabled" doc:"false when the recorder is switched off on this server (WEATHER_RECORDER_ENABLED); nothing is being recorded and the rest is empty"`
	StartedAt             *time.Time            `json:"started_at,omitempty" doc:"When counting started: the last time the server started. The counts are not kept across a restart; what was recorded is"`
	Sources               []string              `json:"sources" doc:"The sources in use. open-meteo is only ever in use with a commercial API key, whatever is configured"`
	OpenMeteoCommercial   bool                  `json:"open_meteo_commercial_key" doc:"Whether a commercial Open-Meteo API key is set. Without one Open-Meteo is not called at all: its free API is for non-commercial use only"`
	LastTickAt            *time.Time            `json:"last_tick_at,omitempty" doc:"The time of the last finished pass. Passes run every 15 minutes on :00, :15, :30 and :45, and once a minute after the server starts. Absent before the first; more than 15 minutes old means the recorder is not running"`
	LastTickMs            int64                 `json:"last_tick_ms" doc:"How long that pass took, in milliseconds"`
	SitesRecorded         int                   `json:"sites_recorded" doc:"Locations recorded in the last pass: those with coordinates and at least one active or paused camera of an account whose plan, in service, records the weather"`
	CamerasRecorded       int                   `json:"cameras_recorded" doc:"The cameras at those locations that make them ones to record"`
	PerSource             []WeatherSourceHealth `json:"per_source" doc:"One entry per source in use, counted since started_at"`
	OpenMeteoCallUnits    int64                 `json:"open_meteo_call_units_today" doc:"Open-Meteo call units used since 00:00 UTC by this server since it started: one per location asked for per pass"`
	Gaps                  []WeatherSiteGaps     `json:"gaps" doc:"Every location with a failed sample in the last 24 hours, by location id. A location recorded with no entry here had none. This is read from what was stored, so it survives a restart"`
	LocationsNoCoordinate []WeatherUncovered    `json:"locations_without_coordinates" doc:"Locations of accounts whose plan records the weather that have no coordinates, as of the last pass. Nothing can be recorded for one until its coordinates are set"`
}

type weatherRecorderOutput struct{ Body WeatherRecorder }

func weatherRecorder(h siteweather.Health) WeatherRecorder {
	out := WeatherRecorder{
		Enabled: h.Enabled, Sources: append([]string{}, h.Sources...), OpenMeteoCommercial: h.OpenMeteoKey,
		LastTickAt: utcTime(h.LastTickAt), LastTickMs: h.LastTickMs, SitesRecorded: h.Sites, CamerasRecorded: h.Cameras,
		OpenMeteoCallUnits: h.CallUnitsToday,
		PerSource:          []WeatherSourceHealth{}, Gaps: []WeatherSiteGaps{}, LocationsNoCoordinate: []WeatherUncovered{},
	}
	if !h.StartedAt.IsZero() {
		out.StartedAt = utcTime(&h.StartedAt)
	}
	for _, s := range h.PerSource {
		out.PerSource = append(out.PerSource, WeatherSourceHealth{Source: s.Source, LastOKAt: utcTime(s.LastOKAt),
			OK: s.OK, Failed: s.Failed, PausedUntil: utcTime(s.PausedUntil)})
	}
	for _, g := range h.Gaps {
		out.Gaps = append(out.Gaps, WeatherSiteGaps{LocationID: g.LocationID, Gaps: g.Gaps})
	}
	for _, u := range h.NoCoordinates {
		out.LocationsNoCoordinate = append(out.LocationsNoCoordinate, WeatherUncovered{LocationID: u.LocationID, AccountID: u.AccountID})
	}
	return out
}

func utcTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func registerWeatherRecorder(api huma.API, d Deps) {
	huma.Register(api, staffOp("get-weather-recorder", http.MethodGet, "/staff/weather/recorder", "See whether the weather is being recorded",
		"The weather recorder stores, every 15 minutes, what the weather was at each location of an account whose plan records it: "+
			"a weather model's value for the site, a measurement from the nearest National Weather Service station, satellite-detected lightning, and the NWS alerts in force. "+
			"This is its health: when it last ran, how many locations it recorded, how each source has done since the server started, "+
			"which locations had failed samples in the last 24 hours, and which paying locations cannot be recorded because they have no coordinates. "+
			"A sample that could not be taken is stored as a gap with its reason, so a location recorded with no gaps is complete; "+
			"`last_tick_at` more than 15 minutes old means the recorder is not running and nothing at all is being stored. "+
			"Locations of cameras with no account, of accounts with no plan, and of accounts whose service is off are never recorded. "+
			"503 `unavailable` on a server that has no recorder."),
		func(ctx context.Context, _ *struct{}) (*weatherRecorderOutput, error) {
			if d.WeatherRecorder == nil {
				return nil, fail(ctx, http.StatusServiceUnavailable, "the weather recorder is not available on this server")
			}
			h, err := d.WeatherRecorder(ctx)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "weather recorder lookup failed", err)
			}
			return &weatherRecorderOutput{Body: weatherRecorder(h)}, nil
		})
}
