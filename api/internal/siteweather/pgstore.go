package siteweather

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// Queries is the generated queries the recorder's store runs. *db.Queries
// satisfies it.
type Queries interface {
	InsertSiteObservation(ctx context.Context, arg db.InsertSiteObservationParams) (int64, error)
	UpsertSiteAlert(ctx context.Context, arg db.UpsertSiteAlertParams) error
	SetSiteAlertsChecked(ctx context.Context, arg db.SetSiteAlertsCheckedParams) error
	ListOpenCameraPlacements(ctx context.Context) ([]db.ListOpenCameraPlacementsRow, error)
	OpenCameraPlacement(ctx context.Context, arg db.OpenCameraPlacementParams) error
	CloseCameraPlacement(ctx context.Context, arg db.CloseCameraPlacementParams) error
	SetSiteWeatherStation(ctx context.Context, arg db.SetSiteWeatherStationParams) error
	SetSiteWeatherTimezone(ctx context.Context, arg db.SetSiteWeatherTimezoneParams) error
	CountSiteObservationGaps(ctx context.Context, observedAt time.Time) ([]db.CountSiteObservationGapsRow, error)
	ListSiteObservationsPage(ctx context.Context, arg db.ListSiteObservationsPageParams) ([]db.ListSiteObservationsPageRow, error)
	ListSiteAlertsBetween(ctx context.Context, arg db.ListSiteAlertsBetweenParams) ([]db.ListSiteAlertsBetweenRow, error)
	UpsertSiteDay(ctx context.Context, arg db.UpsertSiteDayParams) (int64, error)
	ListLocationPlacements(ctx context.Context, locationID int32) ([]db.ListLocationPlacementsRow, error)
	FirstSiteRecorded(ctx context.Context, locationID int32) (time.Time, error)
	ListChangedSiteDays(ctx context.Context, arg db.ListChangedSiteDaysParams) ([]db.ListChangedSiteDaysRow, error)
}

// Beginner starts a transaction. *pgxpool.Pool is the one in production; a
// pgx.Tx is one too (a savepoint), which is what the SQL tests pass.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// PG is the Store on Postgres. DB is what MovePlacements opens its
// transaction on; it must be set.
type PG struct {
	Q  Queries
	DB Beginner
}

func real4(v *float64) pgtype.Float4 {
	if v == nil {
		return pgtype.Float4{}
	}
	return pgtype.Float4{Float32: float32(*v), Valid: true}
}

func small(v *int16) pgtype.Int2 {
	if v == nil {
		return pgtype.Int2{}
	}
	return pgtype.Int2{Int16: *v, Valid: true}
}

func stamp(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}

// Params is a reading as the insert takes it.
func Params(r Reading) db.InsertSiteObservationParams {
	return db.InsertSiteObservationParams{
		SublocationID: r.LocationID, AccountID: r.AccountID, Source: r.Source, Kind: r.Kind,
		ObservedAt: r.ObservedAt, Status: r.Status, Error: r.Error, Backfilled: r.Backfilled,
		Lat: real4(r.Lat), Lng: real4(r.Lng), DistanceMi: real4(r.DistanceMi),
		TempF: real4(r.TempF), FeelsF: real4(r.FeelsF), HumidityPct: real4(r.HumidityPct),
		WindMph: real4(r.WindMph), GustMph: real4(r.GustMph), WindDirDeg: real4(r.WindDirDeg),
		PrecipIn: real4(r.PrecipIn), PrecipIntervalS: r.PrecipIntervalS,
		VisibilityMi: real4(r.VisibilityMi), CloudCoverPct: real4(r.CloudCoverPct), WeatherCode: small(r.WeatherCode),
		LightningStatus:    pgtype.Text{String: r.LightningStatus, Valid: r.LightningStatus != ""},
		LightningNearestMi: real4(r.LightningNearestMi), Strikes10mi: r.Strikes10mi, Strikes30mi: r.Strikes30mi,
		LightningAlertMin: small(r.LightningAlertMin), LightningCautionMin: small(r.LightningCautionMin),
	}
}

func (s PG) InsertObservation(ctx context.Context, r Reading) (bool, error) {
	n, err := s.Q.InsertSiteObservation(ctx, Params(r))
	return n > 0, err
}

func (s PG) UpsertAlert(ctx context.Context, locationID int32, a Alert, seenAt time.Time) error {
	return s.Q.UpsertSiteAlert(ctx, db.UpsertSiteAlertParams{
		SublocationID: locationID, Source: SourceNWS, AlertID: a.ID, Event: a.Event, Severity: a.Severity,
		Headline: a.Headline, Onset: stamp(a.Onset), Ends: stamp(a.Ends), FirstSeenAt: seenAt,
	})
}

func (s PG) SetAlertsChecked(ctx context.Context, locationID int32, at time.Time) error {
	return s.Q.SetSiteAlertsChecked(ctx, db.SetSiteAlertsCheckedParams{SublocationID: locationID, CheckedAt: at})
}

func (s PG) OpenPlacements(ctx context.Context) ([]Placement, error) {
	rows, err := s.Q.ListOpenCameraPlacements(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Placement, len(rows))
	for i, r := range rows {
		out[i] = Placement{CameraID: r.VideoID, LocationID: r.SublocationID, From: r.FromAt}
	}
	return out, nil
}

// MovePlacements closes and opens in one transaction: all of it or none.
func (s PG) MovePlacements(ctx context.Context, closeCameras []int32, open []Placement, at time.Time) error {
	if len(closeCameras) == 0 && len(open) == 0 {
		return nil
	}
	if s.DB == nil {
		return errors.New("siteweather: PG.DB is not set")
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := db.New(tx)
	for _, cam := range closeCameras {
		if err := q.CloseCameraPlacement(ctx, db.CloseCameraPlacementParams{VideoID: cam, ToAt: stamp(&at)}); err != nil {
			return err
		}
	}
	for _, p := range open {
		if err := q.OpenCameraPlacement(ctx, db.OpenCameraPlacementParams{VideoID: p.CameraID, SublocationID: p.LocationID, FromAt: p.From}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s PG) SetStation(ctx context.Context, locationID int32, stationID string, miles float64, timezone string) error {
	return s.Q.SetSiteWeatherStation(ctx, db.SetSiteWeatherStationParams{
		SublocationID: locationID, NwsStationID: pgtype.Text{String: stationID, Valid: true},
		NwsStationMi: real4(&miles), Timezone: timezone,
	})
}

func (s PG) SetTimezone(ctx context.Context, locationID int32, timezone string) error {
	return s.Q.SetSiteWeatherTimezone(ctx, db.SetSiteWeatherTimezoneParams{SublocationID: locationID, Timezone: timezone})
}

func (s PG) GapCounts(ctx context.Context, since time.Time) (map[int32]int, error) {
	rows, err := s.Q.CountSiteObservationGaps(ctx, since)
	if err != nil {
		return nil, err
	}
	out := make(map[int32]int, len(rows))
	for _, r := range rows {
		out[r.SublocationID] = int(r.Gaps)
	}
	return out, nil
}

// ── History and days (step 4) ────────────────────────────────────────

// StoredMax is the most samples one read of a location's history may hold:
// far more than a year of every source recorded at its usual rate. A span
// that holds more is refused (ErrTooManySamples), never cut short: a day
// summed from part of its samples would be a wrong figure. A variable only
// so that a test can lower it.
var StoredMax = 250000

// ErrTooManySamples: the span holds more than StoredMax samples; ask for a
// shorter one.
var ErrTooManySamples = errors.New("siteweather: too many samples in the span; ask for a shorter one")

// num is a REAL column as a number, to four decimals: a REAL holds about
// seven digits, and what lies beyond them would otherwise show up in a sum
// (0.03 + 0.07 read back as float64 is a hair under 0.10).
func num(v pgtype.Float4) *float64 {
	if !v.Valid {
		return nil
	}
	f := math.Round(float64(v.Float32)*1e4) / 1e4
	return &f
}

func when(v pgtype.Timestamptz) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}

// ReadingOf is a stored sample as a Reading.
func ReadingOf(r db.ListSiteObservationsPageRow) Reading {
	out := Reading{
		LocationID: r.SublocationID, AccountID: r.AccountID, Source: r.Source, Kind: r.Kind, ObservedAt: r.ObservedAt,
		Status: r.Status, Error: r.Error, Backfilled: r.Backfilled,
		DistanceMi: num(r.DistanceMi), TempF: num(r.TempF), FeelsF: num(r.FeelsF), HumidityPct: num(r.HumidityPct),
		WindMph: num(r.WindMph), GustMph: num(r.GustMph), WindDirDeg: num(r.WindDirDeg),
		PrecipIn: num(r.PrecipIn), PrecipIntervalS: r.PrecipIntervalS,
		VisibilityMi: num(r.VisibilityMi), CloudCoverPct: num(r.CloudCoverPct),
		LightningNearestMi: num(r.LightningNearestMi), Strikes10mi: r.Strikes10mi, Strikes30mi: r.Strikes30mi,
	}
	if r.WeatherCode.Valid {
		out.WeatherCode = &r.WeatherCode.Int16
	}
	if r.LightningStatus.Valid {
		out.LightningStatus = r.LightningStatus.String
	}
	if r.LightningAlertMin.Valid {
		out.LightningAlertMin = &r.LightningAlertMin.Int16
	}
	if r.LightningCautionMin.Valid {
		out.LightningCautionMin = &r.LightningCautionMin.Int16
	}
	return out
}

// AlertSpanOf is a stored alert as an AlertSpan.
func AlertSpanOf(a db.ListSiteAlertsBetweenRow) AlertSpan {
	return AlertSpan{LocationID: a.SublocationID, ID: a.AlertID, Event: a.Event, Severity: a.Severity,
		Onset: when(a.Onset), Ends: when(a.Ends), FirstSeen: a.FirstSeenAt, LastSeen: a.LastSeenAt}
}

// StoredReader is the two reads Stored makes. *db.Queries satisfies it, and
// so does the API's own store.
type StoredReader interface {
	ListSiteObservationsPage(ctx context.Context, arg db.ListSiteObservationsPageParams) ([]db.ListSiteObservationsPageRow, error)
	ListSiteAlertsBetween(ctx context.Context, arg db.ListSiteAlertsBetweenParams) ([]db.ListSiteAlertsBetweenRow, error)
}

// Stored reads a location's samples in (from, to], and RainKeySlack either
// side for a station's rain hours, oldest first, and the alerts that could
// have been in force then: what Summarise takes. More than StoredMax samples
// is ErrTooManySamples, never a part of them.
func Stored(ctx context.Context, q StoredReader, locationID int32, from, to time.Time) ([]Reading, []AlertSpan, error) {
	rows, err := q.ListSiteObservationsPage(ctx, db.ListSiteObservationsPageParams{
		LocationID: locationID, Since: from.Add(-RainKeySlack), Until: to.Add(RainKeySlack), RowLimit: int32(StoredMax) + 1})
	if err != nil {
		return nil, nil, err
	}
	if len(rows) > StoredMax {
		return nil, nil, ErrTooManySamples
	}
	spans, err := q.ListSiteAlertsBetween(ctx, db.ListSiteAlertsBetweenParams{
		LocationIds: []int32{locationID}, Until: to, SeenSince: from.Add(-AlertSeenGrace)})
	if err != nil {
		return nil, nil, err
	}
	readings := make([]Reading, len(rows))
	for i, r := range rows {
		readings[i] = ReadingOf(r)
	}
	alerts := make([]AlertSpan, len(spans))
	for i, a := range spans {
		alerts[i] = AlertSpanOf(a)
	}
	return readings, alerts, nil
}

func (s PG) Stored(ctx context.Context, locationID int32, from, to time.Time) ([]Reading, []AlertSpan, error) {
	return Stored(ctx, s.Q, locationID, from, to)
}

func int4(v *int) *int32 {
	if v == nil {
		return nil
	}
	n := int32(*v)
	return &n
}

// DayParams is a day's rows as the upsert takes them.
func DayParams(locationID int32, d Day) ([]db.UpsertSiteDayParams, error) {
	y, m, dd, ok := ParseDay(d.Day)
	if !ok {
		return nil, errors.New("siteweather: not a day: " + d.Day)
	}
	date := pgtype.Date{Time: time.Date(y, m, dd, 0, 0, 0, 0, time.UTC), Valid: true}
	var out []db.UpsertSiteDayParams
	for _, r := range d.Rows() {
		alerts, err := json.Marshal(r.Alerts)
		if err != nil {
			return nil, err
		}
		out = append(out, db.UpsertSiteDayParams{
			SublocationID: locationID, Day: date, Source: r.Source, Timezone: r.Timezone,
			RainIn: real4(r.RainIn), RainHours: real4(r.RainHours),
			MaxWindMph: real4(r.MaxWindMph), MaxGustMph: real4(r.MaxGustMph),
			MinTempF: real4(r.MinTempF), MaxTempF: real4(r.MaxTempF),
			LightningAlertMin: int4(r.LightningAlertMin), LightningCautionMin: int4(r.LightningCautionMin),
			Samples: int32(r.Samples), ExpectedSamples: int32(r.ExpectedSamples), Alerts: alerts,
			RainSamples: int32(r.RainSamples), RainExpected: int32(r.RainExpected),
		})
	}
	return out, nil
}

// DayRowOf is a stored row of site_days as a DayRow.
func DayRowOf(r db.SiteDay) DayRow {
	out := DayRow{Source: r.Source, Timezone: r.Timezone, RainIn: num(r.RainIn), RainHours: num(r.RainHours),
		MaxWindMph: num(r.MaxWindMph), MaxGustMph: num(r.MaxGustMph), MinTempF: num(r.MinTempF), MaxTempF: num(r.MaxTempF),
		Samples: int(r.Samples), ExpectedSamples: int(r.ExpectedSamples),
		RainSamples: int(r.RainSamples), RainExpected: int(r.RainExpected)}
	if r.LightningAlertMin != nil {
		n := int(*r.LightningAlertMin)
		out.LightningAlertMin = &n
	}
	if r.LightningCautionMin != nil {
		n := int(*r.LightningCautionMin)
		out.LightningCautionMin = &n
	}
	_ = json.Unmarshal(r.Alerts, &out.Alerts)
	return out
}

// WriteDay stores a closed day: every row or none.
func (s PG) WriteDay(ctx context.Context, locationID int32, d Day) error {
	params, err := DayParams(locationID, d)
	if err != nil || len(params) == 0 {
		return err
	}
	if s.DB == nil {
		return errors.New("siteweather: PG.DB is not set")
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := db.New(tx)
	for _, p := range params {
		if _, err := q.UpsertSiteDay(ctx, p); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s PG) ChangedDays(ctx context.Context, sites []ZonedLocation, since time.Time) ([]ChangedDay, error) {
	if len(sites) == 0 {
		return nil, nil
	}
	arg := db.ListChangedSiteDaysParams{Since: since}
	for _, z := range sites {
		arg.LocationIds = append(arg.LocationIds, z.LocationID)
		arg.Timezones = append(arg.Timezones, z.Timezone)
	}
	rows, err := s.Q.ListChangedSiteDays(ctx, arg)
	if err != nil {
		return nil, err
	}
	out := make([]ChangedDay, 0, len(rows))
	for _, r := range rows {
		if r.Day.Valid {
			out = append(out, ChangedDay{LocationID: r.SublocationID, Day: r.Day.Time.Format("2006-01-02"), Latest: r.Latest})
		}
	}
	return out, nil
}

// ── Gap fill (step 5) ────────────────────────────────────────────────

func (s PG) LocationStays(ctx context.Context, locationID int32) ([]Stay, error) {
	rows, err := s.Q.ListLocationPlacements(ctx, locationID)
	if err != nil {
		return nil, err
	}
	out := make([]Stay, len(rows))
	for i, r := range rows {
		out[i] = Stay{LocationID: locationID, From: r.FromAt, To: when(r.ToAt)}
	}
	return out, nil
}

func (s PG) FirstRecorded(ctx context.Context, locationID int32) (time.Time, bool, error) {
	at, err := s.Q.FirstSiteRecorded(ctx, locationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return at, true, nil
}

// TryFillLock holds a transaction open for the fill with the advisory lock
// taken in it (TryWeatherGapFillLock); release ends it, and so the lock. A
// server that stops mid-fill loses its connection, and the lock with it.
func (s PG) TryFillLock(ctx context.Context) (func(), bool, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	end := func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }
	locked, err := db.New(tx).TryWeatherGapFillLock(ctx)
	if err != nil || !locked {
		end()
		return nil, false, err
	}
	return end, true, nil
}
