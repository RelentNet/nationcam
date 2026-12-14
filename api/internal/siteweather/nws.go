package siteweather

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The National Weather Service API (api.weather.gov): which observation
// station is nearest a location, and that station's latest measurement.
// US-government data, public domain, no key; it asks only for a User-Agent
// that says who is calling.

// NWSURL is the API's address.
const NWSURL = "https://api.weather.gov"

// DefaultNWSContact is who the recorder says it is to the NWS when
// NWS_USER_AGENT_CONTACT is not set. Never a person's own address.
const DefaultNWSContact = "nationcam.com"

// NWSUserAgent is the User-Agent the recorder sends, built from the contact.
func NWSUserAgent(contact string) string {
	contact = strings.TrimSpace(contact)
	if contact == "" {
		contact = DefaultNWSContact
	}
	return "NationCam weather recorder (" + contact + ")"
}

// StationSilentAfter is how old a station's latest observation may be before
// the sample is a gap ("station silent") instead of a reading.
const StationSilentAfter = 2 * time.Hour

// StationInfo is the observation station nearest a point.
type StationInfo struct {
	ID       string
	Lat, Lng float64
	// Timezone is the point's IANA zone; "" when not given.
	Timezone string
}

// StationObs is a station's latest observation, in the record's units. A
// value the station did not report is nil.
type StationObs struct {
	StationID  string
	ObservedAt time.Time
	// Lat and Lng are the station's own; HasCoords is false when the answer
	// had none.
	Lat, Lng  float64
	HasCoords bool

	TempF, FeelsF, HumidityPct *float64
	WindMph, GustMph           *float64
	WindDirDeg                 *float64
	PrecipIn                   *float64 // over the last hour
	VisibilityMi               *float64
}

// NWS is the client.
type NWS struct {
	// BaseURL is NWSURL unless a test points it elsewhere. Every request goes
	// to it, whatever address an answer names.
	BaseURL string
	// UserAgent is sent with every request; empty is NWSUserAgent("").
	UserAgent string
	fetcher
}

func (c *NWS) base() string {
	if c.BaseURL == "" {
		return NWSURL
	}
	return strings.TrimRight(c.BaseURL, "/")
}

func (c *NWS) header() http.Header {
	ua := c.UserAgent
	if ua == "" {
		ua = NWSUserAgent("")
	}
	return http.Header{"User-Agent": {ua}, "Accept": {"application/geo+json"}}
}

type nwsQuantity struct {
	Value    *float64 `json:"value"`
	UnitCode string   `json:"unitCode"`
}

// in converts the quantity with the given factors by unit; nil for no value
// or a unit not listed.
func (q nwsQuantity) in(units map[string]func(float64) float64) *float64 {
	if q.Value == nil {
		return nil
	}
	conv, ok := units[q.UnitCode]
	if !ok {
		return nil
	}
	return f64(conv(*q.Value))
}

var (
	toF = map[string]func(float64) float64{
		"wmoUnit:degC": func(v float64) float64 { return v*9/5 + 32 },
		"wmoUnit:degF": func(v float64) float64 { return v },
	}
	toMph = map[string]func(float64) float64{
		"wmoUnit:km_h-1": func(v float64) float64 { return v / 1.609344 },
		"wmoUnit:m_s-1":  func(v float64) float64 { return v * 3600 / metersPerMile },
	}
	toMiles = map[string]func(float64) float64{
		"wmoUnit:m":  func(v float64) float64 { return v / metersPerMile },
		"wmoUnit:km": func(v float64) float64 { return v / 1.609344 },
	}
	toInches = map[string]func(float64) float64{
		"wmoUnit:mm": func(v float64) float64 { return v / 25.4 },
		"wmoUnit:m":  func(v float64) float64 { return v / 0.0254 },
	}
	asIs = map[string]func(float64) float64{
		"wmoUnit:percent":         func(v float64) float64 { return v },
		"wmoUnit:degree_(angle)":  func(v float64) float64 { return v },
		"wmoUnit:degree_(angle)_": func(v float64) float64 { return v },
	}
)

// Station finds the observation station nearest a point: /points for the
// grid cell and timezone, then that cell's station list, nearest first.
func (c *NWS) Station(ctx context.Context, lat, lng float64) (StationInfo, error) {
	var point struct {
		Properties struct {
			ObservationStations string `json:"observationStations"`
			TimeZone            string `json:"timeZone"`
		} `json:"properties"`
	}
	if err := c.getJSON(ctx, c.base()+"/points/"+coord(lat)+","+coord(lng), c.header(), &point); err != nil {
		// A 404 from /points is the NWS saying it does not cover the point.
		if up, ok := err.(*UpstreamError); ok && up.status == http.StatusNotFound {
			up.OutsideCoverage = true
		}
		return StationInfo{}, err
	}
	// Only the path of the address the answer names is used, and only when
	// it is a grid cell's station list.
	u, err := url.Parse(point.Properties.ObservationStations)
	if err != nil || !strings.HasPrefix(u.Path, "/gridpoints/") || !strings.HasSuffix(u.Path, "/stations") || strings.Contains(u.Path, "..") {
		return StationInfo{}, &UpstreamError{Reason: ReasonBadResponse}
	}
	var list struct {
		Features []struct {
			Geometry struct {
				Coordinates []float64 `json:"coordinates"`
			} `json:"geometry"`
			Properties struct {
				StationIdentifier string `json:"stationIdentifier"`
			} `json:"properties"`
		} `json:"features"`
	}
	if err := c.getJSON(ctx, c.base()+u.Path+"?limit=1", c.header(), &list); err != nil {
		return StationInfo{}, err
	}
	if len(list.Features) == 0 {
		return StationInfo{}, &UpstreamError{Reason: ReasonBadResponse}
	}
	f := list.Features[0]
	if !validStationID(f.Properties.StationIdentifier) || len(f.Geometry.Coordinates) < 2 {
		return StationInfo{}, &UpstreamError{Reason: ReasonBadResponse}
	}
	return StationInfo{ID: f.Properties.StationIdentifier, Lng: f.Geometry.Coordinates[0], Lat: f.Geometry.Coordinates[1],
		Timezone: point.Properties.TimeZone}, nil
}

// validStationID keeps a station id to what one looks like, since it goes
// into a request path and into the stored source.
func validStationID(id string) bool {
	if id == "" || len(id) > 12 {
		return false
	}
	for _, r := range id {
		if !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// Latest is a station's latest observation.
func (c *NWS) Latest(ctx context.Context, stationID string) (StationObs, error) {
	if !validStationID(stationID) {
		return StationObs{}, &UpstreamError{Reason: ReasonUpstreamError}
	}
	var obs nwsObservation
	if err := c.getJSON(ctx, c.base()+"/stations/"+stationID+"/observations/latest", c.header(), &obs); err != nil {
		return StationObs{}, err
	}
	out, ok := obs.obs(stationID)
	if !ok {
		return StationObs{}, &UpstreamError{Reason: ReasonBadResponse}
	}
	return out, nil
}

// Alerts is the NWS products in force at a point: the request the public
// alerts route makes (/alerts/active?point=), through this client, so a 429
// comes back as a rate limit with what Retry-After asked and the recorder
// can leave the whole NWS alone. An alert's end falls back to its expiry, as
// on the public route.
func (c *NWS) Alerts(ctx context.Context, lat, lng float64) ([]Alert, error) {
	var body struct {
		Features []struct {
			Properties struct {
				ID       string `json:"id"`
				Event    string `json:"event"`
				Severity string `json:"severity"`
				Headline string `json:"headline"`
				Onset    string `json:"onset"`
				Ends     string `json:"ends"`
				Expires  string `json:"expires"`
			} `json:"properties"`
		} `json:"features"`
	}
	if err := c.getJSON(ctx, c.base()+"/alerts/active?point="+coord(lat)+","+coord(lng), c.header(), &body); err != nil {
		return nil, err
	}
	at := func(s string) *time.Time {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return &t
		}
		return nil
	}
	out := make([]Alert, 0, len(body.Features))
	for _, f := range body.Features {
		p := f.Properties
		ends := p.Ends
		if ends == "" {
			ends = p.Expires
		}
		out = append(out, Alert{ID: p.ID, Event: p.Event, Severity: p.Severity, Headline: p.Headline, Onset: at(p.Onset), Ends: at(ends)})
	}
	return out, nil
}

// HistoryLimit is the most observations one history request asks for: the
// NWS's own cap. A station that reports every 5 minutes gives 288 a day, so
// a request covers at most StationHistoryChunk.
const HistoryLimit = 500

// StationHistoryChunk is the longest span one history request covers.
const StationHistoryChunk = 24 * time.Hour

// nwsObservation is one observation as the NWS answers it, in /latest and in
// the history list alike.
type nwsObservation struct {
	Geometry struct {
		Coordinates []float64 `json:"coordinates"`
	} `json:"geometry"`
	Properties struct {
		Timestamp             string      `json:"timestamp"`
		Temperature           nwsQuantity `json:"temperature"`
		WindDirection         nwsQuantity `json:"windDirection"`
		WindSpeed             nwsQuantity `json:"windSpeed"`
		WindGust              nwsQuantity `json:"windGust"`
		Visibility            nwsQuantity `json:"visibility"`
		PrecipitationLastHour nwsQuantity `json:"precipitationLastHour"`
		RelativeHumidity      nwsQuantity `json:"relativeHumidity"`
		WindChill             nwsQuantity `json:"windChill"`
		HeatIndex             nwsQuantity `json:"heatIndex"`
	} `json:"properties"`
}

// hasValue says whether an observation has any usable value: one with every
// value null (or in a unit not understood) is no reading.
func (o StationObs) hasValue() bool {
	return o.TempF != nil || o.FeelsF != nil || o.HumidityPct != nil || o.WindMph != nil || o.GustMph != nil ||
		o.WindDirDeg != nil || o.PrecipIn != nil || o.VisibilityMi != nil
}

// obs turns an answer into a StationObs; false when it has no readable time.
func (o nwsObservation) obs(stationID string) (StationObs, bool) {
	p := o.Properties
	at, err := time.Parse(time.RFC3339, p.Timestamp)
	if err != nil {
		return StationObs{}, false
	}
	out := StationObs{
		StationID: stationID, ObservedAt: at.UTC(),
		TempF: p.Temperature.in(toF), HumidityPct: p.RelativeHumidity.in(asIs),
		WindMph: p.WindSpeed.in(toMph), GustMph: p.WindGust.in(toMph), WindDirDeg: p.WindDirection.in(asIs),
		PrecipIn: p.PrecipitationLastHour.in(toInches), VisibilityMi: p.Visibility.in(toMiles),
	}
	// "Feels like" is whichever of the two the station worked out.
	if out.FeelsF = p.HeatIndex.in(toF); out.FeelsF == nil {
		out.FeelsF = p.WindChill.in(toF)
	}
	if len(o.Geometry.Coordinates) >= 2 {
		out.Lng, out.Lat, out.HasCoords = o.Geometry.Coordinates[0], o.Geometry.Coordinates[1], true
	}
	return out, true
}

// History is a station's observations in [start, end], oldest first: one
// request (/stations/{id}/observations?start=&end=&limit=). The span is at
// most StationHistoryChunk; full says the NWS gave HistoryLimit of them, so
// the oldest of the span may be missing. An observation without a readable
// time, or with no usable value at all, is left out.
func (c *NWS) History(ctx context.Context, stationID string, start, end time.Time) (out []StationObs, full bool, err error) {
	if !validStationID(stationID) || !end.After(start) || end.Sub(start) > StationHistoryChunk {
		return nil, false, &UpstreamError{Reason: ReasonUpstreamError}
	}
	q := url.Values{}
	q.Set("start", start.UTC().Format(time.RFC3339))
	q.Set("end", end.UTC().Format(time.RFC3339))
	q.Set("limit", strconv.Itoa(HistoryLimit))
	var list struct {
		Features []nwsObservation `json:"features"`
	}
	if err := c.getJSON(ctx, c.base()+"/stations/"+stationID+"/observations?"+q.Encode(), c.header(), &list); err != nil {
		return nil, false, err
	}
	for _, f := range list.Features {
		if o, ok := f.obs(stationID); ok && o.hasValue() {
			out = append(out, o)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ObservedAt.Before(out[b].ObservedAt) })
	return out, len(list.Features) >= HistoryLimit, nil
}
