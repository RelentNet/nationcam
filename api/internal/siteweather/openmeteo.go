package siteweather

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Open-Meteo, slim: exactly the ten `current` variables the record keeps, for
// up to OpenMeteoBatch coordinates in one request. It is not the public
// weather fetch (handler/weather.go), which asks for far more.

const (
	// OpenMeteoCustomerURL is the host of Open-Meteo's paid API, the only one
	// this client calls: the free API's terms do not allow commercial use.
	OpenMeteoCustomerURL = "https://customer-api.open-meteo.com"
	// OpenMeteoBatch is how many coordinates go in one request.
	OpenMeteoBatch = 50
)

// openMeteoCurrent is the variables asked for, in the order of the columns.
const openMeteoCurrent = "temperature_2m,apparent_temperature,relative_humidity_2m,weather_code," +
	"wind_speed_10m,wind_gusts_10m,wind_direction_10m,precipitation,visibility,cloud_cover"

// ErrNoOpenMeteoKey is what the client answers without an API key. It makes
// no request then.
var ErrNoOpenMeteoKey = errors.New("open-meteo: no API key, not called")

// Point is a coordinate to read the model at.
type Point struct{ Lat, Lng float64 }

// ModelReading is the model's current value at one point.
type ModelReading struct {
	// ObservedAt is the model step the values are for; IntervalS its length,
	// which is also what Precip was summed over.
	ObservedAt time.Time
	IntervalS  int32
	// Timezone is the IANA zone of the point; "" when not given.
	Timezone string

	TempF, FeelsF, HumidityPct  *float64
	WindMph, GustMph            *float64
	WindDirDeg                  *float64
	PrecipIn                    *float64
	VisibilityMi, CloudCoverPct *float64
	WeatherCode                 *int16
}

// OpenMeteo is the client. The zero value with an APIKey works.
type OpenMeteo struct {
	// BaseURL is OpenMeteoCustomerURL unless a test points it elsewhere.
	BaseURL string
	// APIKey is the commercial key. Empty: Current makes no request.
	APIKey string
	fetcher
}

type openMeteoResponse struct {
	Timezone     string `json:"timezone"`
	CurrentUnits struct {
		Visibility string `json:"visibility"`
	} `json:"current_units"`
	Current *struct {
		Time          int64    `json:"time"`
		Interval      int32    `json:"interval"`
		Temp          *float64 `json:"temperature_2m"`
		Feels         *float64 `json:"apparent_temperature"`
		Humidity      *float64 `json:"relative_humidity_2m"`
		WeatherCode   *float64 `json:"weather_code"`
		Wind          *float64 `json:"wind_speed_10m"`
		Gust          *float64 `json:"wind_gusts_10m"`
		WindDirection *float64 `json:"wind_direction_10m"`
		Precipitation *float64 `json:"precipitation"`
		Visibility    *float64 `json:"visibility"`
		CloudCover    *float64 `json:"cloud_cover"`
	} `json:"current"`
}

const (
	feetPerMile   = 5280.0
	metersPerMile = 1609.344
)

// Current reads the model at each point, answering in the same order. At
// most OpenMeteoBatch points; one request.
func (c *OpenMeteo) Current(ctx context.Context, pts []Point) ([]ModelReading, error) {
	if c.APIKey == "" {
		return nil, ErrNoOpenMeteoKey
	}
	if len(pts) == 0 {
		return nil, nil
	}
	if len(pts) > OpenMeteoBatch {
		return nil, &UpstreamError{Reason: ReasonUpstreamError}
	}
	lats, lngs := make([]string, len(pts)), make([]string, len(pts))
	for i, p := range pts {
		lats[i], lngs[i] = coord(p.Lat), coord(p.Lng)
	}
	q := url.Values{}
	q.Set("latitude", strings.Join(lats, ","))
	q.Set("longitude", strings.Join(lngs, ","))
	q.Set("current", openMeteoCurrent)
	q.Set("temperature_unit", "fahrenheit")
	q.Set("wind_speed_unit", "mph")
	q.Set("precipitation_unit", "inch")
	q.Set("timeformat", "unixtime")
	q.Set("timezone", "auto")
	q.Set("apikey", c.APIKey)
	base := c.BaseURL
	if base == "" {
		base = OpenMeteoCustomerURL
	}

	var raw json.RawMessage
	if err := c.getJSON(ctx, strings.TrimRight(base, "/")+"/v1/forecast?"+q.Encode(), nil, &raw); err != nil {
		return nil, err
	}
	// One point answers an object, several an array.
	var parsed []openMeteoResponse
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &parsed); err != nil {
			return nil, &UpstreamError{Reason: ReasonBadResponse}
		}
	} else {
		var one openMeteoResponse
		if err := json.Unmarshal(raw, &one); err != nil {
			return nil, &UpstreamError{Reason: ReasonBadResponse}
		}
		parsed = []openMeteoResponse{one}
	}
	if len(parsed) != len(pts) {
		return nil, &UpstreamError{Reason: ReasonBadResponse}
	}
	out := make([]ModelReading, len(parsed))
	for i, p := range parsed {
		cur := p.Current
		if cur == nil || cur.Time <= 0 {
			return nil, &UpstreamError{Reason: ReasonBadResponse}
		}
		r := ModelReading{
			ObservedAt: time.Unix(cur.Time, 0).UTC(), IntervalS: cur.Interval, Timezone: p.Timezone,
			TempF: cur.Temp, FeelsF: cur.Feels, HumidityPct: cur.Humidity,
			WindMph: cur.Wind, GustMph: cur.Gust, WindDirDeg: cur.WindDirection,
			PrecipIn: cur.Precipitation, CloudCoverPct: cur.CloudCover,
		}
		if cur.WeatherCode != nil {
			code := int16(*cur.WeatherCode)
			r.WeatherCode = &code
		}
		// Visibility comes in feet when inches are asked for and in metres
		// otherwise; the answer says which.
		if cur.Visibility != nil {
			switch p.CurrentUnits.Visibility {
			case "ft":
				r.VisibilityMi = f64(*cur.Visibility / feetPerMile)
			case "m":
				r.VisibilityMi = f64(*cur.Visibility / metersPerMile)
			}
		}
		out[i] = r
	}
	return out, nil
}

// coord prints a coordinate to four decimals (about 11 m) without trailing
// zeros.
func coord(v float64) string {
	return strconv.FormatFloat(roundTo(v, 4), 'f', -1, 64)
}

func roundTo(v float64, places int) float64 {
	s := strconv.FormatFloat(v, 'f', places, 64)
	r, _ := strconv.ParseFloat(s, 64)
	return r
}

func f64(v float64) *float64 { return &v }

// The past, for the gap fill: the forecast API's own record of the last
// days, on its 15-minute steps.
const (
	// ModelPastDays is the furthest back the forecast API answers
	// (past_days); older than that is the Historical API, not built.
	ModelPastDays = 92
	// openMeteoPast is the variables asked for: the ten of `current` less
	// cloud cover, which the 15-minute series does not have.
	openMeteoPast = "temperature_2m,apparent_temperature,relative_humidity_2m,weather_code," +
		"wind_speed_10m,wind_gusts_10m,wind_direction_10m,precipitation,visibility"
	// modelStepS is the length of one 15-minute step, which is also what its
	// precipitation was summed over.
	modelStepS = 900
)

type openMeteoPastResponse struct {
	Timezone string `json:"timezone"`
	Units    struct {
		Visibility string `json:"visibility"`
	} `json:"minutely_15_units"`
	Series *struct {
		Time          []int64    `json:"time"`
		Temp          []*float64 `json:"temperature_2m"`
		Feels         []*float64 `json:"apparent_temperature"`
		Humidity      []*float64 `json:"relative_humidity_2m"`
		WeatherCode   []*float64 `json:"weather_code"`
		Wind          []*float64 `json:"wind_speed_10m"`
		Gust          []*float64 `json:"wind_gusts_10m"`
		WindDirection []*float64 `json:"wind_direction_10m"`
		Precipitation []*float64 `json:"precipitation"`
		Visibility    []*float64 `json:"visibility"`
	} `json:"minutely_15"`
}

// hasValue says whether a reading has any value at all: a step the model
// answered with every value null is no reading, and is never stored.
func (m ModelReading) hasValue() bool {
	return m.TempF != nil || m.FeelsF != nil || m.HumidityPct != nil || m.WindMph != nil || m.GustMph != nil ||
		m.WindDirDeg != nil || m.PrecipIn != nil || m.VisibilityMi != nil || m.CloudCoverPct != nil || m.WeatherCode != nil
}

// Past reads the model's 15-minute steps at each point (at most
// OpenMeteoBatch, one series per point in order) from pastDays days ago (1
// to ModelPastDays) to the end of today, oldest first: one request to the
// paid host, `past_days` with `forecast_days=1`. What it answers for times
// still to come is forecast, and is the caller's to leave out. A step with
// no value at all is left out. Without a key it makes no request.
func (c *OpenMeteo) Past(ctx context.Context, pts []Point, pastDays int) ([][]ModelReading, error) {
	if c.APIKey == "" {
		return nil, ErrNoOpenMeteoKey
	}
	if len(pts) == 0 {
		return nil, nil
	}
	if pastDays < 1 || pastDays > ModelPastDays || len(pts) > OpenMeteoBatch {
		return nil, &UpstreamError{Reason: ReasonUpstreamError}
	}
	lats, lngs := make([]string, len(pts)), make([]string, len(pts))
	for i, p := range pts {
		lats[i], lngs[i] = coord(p.Lat), coord(p.Lng)
	}
	q := url.Values{}
	q.Set("latitude", strings.Join(lats, ","))
	q.Set("longitude", strings.Join(lngs, ","))
	q.Set("minutely_15", openMeteoPast)
	q.Set("past_days", strconv.Itoa(pastDays))
	q.Set("forecast_days", "1")
	q.Set("temperature_unit", "fahrenheit")
	q.Set("wind_speed_unit", "mph")
	q.Set("precipitation_unit", "inch")
	q.Set("timeformat", "unixtime")
	q.Set("timezone", "auto")
	q.Set("apikey", c.APIKey)
	base := c.BaseURL
	if base == "" {
		base = OpenMeteoCustomerURL
	}
	var raw json.RawMessage
	if err := c.getJSON(ctx, strings.TrimRight(base, "/")+"/v1/forecast?"+q.Encode(), nil, &raw); err != nil {
		return nil, err
	}
	// One point answers an object, several an array.
	var parsed []openMeteoPastResponse
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &parsed); err != nil {
			return nil, &UpstreamError{Reason: ReasonBadResponse}
		}
	} else {
		var one openMeteoPastResponse
		if err := json.Unmarshal(raw, &one); err != nil {
			return nil, &UpstreamError{Reason: ReasonBadResponse}
		}
		parsed = []openMeteoPastResponse{one}
	}
	if len(parsed) != len(pts) {
		return nil, &UpstreamError{Reason: ReasonBadResponse}
	}
	out := make([][]ModelReading, len(parsed))
	for i, p := range parsed {
		series, err := p.readings()
		if err != nil {
			return nil, err
		}
		out[i] = series
	}
	return out, nil
}

// readings is one point's past series, oldest first, without the steps that
// have no value.
func (p openMeteoPastResponse) readings() ([]ModelReading, error) {
	s := p.Series
	if s == nil {
		return nil, &UpstreamError{Reason: ReasonBadResponse}
	}
	n := len(s.Time)
	// Every series must be as long as the times, or none of it can be read.
	for _, col := range [][]*float64{s.Temp, s.Feels, s.Humidity, s.WeatherCode, s.Wind, s.Gust, s.WindDirection, s.Precipitation, s.Visibility} {
		if len(col) != n {
			return nil, &UpstreamError{Reason: ReasonBadResponse}
		}
	}
	out := make([]ModelReading, 0, n)
	for i, t := range s.Time {
		if t <= 0 {
			return nil, &UpstreamError{Reason: ReasonBadResponse}
		}
		r := ModelReading{
			ObservedAt: time.Unix(t, 0).UTC(), IntervalS: modelStepS, Timezone: p.Timezone,
			TempF: s.Temp[i], FeelsF: s.Feels[i], HumidityPct: s.Humidity[i],
			WindMph: s.Wind[i], GustMph: s.Gust[i], WindDirDeg: s.WindDirection[i],
			PrecipIn: s.Precipitation[i],
		}
		if c := s.WeatherCode[i]; c != nil {
			code := int16(*c)
			r.WeatherCode = &code
		}
		if v := s.Visibility[i]; v != nil {
			switch p.Units.Visibility {
			case "ft":
				r.VisibilityMi = f64(*v / feetPerMile)
			case "m":
				r.VisibilityMi = f64(*v / metersPerMile)
			}
		}
		if r.hasValue() {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ObservedAt.Before(out[b].ObservedAt) })
	return out, nil
}
