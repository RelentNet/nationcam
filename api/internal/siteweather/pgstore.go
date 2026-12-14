package siteweather

import (
	"context"
	"errors"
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
