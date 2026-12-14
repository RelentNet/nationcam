package apiv1

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// Staff gap fill of one location's weather record (DAN-577 step 5). What is
// fetched and written is internal/siteweather's (fill.go); this checks the
// request and shows the result.

// backfillsPerHour is how many fills staff may start in an hour, across the
// server: each one makes up to fifteen upstream requests.
const backfillsPerHour = 10

// backfillFutureSlack is how far past now `to` may be (clock skew).
const backfillFutureSlack = time.Minute

// WeatherBackfillSource is what one source did in a fill.
type WeatherBackfillSource struct {
	Source      string `json:"source" doc:"The source written: backfill:open-meteo (the weather model's own record of a past step) or backfill:nws:{station} (the station's observation history); backfill:nws while the location has no station yet" example:"backfill:nws:KNEW"`
	Missing     int    `json:"missing" doc:"Steps in the span with no good sample from this source, recorded or filled in earlier: 15-minute steps for the model, clock hours for a station. A gap row is not a good sample"`
	RowsWritten int    `json:"rows_written" doc:"Rows written for those steps"`
	Note        string `json:"note,omitempty" doc:"Why nothing, or not everything, was filled; absent when every missing step was. A fixed phrase (for example 'paused after a rate limit', 'not in use on this server', 'no NWS station known for the location yet', 'the upstream had no value for some steps') or a failure reason ('timeout', 'upstream 5xx', 'rate limited', 'upstream error', 'bad response')" example:"paused after a rate limit"`
}

// WeatherBackfill is the result of a staff gap fill.
type WeatherBackfill struct {
	LocationID     int32                   `json:"location_id"`
	RowsWritten    int                     `json:"rows_written" doc:"Rows written over every source. 0 when there were no gaps: a second fill of the same span writes nothing"`
	Requests       int                     `json:"requests" doc:"Upstream requests made"`
	DaysRecomputed int                     `json:"days_recomputed" doc:"Closed local days of the location worked out again because rows were filled into them. A stored day is only ever replaced by one worked out from at least as many samples"`
	Sources        []WeatherBackfillSource `json:"sources" doc:"One entry per source that could fill"`
}

type weatherBackfillInput struct {
	LocationID int32 `path:"location_id" minimum:"1"`
	Body       struct {
		From time.Time `json:"from" doc:"Start of the span, RFC 3339. No more than 92 days ago: older is not kept by the weather model's API" example:"2026-12-07T00:00:00Z"`
		To   time.Time `json:"to" doc:"End of the span, RFC 3339; after from and not in the future" example:"2026-12-14T00:00:00Z"`
	}
}

type weatherBackfillOutput struct{ Body WeatherBackfill }

func registerWeatherBackfill(api huma.API, d Deps) {
	fills := mw.NewRateLimiter(backfillsPerHour, time.Hour)
	huma.Register(api, staffOp("backfill-location-weather", http.MethodPost, "/staff/locations/{location_id}/weather/backfill",
		"Fill in a location's missing weather readings",
		"Fetches after the fact the weather readings the recorder missed at a location in a span (the server was down, a source failed), "+
			"from the two sources that keep a past: a National Weather Service station's observation history (the last 7 days) and the weather model's own record of its past 15-minute steps (the last 92 days; only on a server with a commercial Open-Meteo key). "+
			"Only steps with no good sample are asked for and written, and only for times the location was recorded: while one of its cameras stood there, never before the first. "+
			"What is written is never presented as recorded: every row has `backfilled: true` and a source under `backfill:`, a recorded row is never replaced, and a filled-in reading is never a photo's primary reading. "+
			"Lightning has no past to fetch and is never filled. The same is done for every recorded location once after the server starts. "+
			"422 when `to` is not after `from`, `from` is more than 92 days ago or `to` is in the future; 404 `location not found`; "+
			"409 when the location's weather is not recorded now (no coordinates, or no camera of an account whose plan records the weather and is in service); "+
			"429 past 10 fills an hour; 503 while a fill of the same location runs, while the live recorder has a source it would ask paused after a rate limit, or on a server that cannot fill. "+
			"A fill never costs a live reading: a rate limit it meets pauses only further fill requests to that upstream, never the live recorder. "+
			"Filled-in rows are stored under the account that owned the location at the time when a recorded row near them says so, else today's owner."),
		func(ctx context.Context, in *weatherBackfillInput) (*weatherBackfillOutput, error) {
			if d.WeatherBackfill == nil {
				return nil, fail(ctx, http.StatusServiceUnavailable, "the weather gap fill is not available on this server")
			}
			if _, err := oneLocation(ctx, d.Store, in.LocationID); err != nil {
				return nil, err
			}
			now := d.now()
			from, to := in.Body.From, in.Body.To
			switch {
			case !to.After(from):
				return nil, fail(ctx, http.StatusUnprocessableEntity, "to must be after from")
			case from.Before(now.Add(-siteweather.ModelPastDays * 24 * time.Hour)):
				return nil, fail(ctx, http.StatusUnprocessableEntity, "from is more than 92 days ago: no source keeps readings that old")
			case to.After(now.Add(backfillFutureSlack)):
				return nil, fail(ctx, http.StatusUnprocessableEntity, "to is in the future")
			}
			if !fills.Allow() {
				return nil, fail(ctx, http.StatusTooManyRequests, "too many weather fills this hour; try again later")
			}
			res, err := d.WeatherBackfill(ctx, in.LocationID, from, to)
			switch {
			case errors.Is(err, siteweather.ErrNotRecorded):
				return nil, fail(ctx, http.StatusConflict, "the location's weather is not recorded now: it needs coordinates and a camera of an account whose plan records the weather, in service")
			case errors.Is(err, siteweather.ErrFillRunning):
				return nil, fail(ctx, http.StatusServiceUnavailable, "a weather fill of this location is already running; try again in a few minutes")
			case errors.Is(err, siteweather.ErrSourcePaused):
				return nil, fail(ctx, http.StatusServiceUnavailable, "a weather source is paused after a rate limit; try again when the pause is over (at most 30 minutes)")
			case errors.Is(err, siteweather.ErrCannotFill):
				return nil, fail(ctx, http.StatusServiceUnavailable, "the weather gap fill is not available on this server")
			case err != nil:
				return nil, fail(ctx, http.StatusInternalServerError, "weather fill failed", err)
			}
			out := WeatherBackfill{LocationID: in.LocationID, RowsWritten: res.Written, Requests: res.Requests,
				DaysRecomputed: res.Days, Sources: []WeatherBackfillSource{}}
			for _, s := range res.Sources {
				out.Sources = append(out.Sources, WeatherBackfillSource{Source: s.Source, Missing: s.Missing, RowsWritten: s.Written, Note: s.Note})
			}
			return &weatherBackfillOutput{Body: out}, nil
		})
}
