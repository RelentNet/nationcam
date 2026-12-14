package apiv1

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// History and days (DAN-577 step 4): what the weather recorder stored for a
// location, read back. The stored samples, the alerts it saw, and each local
// day summed up and judged by the account's rules for a weather day.
//
// Every operation that names a location starts with siteRow, exactly as the
// live readings do: the same 404 for a location the caller may not see as
// for one that does not exist, the same 403 for a private location of an
// account that is not in service. None of them needs the location to have
// coordinates now (the record of a location whose coordinates were taken
// away is still its record), none asks a weather service, and none is gated
// by plan: an account that was never recorded gets empty lists and a note
// that says so.

const (
	// The most one call answers for.
	observationsMaxSpan = 31 * 24 * time.Hour
	alertHistoryMaxSpan = 366 * 24 * time.Hour
	weatherDaysMax      = 366
	// What a call covers when it names no span.
	observationsDefaultSpan = 24 * time.Hour
	alertHistoryDefaultSpan = 30 * 24 * time.Hour
	weatherDaysDefault      = 14

	noteNothingRecorded = "Nothing was recorded for this location in this span. Weather is recorded every 15 minutes at the locations of an account on a plan, from the day recording began; nothing earlier can be filled in here."
	noteZoneUnknown     = "This location's timezone is not known yet (the recorder finds it on its first pass), so days are cut at midnight UTC."
)

// siteZone is the timezone a location's days are cut in: the IANA zone the
// recorder stored for it. known false when there is none (or this server
// cannot load it): the days are then UTC days and the answer says so, rather
// than guessing from the coordinates or the state.
func (d Deps) siteZone(ctx context.Context, locationID int32) (tz *time.Location, known bool, err error) {
	m, err := d.Store.GetSiteWeatherMeta(ctx, locationID)
	if isNotFound(err) {
		return time.UTC, false, nil
	}
	if err != nil {
		return nil, false, fail(ctx, http.StatusInternalServerError, "timezone lookup failed", err)
	}
	if !m.Timezone.Valid || m.Timezone.String == "" {
		return time.UTC, false, nil
	}
	loc, lerr := time.LoadLocation(m.Timezone.String)
	if lerr != nil {
		return time.UTC, false, nil
	}
	return loc, true, nil
}

// ── Cursors ──────────────────────────────────────────────────────────

// A history cursor is the key of the last row of the page before: a time
// and a name.
func encodeKeyCursor(at time.Time, name string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + name))
}

func decodeKeyCursor(ctx context.Context, cursor string) (at time.Time, name string, ok bool, err error) {
	if cursor == "" {
		return time.Time{}, "", false, nil
	}
	if b, derr := base64.RawURLEncoding.DecodeString(cursor); derr == nil {
		if stamp, rest, found := strings.Cut(string(b), "|"); found {
			if t, perr := time.Parse(time.RFC3339Nano, stamp); perr == nil {
				return t, rest, true, nil
			}
		}
	}
	return time.Time{}, "", false, fail(ctx, http.StatusBadRequest, "cursor is not one this API issued")
}

// ── Shapes ───────────────────────────────────────────────────────────

// ObservationLightning is the satellite lightning part of a stored sample.
type ObservationLightning struct {
	Status         string   `json:"status" enum:"clear,caution,alert" doc:"As it stood at observed_at. alert: a strike within 10 miles in the 30 minutes before. caution: within 30 miles"`
	NearestMi      *float64 `json:"nearest_mi,omitempty"`
	Strikes10mi    *int32   `json:"strikes_10mi,omitempty"`
	Strikes30mi    *int32   `json:"strikes_30mi,omitempty"`
	AlertMinutes   *int     `json:"alert_minutes,omitempty" doc:"Minutes in alert in the 15 minutes up to observed_at"`
	CautionMinutes *int     `json:"caution_minutes,omitempty" doc:"Minutes in caution in the 15 minutes up to observed_at"`
}

// Observation is one stored sample: what one source said at one time, or
// that it could not be asked.
type Observation struct {
	Source          string                `json:"source" doc:"open-meteo (a weather model's value for the location's coordinates), nws:{station} (measured at the nearest National Weather Service station), goes-glm (satellite-detected lightning) or station:{id} (measured on the site); backfill:… for a sample fetched after the fact" example:"open-meteo"`
	Kind            string                `json:"kind" enum:"observed,model,reanalysis"`
	ObservedAt      time.Time             `json:"observed_at" doc:"The time the sample is for. A sample belongs to the time it ends at"`
	RecordedAt      time.Time             `json:"recorded_at" doc:"When it was stored"`
	Status          string                `json:"status" enum:"ok,failed" doc:"failed: a gap row. The source was asked and did not answer; the row has no values"`
	Reason          string                `json:"reason,omitempty" doc:"For a gap row, why: timeout, upstream 5xx, rate limited, feed stale, upstream error, bad response or station silent"`
	Backfilled      bool                  `json:"backfilled" doc:"true: fetched after the fact, not recorded at the time"`
	DistanceMi      *float64              `json:"distance_mi,omitempty" doc:"How far the measuring station is from the location; absent for a reading at the location itself"`
	TempF           *float64              `json:"temp_f,omitempty"`
	FeelsF          *float64              `json:"feels_f,omitempty"`
	HumidityPct     *float64              `json:"humidity_pct,omitempty"`
	WindMph         *float64              `json:"wind_mph,omitempty"`
	GustMph         *float64              `json:"gust_mph,omitempty"`
	WindDirDeg      *float64              `json:"wind_dir_deg,omitempty"`
	PrecipIn        *float64              `json:"precip_in,omitempty" doc:"Rain over precip_interval_s up to observed_at, in inches"`
	PrecipIntervalS *int32                `json:"precip_interval_s,omitempty"`
	VisibilityMi    *float64              `json:"visibility_mi,omitempty"`
	CloudCoverPct   *float64              `json:"cloud_cover_pct,omitempty"`
	WeatherCode     *int                  `json:"weather_code,omitempty" doc:"The WMO weather code"`
	Condition       string                `json:"condition,omitempty" doc:"The weather code in words"`
	Lightning       *ObservationLightning `json:"lightning,omitempty" doc:"Only on a goes-glm sample. Satellite detection (NOAA GOES), informational only: not a certified safety system"`
}

func observation(row db.ListSiteObservationsPageRow) Observation {
	r := siteweather.ReadingOf(row)
	out := Observation{
		Source: r.Source, Kind: r.Kind, ObservedAt: r.ObservedAt.UTC(), RecordedAt: row.RecordedAt.UTC(),
		Status: r.Status, Reason: r.Error, Backfilled: siteweather.FilledLater(r),
		DistanceMi: r2(r.DistanceMi), TempF: r2(r.TempF), FeelsF: r2(r.FeelsF), HumidityPct: r2(r.HumidityPct),
		WindMph: r2(r.WindMph), GustMph: r2(r.GustMph), WindDirDeg: r2(r.WindDirDeg),
		PrecipIn: r2(r.PrecipIn), PrecipIntervalS: r.PrecipIntervalS,
		VisibilityMi: r2(r.VisibilityMi), CloudCoverPct: r2(r.CloudCoverPct),
	}
	if r.WeatherCode != nil {
		code := int(*r.WeatherCode)
		out.WeatherCode, out.Condition = &code, siteweather.Condition(code)
	}
	if r.LightningStatus != "" {
		l := &ObservationLightning{Status: r.LightningStatus, NearestMi: r2(r.LightningNearestMi),
			Strikes10mi: r.Strikes10mi, Strikes30mi: r.Strikes30mi}
		if r.LightningAlertMin != nil {
			n := int(*r.LightningAlertMin)
			l.AlertMinutes = &n
		}
		if r.LightningCautionMin != nil {
			n := int(*r.LightningCautionMin)
			l.CautionMinutes = &n
		}
		out.Lightning = l
	}
	return out
}

type observationsInput struct {
	LocationID int32     `path:"location_id" minimum:"1" doc:"The location"`
	From       time.Time `query:"from" doc:"The start of the span, ISO 8601; samples after it are returned. Left out: 24 hours before to"`
	To         time.Time `query:"to" doc:"The end of the span, ISO 8601; samples up to and at it are returned. Left out: now. At most 31 days after from"`
	Source     string    `query:"source" maxLength:"80" doc:"Only this source, by its exact id" example:"open-meteo"`
	Limit      int       `query:"limit" minimum:"1" maximum:"1000" default:"200" doc:"How many to return"`
	Cursor     string    `query:"cursor" doc:"The next_cursor of the previous page; leave out for the first page"`
}

type observationsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Data       []Observation `json:"data" doc:"Oldest first"`
		NextCursor string        `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
		From       time.Time     `json:"from" doc:"The span answered for"`
		To         time.Time     `json:"to"`
		Note       string        `json:"note,omitempty" doc:"Present when nothing was recorded in the span, with why that can be"`
	}
}

// AlertRecord is a National Weather Service alert the recorder saw in force
// at a location.
type AlertRecord struct {
	ID          string     `json:"id" doc:"The NWS product id"`
	Source      string     `json:"source" example:"nws"`
	Event       string     `json:"event" example:"Severe Thunderstorm Warning"`
	Severity    string     `json:"severity" doc:"As the NWS gave it: Extreme, Severe, Moderate, Minor or Unknown"`
	Headline    string     `json:"headline,omitempty"`
	Onset       *time.Time `json:"onset,omitempty" doc:"When the NWS said it begins"`
	Ends        *time.Time `json:"ends,omitempty" doc:"When the NWS said it ends"`
	FirstSeenAt time.Time  `json:"first_seen_at" doc:"When the recorder first saw it in force"`
	LastSeenAt  time.Time  `json:"last_seen_at" doc:"When the recorder last saw it in force. The recorder looks every 15 minutes"`
}

type alertHistoryInput struct {
	LocationID int32     `path:"location_id" minimum:"1" doc:"The location"`
	From       time.Time `query:"from" doc:"The start of the span, ISO 8601. Left out: 30 days before to"`
	To         time.Time `query:"to" doc:"The end of the span, ISO 8601. Left out: now. At most 366 days after from"`
	Limit      int       `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"How many to return"`
	Cursor     string    `query:"cursor" doc:"The next_cursor of the previous page; leave out for the first page"`
}

type alertHistoryOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Data       []AlertRecord `json:"data" doc:"Newest first"`
		NextCursor string        `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
		From       time.Time     `json:"from" doc:"The span answered for"`
		To         time.Time     `json:"to"`
		Note       string        `json:"note,omitempty" doc:"Present when the list is empty: no alert was seen in the span, which is not the same as none having been issued if the location was not being recorded then"`
	}
}

// WeatherDaySource is one source's figures for a day. A figure is absent
// when the source gave none: unknown, never zero.
type WeatherDaySource struct {
	Source          string   `json:"source" example:"open-meteo"`
	Kind            string   `json:"kind" enum:"observed,model,reanalysis"`
	RainIn          *float64 `json:"rain_in,omitempty" doc:"Rain total, inches, over the rain steps that have a figure. For an NWS station each clock hour counts once, from the report nearest the top of the hour (within 10 minutes): the station reports a rolling hour, so summing every report would count rain twice"`
	RainHours       *float64 `json:"rain_hours,omitempty" doc:"How long it rained, hours"`
	MaxWindMph      *float64 `json:"max_wind_mph,omitempty"`
	MaxGustMph      *float64 `json:"max_gust_mph,omitempty"`
	MinTempF        *float64 `json:"min_temp_f,omitempty"`
	MaxTempF        *float64 `json:"max_temp_f,omitempty"`
	Samples         int      `json:"samples" doc:"How many of the day's steps have a good sample (a step is 15 minutes for the model, an hour for a station)"`
	ExpectedSamples int      `json:"expected_samples" doc:"How many steps the day has: 96 or 24 on most days, fewer and more on the days the clocks change, and only the steps so far for a day that is not over"`
	Coverage        float64  `json:"coverage" minimum:"0" maximum:"1" doc:"samples / expected_samples"`
	RainSamples     int      `json:"rain_samples" doc:"How many of the day's rain steps have a rain figure: clock hours for a station (one report each, the one nearest the top of the hour), the source's step otherwise. A sample with no precipitation value is not a rain sample: stations often report none"`
	RainExpected    int      `json:"rain_expected" doc:"How many rain steps the day has"`
	RainCoverage    float64  `json:"rain_coverage" minimum:"0" maximum:"1" doc:"rain_samples / rain_expected: what the rain rule is judged on"`
	Backfilled      bool     `json:"backfilled" doc:"true: the source's readings were fetched after the fact (its id starts backfill:), not recorded at the time. Such a source is listed after the recorded ones, and is primary only on a day no recorded source has coverage_threshold of its samples"`
}

// WeatherDay is one local day at a location.
type WeatherDay struct {
	Day           string             `json:"day" doc:"The location's own local day, YYYY-MM-DD" example:"2027-03-01"`
	From          time.Time          `json:"from" doc:"The span the figures are for: the whole local day, or the rules' working hours on it"`
	To            time.Time          `json:"to"`
	Complete      bool               `json:"complete" doc:"false: the day (or its working hours) is not over; the figures are so far"`
	Closed        bool               `json:"closed" doc:"true: read from the summary stored when the day was closed. false: worked out now from the stored samples, by the same sums"`
	PrimarySource *string            `json:"primary_source" nullable:"true" doc:"The source whose figures stand for the day: the best-ranked one with at least coverage_threshold of its samples (a station on the site, then the weather model, then the nearest NWS station, then anything filled in later). null when no source has that much. The rules are judged on every source, not only this one: see weather_day"`
	Sources       []WeatherDaySource `json:"sources" doc:"Every weather source with a row that day, best first"`

	LightningAlertMinutes    *int    `json:"lightning_alert_minutes,omitempty" doc:"Minutes with satellite-detected lightning within 10 miles. Absent when no lightning status was recorded: unknown, never zero"`
	LightningCautionMinutes  *int    `json:"lightning_caution_minutes,omitempty" doc:"The same within 30 miles"`
	LightningSamples         int     `json:"lightning_samples"`
	LightningExpectedSamples int     `json:"lightning_expected_samples"`
	LightningCoverage        float64 `json:"lightning_coverage" minimum:"0" maximum:"1"`

	Alerts     []siteweather.DayAlert `json:"alerts" doc:"NWS alerts the recorder saw in force during the span, most severe first. An alert counts from its onset only on a day the recorder was recording there; otherwise from when the recorder first saw it"`
	WeatherDay siteweather.Verdict    `json:"weather_day" doc:"Whether the day is a weather day under the rules returned with this list. Worked out for this answer, never stored"`
}

type weatherDaysInput struct {
	LocationID int32  `path:"location_id" minimum:"1" doc:"The location"`
	From       string `query:"from" pattern:"^\\d{4}-\\d{2}-\\d{2}$" doc:"The first local day, YYYY-MM-DD. Left out: 13 days before to"`
	To         string `query:"to" pattern:"^\\d{4}-\\d{2}-\\d{2}$" doc:"The last local day, YYYY-MM-DD. Left out, or a day still to come: today at the location. At most 366 days"`
}

type weatherDaysOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		LocationID        int32             `json:"location_id"`
		Timezone          string            `json:"timezone" doc:"The IANA timezone the days are cut in" example:"America/Chicago"`
		TimezoneKnown     bool              `json:"timezone_known" doc:"false: the location's own timezone is not known yet and the days are UTC days"`
		Rules             siteweather.Rules `json:"rules" doc:"The rules every weather_day flag in this answer was judged by: those of rules_account_id, or the defaults"`
		RulesAccountID    *int32            `json:"rules_account_id" nullable:"true" doc:"The account whose rules judged the days: the caller's own account that gives them access to the location. For a member of the location's account, for its tokens and for NationCam staff that is the location's account; for a caller who reaches a public location through a camera of theirs standing there, the account of that camera (a token: its own account). null when there is none (a location with no account): the defaults"`
		RulesDefault      bool              `json:"rules_default" doc:"true: that account has set no rules of its own (or there is none), and the defaults were used"`
		CoverageThreshold float64           `json:"coverage_threshold" doc:"The share of its expected samples a source needs for its figures to say a rule was not met. A day that met no rule is none only when some source has this much, and each rule was judged on a source with this much of what it reads; otherwise unknown"`
		Note              string            `json:"note,omitempty" doc:"Present when nothing was recorded in the span (data is then empty), or when the timezone is not known"`
		Data              []WeatherDay      `json:"data" doc:"Newest day first. Every day of the span is listed once anything was recorded in it, the days with no sample included (flagged unknown)"`
	}
}

type dayRulesBody struct {
	Rules     siteweather.Rules `json:"rules" doc:"The rules in force for the account"`
	IsDefault bool              `json:"is_default" doc:"true: the account has set none of its own and these are the defaults"`
	Defaults  siteweather.Rules `json:"defaults" doc:"What an account that sets none uses"`
}

type dayRulesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         dayRulesBody
}

type setDayRulesInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	Body      struct {
		Rules optional[siteweather.Rules] `json:"rules" doc:"The whole set of rules: a rule left out is not applied. null goes back to the defaults"`
	}
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func weatherDay(d siteweather.Day, rules siteweather.Rules, complete, closed bool) WeatherDay {
	out := WeatherDay{Day: d.Day, From: d.From.UTC(), To: d.To.UTC(), Complete: complete, Closed: closed,
		Sources: make([]WeatherDaySource, 0, len(d.Sources)), Alerts: d.Alerts,
		LightningAlertMinutes: d.LightningAlertMin, LightningCautionMinutes: d.LightningCautionMin,
		LightningSamples: d.LightningSamples, LightningExpectedSamples: d.LightningExpected,
		WeatherDay: siteweather.Evaluate(d, rules, complete)}
	if d.LightningExpected > 0 {
		out.LightningCoverage = round2(math.Min(1, float64(d.LightningSamples)/float64(d.LightningExpected)))
	}
	if out.Alerts == nil {
		out.Alerts = []siteweather.DayAlert{}
	}
	if p := d.Primary(); p != nil {
		src := p.Source
		out.PrimarySource = &src
	}
	for _, s := range d.Sources {
		out.Sources = append(out.Sources, WeatherDaySource{Source: s.Source, Kind: s.Kind,
			RainIn: r2(s.RainIn), RainHours: r2(s.RainHours), MaxWindMph: r2(s.MaxWindMph), MaxGustMph: r2(s.MaxGustMph),
			MinTempF: r2(s.MinTempF), MaxTempF: r2(s.MaxTempF),
			Samples: s.Samples, ExpectedSamples: s.ExpectedSamples, Coverage: round2(s.Coverage()),
			RainSamples: s.RainSamples, RainExpected: s.RainExpected, RainCoverage: round2(s.RainCoverage()),
			Backfilled: strings.HasPrefix(s.Source, siteweather.PrefixBackfill)})
	}
	return out
}

// accountDayRules is the rules an account's days are judged by: its own, or
// the defaults when it has set none. A location with no account, and rules
// this build cannot read or would refuse, are judged by the defaults too,
// and the answer says they are the defaults.
func (d Deps) accountDayRules(ctx context.Context, accountID *int32) (rules siteweather.Rules, isDefault bool, err error) {
	if accountID == nil {
		return siteweather.DefaultRules(), true, nil
	}
	raw, err := d.Store.GetAccountWeatherDayRules(ctx, *accountID)
	if isNotFound(err) {
		return siteweather.DefaultRules(), true, nil
	}
	if err != nil {
		return rules, false, fail(ctx, http.StatusInternalServerError, "weather-day rules lookup failed", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return siteweather.DefaultRules(), true, nil
	}
	if json.Unmarshal(raw, &rules) != nil {
		return siteweather.DefaultRules(), true, nil
	}
	if field, _ := rules.Validate(); field != "" {
		return siteweather.DefaultRules(), true, nil
	}
	return rules, false, nil
}

// rulesAccount is the account whose rules judge a caller's weather days at a
// location: the caller's own account that gives them access to it. A token:
// its account (oneLocation only lets a token see its own account's
// locations, and the camera path needs a camera of that account). A member
// of the location's account and NationCam staff: the location's account. A
// caller who reaches a public location of another account (or of none)
// through a camera of theirs standing there: that camera's account, the
// lowest when several. Another account's rules are never used for, or shown
// to, someone who is not its member. nil: the defaults.
func (d Deps) rulesAccount(ctx context.Context, row db.ListLocationsV1Row, viaCamera bool) (*int32, error) {
	p := caller(ctx)
	switch {
	case p.Kind == "token":
		id := p.AccountID
		return &id, nil
	case !viaCamera:
		return row.AccountID, nil
	}
	id, err := d.Store.ViewableCameraAccountAt(ctx, db.ViewableCameraAccountAtParams{UserID: p.UserID, LocationID: row.SublocationID})
	if err != nil && !isNotFound(err) {
		return nil, fail(ctx, http.StatusInternalServerError, "camera lookup failed", err)
	}
	if id == 0 {
		return nil, nil
	}
	return &id, nil
}

// weatherDays works out the days of a span for a location.
func (d Deps) weatherDays(ctx context.Context, locationID int32, tz *time.Location, zoneKnown bool, rules siteweather.Rules, days []string) ([]WeatherDay, error) {
	now := d.now()
	today := siteweather.LocalDay(now, tz)

	// The days closed by the recorder, usable when they were cut in the zone
	// the location has now and the rules judge the whole day.
	closed := map[string][]siteweather.DayRow{}
	if zoneKnown && rules.Hours == nil {
		rows, err := d.Store.ListSiteDays(ctx, db.ListSiteDaysParams{LocationID: locationID, FromDay: pgDay(days[0]), ToDay: pgDay(days[len(days)-1])})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "stored days lookup failed", err)
		}
		for _, r := range rows {
			if day := r.Day.Time.Format("2006-01-02"); r.Day.Valid && r.Timezone == tz.String() && day < today {
				closed[day] = append(closed[day], siteweather.DayRowOf(r))
			}
		}
	}

	// Every other day is worked out from the stored samples: one read for
	// the span they cover, cut into days in one pass (DaySlices), so a year
	// costs one read and one walk over it, not one walk per day. A span that
	// holds more samples than one read takes is refused, never summed from
	// part of them.
	var open []string
	var bounds [][2]time.Time
	for _, day := range days {
		if _, ok := closed[day]; ok {
			continue
		}
		from, to, _ := siteweather.DayBounds(day, tz)
		open = append(open, day)
		bounds = append(bounds, [2]time.Time{from, to})
	}
	byDay := map[string][]siteweather.Reading{}
	var spans []siteweather.AlertSpan
	if len(open) > 0 {
		readings, alerts, err := siteweather.Stored(ctx, d.Store, locationID, bounds[0][0], bounds[len(bounds)-1][1])
		if errors.Is(err, siteweather.ErrTooManySamples) {
			return nil, fail(ctx, http.StatusUnprocessableEntity, "this span holds more stored samples than one call reads; ask for fewer days")
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "stored conditions lookup failed", err)
		}
		spans = alerts
		for i, rows := range siteweather.DaySlices(readings, bounds) {
			byDay[open[i]] = rows
		}
	}

	out := make([]WeatherDay, 0, len(days))
	for i := len(days) - 1; i >= 0; i-- { // newest first
		day := days[i]
		if rows, ok := closed[day]; ok {
			out = append(out, weatherDay(siteweather.DayOfRows(day, tz, rows), rules, true, true))
			continue
		}
		from, to, ok := rules.Window(day, tz)
		if !ok {
			from, to, _ = siteweather.DayBounds(day, tz)
		}
		complete := !now.Before(to)
		upTo := to
		if !complete {
			upTo = now
		}
		sum := siteweather.SummariseSpan(byDay[day], spans, day, tz, from, upTo)
		sum.To = to
		out = append(out, weatherDay(sum, rules, complete, false))
	}
	return out, nil
}

func pgDay(day string) pgtype.Date {
	y, m, d, ok := siteweather.ParseDay(day)
	if !ok {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}
}

// ── Operations ───────────────────────────────────────────────────────

func registerSiteHistory(api huma.API, d Deps) {
	store := d.Store
	tags := []string{tagSite}
	who := " The location is read by id under the same rule as its live conditions: a token of its account, a member of its account (a restricted viewer only where a camera was picked for them), NationCam staff, or, for a public approved location, a caller who may view a camera that stands there. " +
		"Anything else answers 404, the same as an id that does not exist. 403 for a private location of an account that is not in service. " +
		"It reads only what is stored: no weather service is asked, no plan is needed, and a location that was never recorded answers an empty list with a note."

	huma.Register(api, huma.Operation{
		OperationID: "list-location-observations",
		Method:      http.MethodGet,
		Path:        "/locations/{location_id}/observations",
		Summary:     "List the weather samples stored for one of an account's locations",
		Description: "Every sample the weather recorder stored for the location in a span of at most 31 days, oldest first: one row per source per time, each labelled with what it is (a weather model's value for the coordinates, a measurement at the nearest NWS station with its distance, or satellite-detected lightning). " +
			"A sample that could not be taken is a row too (status failed, with the reason and no values), so a time with no row at all means the recorder was not running or the location was not being recorded. " +
			"A sample belongs to the time it ends at: the span is after `from` up to and including `to`. " +
			"Lightning is satellite detection (NOAA GOES), informational only: not a certified safety system. Weather data by Open-Meteo.com." + who,
		Tags:     tags,
		Security: requires(scopeReadWeather),
	}, func(ctx context.Context, in *observationsInput) (*observationsOutput, error) {
		row, err := d.siteRow(ctx, in.LocationID)
		if err != nil {
			return nil, err
		}
		from, to, err := span(ctx, d.now(), in.From, in.To, observationsDefaultSpan, observationsMaxSpan, "31 days")
		if err != nil {
			return nil, err
		}
		arg := db.ListSiteObservationsPageParams{LocationID: row.SublocationID, Since: from, Until: to, RowLimit: int32(in.Limit) + 1}
		if in.Source != "" {
			arg.Source = pgtype.Text{String: in.Source, Valid: true}
		}
		if at, name, ok, err := decodeKeyCursor(ctx, in.Cursor); err != nil {
			return nil, err
		} else if ok {
			arg.AfterAt, arg.AfterSource = pgtype.Timestamptz{Time: at, Valid: true}, name
		}
		rows, err := store.ListSiteObservationsPage(ctx, arg)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "stored conditions lookup failed", err)
		}
		out := &observationsOutput{CacheControl: sitePrivateCache}
		out.Body.From, out.Body.To = from, to
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			lastRow := rows[len(rows)-1]
			out.Body.NextCursor = encodeKeyCursor(lastRow.ObservedAt, lastRow.Source)
		}
		out.Body.Data = make([]Observation, len(rows))
		for i, r := range rows {
			out.Body.Data[i] = observation(r)
		}
		if len(rows) == 0 && in.Cursor == "" {
			out.Body.Note = noteNothingRecorded
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-location-alert-history",
		Method:      http.MethodGet,
		Path:        "/locations/{location_id}/alerts/history",
		Summary:     "List the weather alerts that were in force at one of an account's locations",
		Description: "The National Weather Service watches, warnings and advisories the weather recorder saw in force at the location during a span of at most 366 days, newest first, each with when the NWS said it begins and ends and when the recorder first and last saw it. " +
			"The recorder looks every 15 minutes, and only while the location is being recorded: an alert issued and withdrawn between two looks, or while the location was not recorded, is not here." + who,
		Tags:     tags,
		Security: requires(scopeReadWeather),
	}, func(ctx context.Context, in *alertHistoryInput) (*alertHistoryOutput, error) {
		row, err := d.siteRow(ctx, in.LocationID)
		if err != nil {
			return nil, err
		}
		from, to, err := span(ctx, d.now(), in.From, in.To, alertHistoryDefaultSpan, alertHistoryMaxSpan, "366 days")
		if err != nil {
			return nil, err
		}
		arg := db.ListSiteAlertHistoryParams{LocationID: row.SublocationID, Since: from, Until: to, RowLimit: int32(in.Limit) + 1}
		if at, id, ok, err := decodeKeyCursor(ctx, in.Cursor); err != nil {
			return nil, err
		} else if ok {
			arg.BeforeSeen, arg.BeforeID = pgtype.Timestamptz{Time: at, Valid: true}, id
		}
		rows, err := store.ListSiteAlertHistory(ctx, arg)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "stored alerts lookup failed", err)
		}
		out := &alertHistoryOutput{CacheControl: sitePrivateCache}
		out.Body.From, out.Body.To = from, to
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			lastRow := rows[len(rows)-1]
			out.Body.NextCursor = encodeKeyCursor(lastRow.FirstSeenAt, lastRow.AlertID)
		}
		out.Body.Data = make([]AlertRecord, len(rows))
		for i, r := range rows {
			a := AlertRecord{ID: r.AlertID, Source: r.Source, Event: r.Event, Severity: r.Severity, Headline: r.Headline,
				FirstSeenAt: r.FirstSeenAt.UTC(), LastSeenAt: r.LastSeenAt.UTC()}
			if r.Onset.Valid {
				t := r.Onset.Time.UTC()
				a.Onset = &t
			}
			if r.Ends.Valid {
				t := r.Ends.Time.UTC()
				a.Ends = &t
			}
			out.Body.Data[i] = a
		}
		if len(rows) == 0 && in.Cursor == "" {
			out.Body.Note = "No alert was seen in force at this location in this span. Alerts are looked for every 15 minutes while a location is being recorded (the locations of an account on a plan); an alert from a time it was not recorded is not here."
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-location-weather-days",
		Method:      http.MethodGet,
		Path:        "/locations/{location_id}/weather-days",
		Summary:     "List what the weather was, day by day, at one of an account's locations",
		Description: "One line per local day, newest first, for at most 366 days: per source the rain total, the hours with rain, the strongest wind and gust and the lowest and highest temperature, with how many samples the figures rest on and how many a full day has; the minutes of satellite-detected lightning within 10 and 30 miles; the NWS alerts in force; and whether the day is a weather day under the rules of `rules_account_id`: the caller's own account that gives them access, never another account's. " +
			"A day is the location's own local day, midnight to midnight in the timezone returned (23 or 25 hours on the days the clocks change), not the archive's Chicago day. When the location's timezone is not known yet the days are UTC days and `timezone_known` is false. " +
			"The flag is worked out for each answer from the rules returned with it and is never stored. Every source is judged on its own: `weather_day` when any source met a rule (the reason names the source, whether it is measured or a model, and how much of its samples it had), or the satellite or the NWS did; `none` only when at least one source has 75% of its samples and no rule was met by any, each rule judged on a source with 75% of what that rule reads (rain: of its rain steps); `unknown` otherwise (nothing or too little recorded, whatever the rules, no source gave the figure a rule reads, or the day is not over), with the reason. A thinly recorded day is never called `none`. " +
			"The NWS rule reads the alerts the recorder saw; an alert it missed during an outage cannot be told from none. An alert counts on a day from its onset only if the recorder was recording there that day; otherwise from when the recorder first saw it. " +
			"With working hours in the rules every figure is for those hours only. Days the recorder closed (after 02:00 local the next day) are read from their stored summary, and closed again whenever a sample or alert is stored for them later (a gap filled in, for one), up to 7 days back; today and any day not closed are worked out by the same sums from the stored samples. " +
			"A span holding more samples than one call reads is a 422 asking for fewer days; the answer is never cut short. " +
			"Lightning is satellite detection (NOAA GOES), informational only: not a certified safety system. Weather data by Open-Meteo.com." + who,
		Tags:     tags,
		Security: requires(scopeReadWeather),
	}, func(ctx context.Context, in *weatherDaysInput) (*weatherDaysOutput, error) {
		row, viaCamera, err := d.siteAccess(ctx, in.LocationID)
		if err != nil {
			return nil, err
		}
		tz, zoneKnown, err := d.siteZone(ctx, row.SublocationID)
		if err != nil {
			return nil, err
		}
		today := siteweather.LocalDay(d.now(), tz)
		to := in.To
		if _, _, _, ok := siteweather.ParseDay(to); to != "" && !ok {
			return nil, invalid(ctx, "query.to", "is not a day")
		}
		if to == "" || to > today {
			to = today
		}
		from := in.From
		if _, _, _, ok := siteweather.ParseDay(from); from != "" && !ok {
			return nil, invalid(ctx, "query.from", "is not a day")
		}
		if from == "" {
			from = to
			for i := 1; i < weatherDaysDefault; i++ {
				from = siteweather.PrevDay(from)
			}
		}
		if from > to {
			return nil, invalid(ctx, "query.from", "must not be after to (or after today at the location)")
		}
		var days []string
		for day := from; day <= to; day = siteweather.NextDay(day) {
			if len(days) == weatherDaysMax {
				return nil, invalid(ctx, "query.from", "at most 366 days in one call")
			}
			days = append(days, day)
		}
		rulesAccount, err := d.rulesAccount(ctx, row, viaCamera)
		if err != nil {
			return nil, err
		}
		rules, isDefault, err := d.accountDayRules(ctx, rulesAccount)
		if err != nil {
			return nil, err
		}
		data, err := d.weatherDays(ctx, row.SublocationID, tz, zoneKnown, rules, days)
		if err != nil {
			return nil, err
		}
		out := &weatherDaysOutput{CacheControl: sitePrivateCache}
		b := &out.Body
		b.LocationID, b.Timezone, b.TimezoneKnown = row.SublocationID, tz.String(), zoneKnown
		b.Rules, b.RulesAccountID, b.RulesDefault, b.CoverageThreshold = rules, rulesAccount, isDefault, siteweather.MinCoverage
		recorded := false
		for _, day := range data {
			if len(day.Sources) > 0 || day.LightningExpectedSamples > 0 || len(day.Alerts) > 0 {
				recorded = true
				break
			}
		}
		switch {
		case !recorded:
			b.Data, b.Note = []WeatherDay{}, noteNothingRecorded
		case !zoneKnown:
			b.Data, b.Note = data, noteZoneUnknown
		default:
			b.Data = data
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-account-weather-day-rules",
		Method:      http.MethodGet,
		Path:        "/accounts/{account_id}/weather-day-rules",
		Summary:     "Get an account's rules for what counts as a weather day",
		Description: "The rules `list-location-weather-days` judges the days of the account's locations by: the account's own, or the defaults when it has set none (0.10 in of rain, a 30 mph gust, 30 minutes of satellite-detected lightning within 10 miles, an NWS alert that is Severe or worse; no temperature rule; the whole day). " +
			"Any member of the account, a token of it, or NationCam staff. An account the caller does not belong to answers 404.",
		Tags:     tags,
		Security: requires(scopeReadWeather),
	}, func(ctx context.Context, in *accountPath) (*dayRulesOutput, error) {
		if _, ok, err := viewOf(ctx, store, &in.AccountID); err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
		} else if !ok {
			return nil, fail(ctx, http.StatusNotFound, "account not found")
		}
		if _, err := store.GetAccountV1(ctx, in.AccountID); isNotFound(err) {
			return nil, fail(ctx, http.StatusNotFound, "account not found")
		} else if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "account lookup failed", err)
		}
		rules, isDefault, err := d.accountDayRules(ctx, &in.AccountID)
		if err != nil {
			return nil, err
		}
		return &dayRulesOutput{CacheControl: sitePrivateCache, Body: dayRulesBody{Rules: rules, IsDefault: isDefault, Defaults: siteweather.DefaultRules()}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-account-weather-day-rules",
		Method:      http.MethodPut,
		Path:        "/accounts/{account_id}/weather-day-rules",
		Summary:     "Set an account's rules for what counts as a weather day",
		Description: "Replaces the account's rules. The body's `rules` is the whole set: a rule left out is not applied, and at least one must be set; `null` goes back to the defaults. " +
			"Ranges: rain 0.01 to 20 in, gust 5 to 200 mph, temperatures -80 to 130 (low) and 150 (high) °F with the low below the high, lightning 1 to 1440 minutes, NWS severity Minor, Moderate, Severe or Extreme, working hours HH:MM with the end after the start (24:00 for midnight). Anything else is 422. " +
			"Nothing stored changes: the flags are worked out from the rules each time the days are read, so new rules apply to every past day at once. " +
			"An admin of the account, a token of it that holds both scopes, or NationCam staff. A viewer gets 403; anyone else 404.",
		Tags:     tags,
		Security: requires(scopeReadWeather, "write:locations"),
	}, func(ctx context.Context, in *setDayRulesInput) (*dayRulesOutput, error) {
		if err := mayManage(ctx, store, in.AccountID, "only an admin of this account can change its weather-day rules"); err != nil {
			return nil, err
		}
		var stored json.RawMessage // nil: the column is set to NULL, the defaults
		switch {
		case !in.Body.Rules.Sent:
			return nil, invalid(ctx, "body.rules", "is required: the rules, or null for the defaults")
		case !in.Body.Rules.Null:
			if field, problem := in.Body.Rules.Value.Validate(); field != "" {
				if field != "rules" {
					field = "rules." + field
				}
				return nil, invalid(ctx, "body."+field, problem)
			}
			b, err := json.Marshal(in.Body.Rules.Value)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "weather-day rules could not be stored", err)
			}
			stored = b
		}
		n, err := store.SetAccountWeatherDayRules(ctx, db.SetAccountWeatherDayRulesParams{AccountID: in.AccountID, Rules: stored})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "weather-day rules could not be stored", err)
		}
		if n == 0 {
			return nil, fail(ctx, http.StatusNotFound, "account not found")
		}
		rules, isDefault, err := d.accountDayRules(ctx, &in.AccountID)
		if err != nil {
			return nil, err
		}
		return &dayRulesOutput{CacheControl: sitePrivateCache, Body: dayRulesBody{Rules: rules, IsDefault: isDefault, Defaults: siteweather.DefaultRules()}}, nil
	})
}

// span is the span of time a history call answers for: the caller's, or
// the default ending now; 422 when it is backwards or longer than the most
// one call covers.
func span(ctx context.Context, now, from, to time.Time, def, most time.Duration, mostWords string) (time.Time, time.Time, error) {
	if to.IsZero() {
		to = now
	}
	if from.IsZero() {
		from = to.Add(-def)
	}
	switch {
	case !to.After(from):
		return from, to, invalid(ctx, "query.to", "must be after from")
	case to.Sub(from) > most:
		return from, to, invalid(ctx, "query.from", "at most "+mostWords+" in one call")
	}
	return from.UTC(), to.UTC(), nil
}
