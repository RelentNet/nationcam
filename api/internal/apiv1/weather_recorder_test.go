package apiv1

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

func TestGetWeatherRecorder(t *testing.T) {
	started := time.Date(2026, 12, 14, 2, 0, 0, 0, time.FixedZone("CST", -6*3600))
	tick := time.Date(2026, 12, 14, 9, 15, 0, 0, time.UTC)
	paused := tick.Add(20 * time.Minute)
	acct := int32(7)
	health := siteweather.Health{
		Enabled: true, StartedAt: started, Sources: []string{"open-meteo", "nws", "goes-glm"}, OpenMeteoKey: true,
		LastTickAt: &tick, LastTickMs: 840, Sites: 12, Cameras: 31, CallUnitsToday: 444,
		PerSource: []siteweather.SourceHealth{
			{Source: "open-meteo", OK: 400, Failed: 44, LastOKAt: &tick, PausedUntil: &paused},
			{Source: "nws", OK: 440},
		},
		Gaps:          []siteweather.SiteGaps{{LocationID: 3, Gaps: 5}},
		NoCoordinates: []siteweather.Uncovered{{LocationID: 9, AccountID: &acct}, {LocationID: 10}},
	}
	var failWith error
	var api huma.API
	store := newFakeStore()
	h := routerFor(t, Deps{Store: store, WeatherRecorder: func(context.Context) (siteweather.Health, error) {
		return health, failWith
	}}, &api)
	const path = "/v1/staff/weather/recorder"

	rec := call(t, h, http.MethodGet, path, staff(), nil)
	want(t, rec, 200, "recorder")
	got := decode[WeatherRecorder](t, rec.Body.Bytes())
	if !got.Enabled || got.StartedAt == nil || !got.StartedAt.Equal(started) || got.LastTickAt == nil || !got.LastTickAt.Equal(tick) ||
		got.LastTickMs != 840 || got.SitesRecorded != 12 || got.CamerasRecorded != 31 || got.OpenMeteoCallUnits != 444 ||
		!got.OpenMeteoCommercial || strings.Join(got.Sources, ",") != "open-meteo,nws,goes-glm" {
		t.Errorf("recorder = %+v", got)
	}
	if len(got.PerSource) != 2 || got.PerSource[0].Source != "open-meteo" || got.PerSource[0].OK != 400 || got.PerSource[0].Failed != 44 ||
		got.PerSource[0].LastOKAt == nil || got.PerSource[0].PausedUntil == nil || !got.PerSource[0].PausedUntil.Equal(paused) ||
		got.PerSource[1].LastOKAt != nil || got.PerSource[1].PausedUntil != nil {
		t.Errorf("per source = %+v", got.PerSource)
	}
	if len(got.Gaps) != 1 || got.Gaps[0] != (WeatherSiteGaps{LocationID: 3, Gaps: 5}) {
		t.Errorf("gaps = %+v", got.Gaps)
	}
	if n := got.LocationsNoCoordinate; len(n) != 2 || n[0].LocationID != 9 || n[0].AccountID == nil || *n[0].AccountID != 7 || n[1].AccountID != nil {
		t.Errorf("no coordinates = %+v", n)
	}
	// Times are UTC on the wire.
	if !strings.Contains(rec.Body.String(), `"started_at":"2026-12-14T08:00:00Z"`) {
		t.Errorf("started_at is not UTC: %s", rec.Body.String())
	}

	// Staff only: no credential, a signed-in member, and a token with every
	// scope a token can hold are all refused.
	tok := mustCreate(t, h, TokenScopes...).Token
	for who, tc := range map[string]struct {
		headers map[string]string
		status  int
	}{
		"no credential": {nil, 401},
		"a member":      {as("alice"), 403},
		"a token":       {bearer(tok), 403},
	} {
		if rec := call(t, h, http.MethodGet, path, tc.headers, nil); rec.Code != tc.status {
			t.Errorf("as %s: %d, want %d", who, rec.Code, tc.status)
		}
	}
	op := api.OpenAPI().Paths["/staff/weather/recorder"].Get
	if op == nil || op.OperationID != "get-weather-recorder" || op.Tags[0] != "Staff" || op.Extensions["x-session-only"] != true {
		t.Fatalf("get-weather-recorder in the spec = %+v", op)
	}

	// A store that fails: 500 with the request id and nothing of the error.
	failWith = errors.New(`pq: relation "site_observations" does not exist`)
	rec = call(t, h, http.MethodGet, path, staff(), nil)
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "site_observations") || strings.Contains(rec.Body.String(), "pq:") {
		t.Errorf("a failing store: %d %s", rec.Code, rec.Body.String())
	}

	// Switched off: 200, saying so, with empty lists rather than nulls.
	h = routerFor(t, Deps{Store: newFakeStore(), WeatherRecorder: func(context.Context) (siteweather.Health, error) {
		return siteweather.Health{}, nil
	}})
	rec = call(t, h, http.MethodGet, path, staff(), nil)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"enabled":false`) || strings.Contains(body, "null") ||
		strings.Contains(body, "started_at") || strings.Contains(body, "last_tick_at") ||
		!strings.Contains(body, `"sources":[]`) || !strings.Contains(body, `"gaps":[]`) || !strings.Contains(body, `"per_source":[]`) ||
		!strings.Contains(body, `"locations_without_coordinates":[]`) {
		t.Errorf("switched off: %d %s", rec.Code, body)
	}

	// No recorder on this server at all: 503.
	h, _, _ = testRouterWithStore(t)
	if rec := call(t, h, http.MethodGet, path, staff(), nil); rec.Code != 503 || decodeError(t, rec).Code != "unavailable" {
		t.Errorf("no recorder: %d %s", rec.Code, rec.Body.String())
	}
}
