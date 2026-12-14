// Package siteweather records what the weather was at a paying account's
// locations (DAN-587, Overwatch phase 3): every 15 minutes, one row per
// location per source, kept for good. A photo is linked to its conditions by
// time, so nothing here touches the capture path or a stored frame.
//
// Sources, and what each may honestly be called:
//
//	open-meteo   a weather model's value for the site's coordinates  (kind model)
//	nws:{id}     a measurement at the nearest NWS station, some
//	             miles away; the distance is stored with it           (kind observed)
//	goes-glm     satellite-detected lightning (NOAA GOES GLM);
//	             informational only, never a safety system            (kind observed)
//
// A sample that could not be taken is stored as a gap row (status failed, a
// short fixed reason, no values), so no row at all means the recorder was
// not running. Nothing is ever deleted from the tables this package writes.
package siteweather

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"
)

// Source ids, as stored in site_observations.source. A station's rows carry
// its id after the prefix ("nws:KMSY"); the bare SourceNWS is used only for a
// gap row written before a location's station is known.
const (
	SourceOpenMeteo = "open-meteo"
	SourceNWS       = "nws"
	SourceGLM       = "goes-glm"

	PrefixNWS      = "nws:"
	PrefixStation  = "station:"  // a station on the site itself (a later phase)
	PrefixBackfill = "backfill:" // fetched after the fact (a later step)
)

// SourceAlerts is the name the NWS alerts fetch goes by in the recorder's
// own counters. It is not stored: alerts live in site_alerts.
const SourceAlerts = "nws-alerts"

// Kinds, as stored in site_observations.kind.
const (
	KindObserved   = "observed"
	KindModel      = "model"
	KindReanalysis = "reanalysis"
)

// Row statuses.
const (
	StatusOK     = "ok"
	StatusFailed = "failed"
)

// Why a sample is a gap. These fixed words are the only thing ever stored in
// site_observations.error: never an upstream's text, never err.Error().
const (
	ReasonTimeout       = "timeout"
	ReasonUpstream5xx   = "upstream 5xx"
	ReasonRateLimited   = "rate limited"
	ReasonFeedStale     = "feed stale"
	ReasonUpstreamError = "upstream error"
	ReasonBadResponse   = "bad response"
	ReasonStationSilent = "station silent"
)

// Precedence is which source's reading is the primary one for a place and
// time, best first: a station on the site, then the model at the site, then
// the nearest NWS station, then anything filled in later. It ranks whole
// readings, not single variables; every other source is still kept. The one
// copy of this order.
var Precedence = []string{PrefixStation, SourceOpenMeteo, PrefixNWS, PrefixBackfill}

// Rank is a source's place in Precedence (0 is best); a source it does not
// name ranks after all of them.
func Rank(source string) int {
	for i, p := range Precedence {
		if source == p || (strings.HasSuffix(p, ":") && strings.HasPrefix(source, p)) {
			return i
		}
	}
	return len(Precedence)
}

// Site is one location the recorder records.
type Site struct {
	LocationID int32
	// AccountID is the owner at the time, stored with every row: the
	// location's own account when it has one, else the lowest account id
	// among its recorded cameras.
	AccountID *int32
	Lat, Lng  float64
	// Timezone, StationID and StationMi are what the recorder stored for the
	// location earlier; empty and nil before it has.
	Timezone  string
	StationID string
	StationMi *float64
	// Cameras are the cameras standing at the location that are recorded.
	Cameras []int32
}

// Uncovered is a location that would be recorded but has no coordinates.
type Uncovered struct {
	LocationID int32
	AccountID  *int32
}

// Reading is one row of site_observations.
type Reading struct {
	LocationID int32
	AccountID  *int32
	Source     string
	Kind       string
	ObservedAt time.Time
	Status     string
	Error      string
	Backfilled bool

	Lat, Lng   *float64
	DistanceMi *float64

	TempF, FeelsF, HumidityPct  *float64
	WindMph, GustMph            *float64
	WindDirDeg                  *float64
	PrecipIn                    *float64
	PrecipIntervalS             *int32
	VisibilityMi, CloudCoverPct *float64
	WeatherCode                 *int16

	LightningStatus     string // "" for none
	LightningNearestMi  *float64
	Strikes10mi         *int32
	Strikes30mi         *int32
	LightningAlertMin   *int16
	LightningCautionMin *int16
}

// Gap is the row stored for a sample that could not be taken.
func Gap(s Site, source, kind string, at time.Time, reason string) Reading {
	if reason == "" {
		reason = ReasonUpstreamError
	}
	return Reading{LocationID: s.LocationID, AccountID: s.AccountID, Source: source, Kind: kind,
		ObservedAt: at, Status: StatusFailed, Error: reason}
}

// Alert is one NWS product in force at a location.
type Alert struct {
	ID       string
	Event    string
	Severity string
	Headline string
	Onset    *time.Time
	Ends     *time.Time
}

// Placement is a camera standing at a recorded location.
type Placement struct {
	CameraID   int32
	LocationID int32
	From       time.Time
}

// Store is where the recorder writes. Nothing in it deletes.
type Store interface {
	// InsertObservation offers one sample. A stored value is never changed,
	// only gaps and NULLs are filled: a reading replaces a gap row of the
	// same (location, source, time), and fills the values a stored reading
	// lacks; a gap row never replaces anything. written is false when
	// nothing was written or changed.
	InsertObservation(ctx context.Context, r Reading) (written bool, err error)
	// UpsertAlert records an alert seen in force at a location at seenAt.
	UpsertAlert(ctx context.Context, locationID int32, a Alert, seenAt time.Time) error
	// SetAlertsChecked notes that a location's alerts were fetched at a time
	// and what was in force is stored, none included. Never called for a
	// fetch that failed or was not made.
	SetAlertsChecked(ctx context.Context, locationID int32, at time.Time) error
	// OpenPlacements lists where each camera stands now.
	OpenPlacements(ctx context.Context) ([]Placement, error)
	// MovePlacements closes the open row of each camera in closeCameras at
	// `at` and opens the rows in open, in one transaction: a camera that
	// moved is never left with its old row closed and no new one.
	MovePlacements(ctx context.Context, closeCameras []int32, open []Placement, at time.Time) error
	// SetStation stores the observation station found for a location; an
	// empty timezone leaves the stored one. Neither this nor SetTimezone
	// writes the location's own row.
	SetStation(ctx context.Context, locationID int32, stationID string, miles float64, timezone string) error
	// SetTimezone fills a location's timezone when it has none.
	SetTimezone(ctx context.Context, locationID int32, timezone string) error
	// GapCounts is how many samples failed per location since a time.
	GapCounts(ctx context.Context, since time.Time) (map[int32]int, error)
	// Stored reads back what is stored for a location: its samples in
	// (from, to], gap rows included, and the alerts that could have been in
	// force in that span. The day-close pass summarises them.
	Stored(ctx context.Context, locationID int32, from, to time.Time) ([]Reading, []AlertSpan, error)
	// WriteDay stores a closed local day, one row per source. A day already
	// stored is replaced only by one worked out from at least as many
	// samples; writing the same day twice changes nothing.
	WriteDay(ctx context.Context, locationID int32, d Day) error
	// ChangedDays is the local days of these locations, observed since a
	// time, that have a row stored (a sample, a gap row, an alert first
	// seen) after their closed summary was worked out, or no summary at
	// all. One query, whatever the number of locations.
	ChangedDays(ctx context.Context, sites []ZonedLocation, since time.Time) ([]ChangedDay, error)
}

// ZonedLocation is a location and the IANA zone its days are cut in.
type ZonedLocation struct {
	LocationID int32
	Timezone   string
}

// ChangedDay is a local day with something stored after its summary (or
// with no summary); Latest is the newest such row.
type ChangedDay struct {
	LocationID int32
	Day        string
	Latest     time.Time
}

// UpstreamError is a failed upstream call, reduced to one of the Reason
// words. RetryAfter is what a 429 asked for; zero when it did not say.
type UpstreamError struct {
	Reason     string
	RetryAfter time.Duration
	// OutsideCoverage is set by the NWS station lookup when /points answered
	// 404: the NWS has no grid cell for the point, and asking again soon
	// will not change that. Every other failure may be gone in an hour.
	OutsideCoverage bool
	// status is the HTTP status when the upstream answered; 0 when it did not.
	status int
}

func (e *UpstreamError) Error() string { return "weather upstream: " + e.Reason }

// ReasonOf turns any error from an upstream call into one of the Reason
// words. It never returns the error's own text.
func ReasonOf(err error) string {
	var up *UpstreamError
	if errors.As(err, &up) && up.Reason != "" {
		return up.Reason
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return ReasonTimeout
	}
	return ReasonUpstreamError
}

// Source names a deployment can choose from (WEATHER_RECORDER_SOURCES).
var knownSources = []string{SourceOpenMeteo, SourceNWS, SourceGLM}

// DefaultSources is WEATHER_RECORDER_SOURCES when it is not set.
const DefaultSources = "open-meteo,nws,goes-glm"

// EffectiveSources is the sources the recorder really uses, with a line for
// each one it leaves out and why.
//
// The licence rule lives here: Open-Meteo's free API is for non-commercial
// use only, so open-meteo is used only when a commercial API key is set,
// whatever the configured list says. goes-glm needs the lightning job.
func EffectiveSources(configured string, hasOpenMeteoKey, hasLightning bool) (sources, notes []string) {
	if strings.TrimSpace(configured) == "" {
		configured = DefaultSources
	}
	asked := map[string]bool{}
	for _, s := range strings.Split(configured, ",") {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		known := false
		for _, k := range knownSources {
			known = known || s == k
		}
		if !known {
			notes = append(notes, "unknown weather source "+quote(s)+" is ignored")
			continue
		}
		asked[s] = true
	}
	for _, s := range knownSources {
		switch {
		case !asked[s]:
		case s == SourceOpenMeteo && !hasOpenMeteoKey:
			notes = append(notes, "OPEN_METEO_API_KEY is not set: Open-Meteo is not used (its free API is for non-commercial use only)")
		case s == SourceGLM && !hasLightning:
			notes = append(notes, "the lightning job is off: goes-glm is not recorded")
		default:
			sources = append(sources, s)
		}
	}
	return sources, notes
}

// quote keeps a configured word printable and short in a log line.
func quote(s string) string {
	if len(s) > 40 {
		s = s[:40]
	}
	return `"` + strings.Map(func(r rune) rune {
		if r < 0x20 || r == '"' || r > 0x7e {
			return '?'
		}
		return r
	}, s) + `"`
}

// NextTick is the first instant after now that is a whole multiple of
// interval: :00, :15, :30, :45 for 15 minutes.
func NextTick(now time.Time, interval time.Duration) time.Time {
	return now.Truncate(interval).Add(interval)
}
