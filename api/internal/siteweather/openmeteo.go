package siteweather

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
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
