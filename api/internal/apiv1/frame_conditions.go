package apiv1

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// Conditions on frames (DAN-577 step 3): what the weather recorder stored
// for the place and the time a photo was taken.
//
// Nothing is stored with a photo and no stored photo is touched: the link is
// made by time, in memory, by siteweather.Link. A day of a camera's frames
// costs the same three reads whether it has 96 frames or 1,440.

// Why a frame has no conditions, or none worth the name: the fixed sentences
// of conditions_note.
const (
	NoteNoLocation       = "camera has no location"
	NoteNoCoordinates    = "location has no coordinates"
	NoteAccountNotOnPlan = "weather is not recorded for this camera's account"
	NoteNotYet           = "weather was not being recorded yet"
	NoteNotRecorded      = "weather was not being recorded at this time"
	NoteUnavailable      = "weather service unavailable at this time"
)

// FrameReading is one stored weather sample as a frame's conditions: what
// one source said, for a time at or shortly before the photo.
type FrameReading struct {
	Source         string    `json:"source" doc:"Where it came from: open-meteo (a weather model's value for the location's coordinates), nws:{station} (measured at the nearest National Weather Service station), station:{id} (measured on the site) or backfill:… (fetched after the fact)" example:"open-meteo"`
	Kind           string    `json:"kind" enum:"observed,model,reanalysis" doc:"model: computed by a weather model for the coordinates, not a measurement. observed: measured"`
	ObservedAt     time.Time `json:"observed_at" doc:"The time the reading is for. Never moved to the photo's time"`
	OffsetSeconds  int64     `json:"offset_seconds" doc:"How long before the photo that was. Never negative: a reading from after the photo is not used" minimum:"0"`
	Backfilled     bool      `json:"backfilled" doc:"true: fetched after the fact, not recorded at the time. Such a reading is never the primary one"`
	DistanceMi     *float64  `json:"distance_mi,omitempty" doc:"How far the measuring station is from the location; absent for a reading at the location itself"`
	TempF          *float64  `json:"temp_f,omitempty"`
	FeelsF         *float64  `json:"feels_f,omitempty"`
	HumidityPct    *float64  `json:"humidity_pct,omitempty"`
	WindMph        *float64  `json:"wind_mph,omitempty"`
	GustMph        *float64  `json:"gust_mph,omitempty"`
	WindDirDeg     *float64  `json:"wind_dir_deg,omitempty"`
	PrecipIn       *float64  `json:"precip_in,omitempty" doc:"Precipitation over the reading's own interval, in inches"`
	PrecipRateInHr *float64  `json:"precip_rate_in_hr,omitempty" doc:"The same as a rate, inches an hour"`
	VisibilityMi   *float64  `json:"visibility_mi,omitempty"`
	WeatherCode    *int      `json:"weather_code,omitempty" doc:"The WMO weather code"`
	Condition      string    `json:"condition,omitempty" doc:"The weather code in words" example:"Partly cloudy"`
}

// FrameLightning is the stored satellite lightning status as a frame's
// conditions.
type FrameLightning struct {
	Status        string    `json:"status" enum:"clear,caution,alert" doc:"alert: a strike within 10 miles in the 30 minutes before observed_at. caution: within 30 miles. clear: neither"`
	NearestMi     *float64  `json:"nearest_mi,omitempty"`
	Strikes10mi   int32     `json:"strikes_10mi"`
	Strikes30mi   int32     `json:"strikes_30mi"`
	ObservedAt    time.Time `json:"observed_at" doc:"When the status was worked out"`
	OffsetSeconds int64     `json:"offset_seconds" doc:"How long before the photo that was" minimum:"0"`
	Source        string    `json:"source" doc:"Satellite detection (NOAA GOES). Informational only, not a certified safety system"`
}

// FrameAlert is a National Weather Service alert that was in force.
type FrameAlert struct {
	Event    string `json:"event" example:"Severe Thunderstorm Warning"`
	Severity string `json:"severity" example:"Severe"`
}

// FrameUnavailable is a source that was asked at the time and did not
// answer. It has no values.
type FrameUnavailable struct {
	Source        string    `json:"source" example:"open-meteo"`
	ObservedAt    time.Time `json:"observed_at" doc:"The time the missing sample was for"`
	OffsetSeconds int64     `json:"offset_seconds" minimum:"0"`
	Reason        string    `json:"reason" doc:"Why, in a fixed word or two" example:"timeout"`
}

// FrameConditions is what was stored for the place and time of one frame.
type FrameConditions struct {
	LocationID  int32              `json:"location_id" doc:"The location the camera stood at when the photo was taken, which for a camera that has been moved is not where it stands now"`
	Primary     *FrameReading      `json:"primary" doc:"The reading to show: from the best source that had one (a station on the site, then the model for the site, then the nearest NWS station). null when no source had a reading recorded at the time"`
	Readings    []FrameReading     `json:"readings" nullable:"false" doc:"Every source's reading, best source first; readings filled in later are last"`
	Lightning   *FrameLightning    `json:"lightning" doc:"The stored lightning status. null when none was stored: unknown, never clear"`
	Alerts      []FrameAlert       `json:"alerts" nullable:"false" doc:"National Weather Service alerts in force at the time, most severe first"`
	Unavailable []FrameUnavailable `json:"unavailable" nullable:"false" doc:"Sources that were asked at the time and did not answer"`
}

// frameConditionsField is a frame's `conditions`. It is left out of the JSON
// altogether unless conditions were asked for (so the frame list without
// include=conditions is what it always was), and is then the conditions or
// an explicit null.
type frameConditionsField struct {
	asked bool
	v     *FrameConditions
}

// IsZero is what `omitzero` asks.
func (f frameConditionsField) IsZero() bool { return !f.asked }

func (f frameConditionsField) MarshalJSON() ([]byte, error) {
	if f.v == nil {
		return []byte("null"), nil
	}
	return json.Marshal(f.v)
}

func (f *frameConditionsField) UnmarshalJSON(b []byte) error {
	f.asked, f.v = true, nil
	if string(b) == "null" {
		return nil
	}
	f.v = &FrameConditions{}
	return json.Unmarshal(b, f.v)
}

// Schema documents the field as the conditions object or null.
func (frameConditionsField) Schema(r huma.Registry) *huma.Schema {
	s := *r.Schema(reflect.TypeFor[FrameConditions](), false, "FrameConditions")
	s.Nullable = true
	s.Description = "With include=conditions: what the weather recorder stored for the place and the time of the photo, or null when nothing was (conditions_note says why). Absent otherwise"
	return &s
}

func r2(v *float64) *float64 {
	if v == nil {
		return nil
	}
	f := math.Round(*v*100) / 100
	return &f
}

func frameReading(l siteweather.LinkedReading) FrameReading {
	out := FrameReading{
		Source: l.Source, Kind: l.Kind, ObservedAt: l.ObservedAt.UTC(), OffsetSeconds: int64(l.Offset / time.Second),
		Backfilled: siteweather.FilledLater(l.Reading), DistanceMi: r2(l.DistanceMi),
		TempF: r2(l.TempF), FeelsF: r2(l.FeelsF), HumidityPct: r2(l.HumidityPct),
		WindMph: r2(l.WindMph), GustMph: r2(l.GustMph), WindDirDeg: r2(l.WindDirDeg),
		PrecipIn: r2(l.PrecipIn), VisibilityMi: r2(l.VisibilityMi),
	}
	if l.PrecipIn != nil && l.PrecipIntervalS != nil && *l.PrecipIntervalS > 0 {
		rate := *l.PrecipIn * 3600 / float64(*l.PrecipIntervalS)
		out.PrecipRateInHr = r2(&rate)
	}
	if l.WeatherCode != nil {
		code := int(*l.WeatherCode)
		out.WeatherCode, out.Condition = &code, siteweather.Condition(code)
	}
	return out
}

// frameConditionsOf turns Link's answer for one frame into the response's
// two fields.
func frameConditionsOf(l siteweather.Linked) (*FrameConditions, string) {
	switch l.Why {
	case siteweather.WhyNoLocation:
		return nil, NoteNoLocation
	case siteweather.WhyNotYet:
		return nil, NoteNotYet
	case siteweather.WhyNotRecorded:
		return nil, NoteNotRecorded
	}
	c := &FrameConditions{LocationID: l.LocationID,
		Readings: make([]FrameReading, 0, len(l.Readings)), Alerts: make([]FrameAlert, 0, len(l.Alerts)),
		Unavailable: make([]FrameUnavailable, 0, len(l.Unavailable))}
	for _, r := range l.Readings {
		c.Readings = append(c.Readings, frameReading(r))
	}
	if l.Primary != nil {
		p := frameReading(*l.Primary)
		c.Primary = &p
	}
	if g := l.Lightning; g != nil && g.LightningStatus != "" {
		c.Lightning = &FrameLightning{Status: g.LightningStatus, NearestMi: r2(g.LightningNearestMi),
			ObservedAt: g.ObservedAt.UTC(), OffsetSeconds: int64(g.Offset / time.Second), Source: lightning.Source}
		if g.Strikes10mi != nil {
			c.Lightning.Strikes10mi = *g.Strikes10mi
		}
		if g.Strikes30mi != nil {
			c.Lightning.Strikes30mi = *g.Strikes30mi
		}
	}
	for _, a := range l.Alerts {
		c.Alerts = append(c.Alerts, FrameAlert{Event: a.Event, Severity: a.Severity})
	}
	for _, u := range l.Unavailable {
		c.Unavailable = append(c.Unavailable, FrameUnavailable{Source: u.Source, ObservedAt: u.ObservedAt.UTC(),
			OffsetSeconds: int64(u.Offset / time.Second), Reason: u.Error})
	}
	note := ""
	if len(c.Readings) == 0 && c.Lightning == nil {
		note = NoteUnavailable
	}
	return c, note
}

func observationOf(r db.ListSiteObservationsBetweenRow) siteweather.Reading {
	out := siteweather.Reading{
		LocationID: r.SublocationID, Source: r.Source, Kind: r.Kind, ObservedAt: r.ObservedAt,
		Status: r.Status, Error: r.Error, Backfilled: r.Backfilled,
		DistanceMi: f4(r.DistanceMi), TempF: f4(r.TempF), FeelsF: f4(r.FeelsF), HumidityPct: f4(r.HumidityPct),
		WindMph: f4(r.WindMph), GustMph: f4(r.GustMph), WindDirDeg: f4(r.WindDirDeg),
		PrecipIn: f4(r.PrecipIn), PrecipIntervalS: r.PrecipIntervalS,
		VisibilityMi: f4(r.VisibilityMi), CloudCoverPct: f4(r.CloudCoverPct),
		LightningNearestMi: f4(r.LightningNearestMi), Strikes10mi: r.Strikes10mi, Strikes30mi: r.Strikes30mi,
	}
	if r.WeatherCode.Valid {
		code := r.WeatherCode.Int16
		out.WeatherCode = &code
	}
	if r.LightningStatus.Valid {
		out.LightningStatus = r.LightningStatus.String
	}
	return out
}

// frameCondition is the two fields a frame gains.
type frameCondition struct {
	conditions *FrameConditions
	note       string
}

// neverRecordedNote says why a camera that was never recorded has no
// conditions: it stands nowhere, its location has no coordinates, its
// account is not on a plan that records the weather, or the recorder has
// simply not reached it yet.
func (d Deps) neverRecordedNote(ctx context.Context, row db.ListCamerasV1Row) (string, error) {
	if row.SublocationID == nil {
		return NoteNoLocation, nil
	}
	has, err := d.Store.SublocationHasCoordinates(ctx, *row.SublocationID)
	if err != nil && !isNotFound(err) {
		return "", fail(ctx, http.StatusInternalServerError, "location lookup failed", err)
	}
	switch {
	case !has:
		return NoteNoCoordinates, nil
	case !d.cameraService(row).Spec.WeatherRecording:
		return NoteAccountNotOnPlan, nil
	}
	return NoteNotYet, nil
}

// frameConditions links the photos a camera took at the given times to what
// the weather recorder stored. The answer has one entry per time, in order.
//
// The caller has already passed oneCamera and mediaAllowed: whoever may have
// the photo may have its conditions, and nobody else gets either.
//
// A camera that was never recorded (camera_placements has no row for it: a
// camera with no account, or one whose account is on no plan) gets none,
// whatever is stored for the location it stands at, and costs two reads.
// Any other costs three however many times are given: its placements, one
// range of observations and one of alerts.
func (d Deps) frameConditions(ctx context.Context, row db.ListCamerasV1Row, times []time.Time) ([]frameCondition, error) {
	out := make([]frameCondition, len(times))
	if len(times) == 0 {
		return out, nil
	}
	stays, err := d.Store.ListCameraPlacements(ctx, row.VideoID)
	if err != nil {
		return nil, fail(ctx, http.StatusInternalServerError, "camera placement lookup failed", err)
	}
	if len(stays) == 0 {
		note, err := d.neverRecordedNote(ctx, row)
		if err != nil {
			return nil, err
		}
		for i := range out {
			out[i].note = note
		}
		return out, nil
	}

	placements := siteweather.Placements{}
	seen := map[int32]bool{}
	var locations []int32
	add := func(id int32) {
		if id != 0 && !seen[id] {
			seen[id] = true
			locations = append(locations, id)
		}
	}
	if row.SublocationID != nil {
		placements.Current = *row.SublocationID
		add(placements.Current)
	}
	for _, s := range stays {
		stay := siteweather.Stay{LocationID: s.SublocationID, From: s.FromAt}
		if s.ToAt.Valid {
			to := s.ToAt.Time
			stay.To = &to
		}
		placements.Stays = append(placements.Stays, stay)
		add(s.SublocationID)
	}
	first, last := times[0], times[0]
	for _, t := range times {
		if t.Before(first) {
			first = t
		}
		if t.After(last) {
			last = t
		}
	}
	rows, err := d.Store.ListSiteObservationsBetween(ctx, db.ListSiteObservationsBetweenParams{
		LocationIds: locations, Since: first.Add(-siteweather.ToleranceStation), Until: last})
	if err != nil {
		return nil, fail(ctx, http.StatusInternalServerError, "stored conditions lookup failed", err)
	}
	alertRows, err := d.Store.ListSiteAlertsBetween(ctx, db.ListSiteAlertsBetweenParams{
		LocationIds: locations, Until: last, SeenSince: first.Add(-siteweather.AlertSeenGrace)})
	if err != nil {
		return nil, fail(ctx, http.StatusInternalServerError, "stored alerts lookup failed", err)
	}
	observations := make([]siteweather.Reading, 0, len(rows))
	for _, r := range rows {
		observations = append(observations, observationOf(r))
	}
	alerts := make([]siteweather.AlertSpan, 0, len(alertRows))
	for _, a := range alertRows {
		span := siteweather.AlertSpan{LocationID: a.SublocationID, ID: a.AlertID, Event: a.Event, Severity: a.Severity,
			FirstSeen: a.FirstSeenAt, LastSeen: a.LastSeenAt}
		if a.Onset.Valid {
			t := a.Onset.Time
			span.Onset = &t
		}
		if a.Ends.Valid {
			t := a.Ends.Time
			span.Ends = &t
		}
		alerts = append(alerts, span)
	}
	for i, l := range siteweather.Link(times, placements, observations, alerts) {
		out[i].conditions, out[i].note = frameConditionsOf(l)
	}
	return out, nil
}

type frameConditionsInput struct {
	CameraID int32  `path:"camera_id" minimum:"1" doc:"The camera"`
	Day      string `path:"day" doc:"YYYY-MM-DD" example:"2026-12-04"`
	File     string `path:"file" doc:"The frame, HHMM.jpg" example:"1430.jpg"`
}

type frameConditionsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         Frame
}

// conditionsNote ends the description of the two operations that answer
// with conditions.
const conditionsNote = "The conditions are what the weather recorder stored for the location the camera stood at when the photo was taken: per source, the latest reading at or before the photo and no more than 20 minutes before it (75 minutes for a National Weather Service station, which reports about hourly). " +
	"Each reading carries its own time (`observed_at`) and how long before the photo that was (`offset_seconds`); nothing is interpolated. " +
	"`open-meteo` is a weather model's value for the location's coordinates, not a measurement; `nws:{station}` is measured at a station some miles away (`distance_mi`). Weather data by Open-Meteo.com. " +
	"The lightning status is satellite detection (NOAA GOES), informational only: not a certified safety system. " +
	"Weather is only recorded for the locations of an account on a plan, and only since it was: a frame with nothing stored has `conditions` null and `conditions_note` says why " +
	"(`" + NoteNotYet + "`, `" + NoteNotRecorded + "`, `" + NoteAccountNotOnPlan + "`, `" + NoteNoCoordinates + "`, `" + NoteNoLocation + "`). " +
	"When a source was asked and did not answer it is listed under `unavailable`, never given a value; with no reading at all the note is `" + NoteUnavailable + "`."

func registerFrameConditions(api huma.API, d Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "get-camera-frame-conditions",
		Method:      http.MethodGet,
		Path:        "/cameras/{camera_id}/frames/{day}/{file}/conditions",
		Summary:     "Get the conditions one archived frame was taken in",
		Description: "The frame as the frame list gives it, with its `conditions`. 404 for a frame the archive does not hold. " + conditionsNote + frozenNote,
		Tags:        []string{"Archive"},
		Security:    requires(scopeReadArchive),
	}, func(ctx context.Context, in *frameConditionsInput) (*frameConditionsOutput, error) {
		row, err := oneCamera(ctx, d.Store, in.CameraID)
		if err != nil {
			return nil, err
		}
		if err := d.mediaAllowed(ctx, row); err != nil {
			return nil, err
		}
		notFound := fail(ctx, http.StatusNotFound, "frame not found")
		if d.Snapshots == nil {
			return nil, notFound
		}
		// Resolve checks the day and the file against the exact shape the
		// archive writes; the frame must also be there.
		file, err := d.Snapshots.Resolve(archive.KeyOf(row.VideoID, row.AccountID), in.Day, in.File)
		if err != nil {
			return nil, notFound
		}
		if st, err := os.Stat(file); err != nil || st.IsDir() {
			return nil, notFound
		}
		stem := strings.TrimSuffix(in.File, ".jpg")
		if len(stem) != 4 {
			return nil, notFound
		}
		clock := stem[:2] + ":" + stem[2:]
		frame, at, ok := frameOf(row.VideoID, in.Day, clock, in.File)
		if !ok {
			return nil, notFound
		}
		linked, err := d.frameConditions(ctx, row, []time.Time{at})
		if err != nil {
			return nil, err
		}
		frame.Conditions = frameConditionsField{asked: true, v: linked[0].conditions}
		frame.ConditionsNote = linked[0].note
		return &frameConditionsOutput{CacheControl: sitePrivateCache, Body: frame}, nil
	})
}
