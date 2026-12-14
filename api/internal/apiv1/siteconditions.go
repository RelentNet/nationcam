package apiv1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// Site conditions (DAN-588): weather, satellite-detected lightning and NWS
// alerts at an account's own locations, private ones included.
//
// The public catalogue reads the same things by slug, and a slug only
// resolves for a public location. Here a location is named by its numeric id
// and every operation starts with siteLocation: the membership check the
// other location operations use (oneLocation), or for a public location the
// camera check (publicLocationOfACamera), then the billing check
// (siteAllowed). The readings themselves are produced by the same code as
// the public routes (Deps.SiteFeed), for the location's coordinates.

const (
	scopeReadWeather = "read:weather"
	tagSite          = "Site conditions"

	// FeedStrikes is the list of single strikes near a location; only a
	// member's read has it.
	FeedStrikes = "lightning-strikes"

	// What a member's reading tells the browser and anything between: it is
	// about a place that may be private, so nothing shared keeps it.
	sitePrivateCache = "private, no-store"

	// How old a stored sample may be and still be "the latest reading" in
	// list-account-site-conditions. The recorder samples every 15 minutes
	// and an NWS station reports about hourly.
	siteReadingMaxAge   = 90 * time.Minute
	siteLightningMaxAge = 20 * time.Minute
	// An alert counts as in force while the recorder still saw it on one of
	// its last two passes and it has not ended.
	siteAlertSeenWithin = 35 * time.Minute
	// How long ago the recorder may last have fetched a location's alerts
	// (site_weather_meta.alerts_checked_at) for the count to be known. Older,
	// or never: the count is left out, which means unknown, never zero.
	siteAlertsCheckedWithin = 35 * time.Minute
	// The primary weather reading is chosen by siteweather.Precedence among
	// the samples no older than this: a better-ranked source that has gone
	// quiet does not hide a newer reading from another.
	siteReadingFresh = 30 * time.Minute

	// The most locations one list-account-site-conditions call answers for.
	siteConditionsMax = 500
)

// Site is a location as the readings need it: where it is, and the tide
// station and river gauge chosen for it, if any. No name, no slug.
type Site struct {
	LocationID    int32
	Lat, Lng      float64
	NoaaStationID string
	UsgsSiteID    string
}

// siteAllowed is the billing check in front of every reading of a location:
// a private location of an account whose service is off is refused (403,
// with the reason) for the account's members and its tokens, exactly as its
// cameras' pictures are (mediaAllowed). It runs after oneLocation, so the
// refusal tells the caller nothing they could not already read. NationCam
// staff are not refused: they support the account. A public location is
// never refused: its conditions are public anyway.
func (d Deps) siteAllowed(ctx context.Context, row db.ListLocationsV1Row) error {
	frozen, err := d.siteFrozen(ctx, row)
	if err != nil {
		return err
	}
	if frozen && !caller(ctx).Admin {
		return fail(ctx, http.StatusForbidden, billing.FrozenViewing)
	}
	return nil
}

// siteFrozen says whether a location is a private one whose account's
// service is off.
func (d Deps) siteFrozen(ctx context.Context, row db.ListLocationsV1Row) (bool, error) {
	if row.Visibility != "private" || row.AccountID == nil {
		return false, nil
	}
	return d.privateOff(ctx, *row.AccountID)
}

// privateOff says whether an account's private locations are out of service
// right now: one plan lookup. An account that is not there has none.
func (d Deps) privateOff(ctx context.Context, accountID int32) (bool, error) {
	r, err := d.Store.GetAccountPlan(ctx, accountID)
	if isNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fail(ctx, http.StatusInternalServerError, "account plan lookup failed", err)
	}
	return !billing.OfPlan(r).Resolve(d.now()).PrivateOn, nil
}

// publicLocationOfACamera is the second way to a location's conditions: the
// location is public and approved, and a camera the caller may view stands
// there now. A camera can stand at a location of another account, or of
// none, and the person watching it is shown the conditions where it stands.
// What this gives away is public anyway (the catalogue serves the same
// readings by slug to anyone); a private or unapproved location is never
// reached this way, whoever's camera is there: that takes membership of the
// location's own account. Without such a camera the caller is told nothing,
// so a public location is still not shown to exist to everyone else.
func (d Deps) publicLocationOfACamera(ctx context.Context, id int32) (db.ListLocationsV1Row, bool, error) {
	none := db.ListLocationsV1Row{}
	p := caller(ctx)
	arg := db.CanViewACameraAtParams{LocationID: id}
	switch {
	case p.Kind == "token":
		arg.TokenAccount = &p.AccountID
	case p.UserID != "":
		arg.UserID = p.UserID
	default:
		return none, false, nil
	}
	rows, err := d.Store.ListLocationsV1(ctx, db.ListLocationsV1Params{LocationID: &id, RowLimit: 1})
	if err != nil {
		return none, false, fail(ctx, http.StatusInternalServerError, "location lookup failed", err)
	}
	if len(rows) == 0 || rows[0].Visibility != "public" || rows[0].Status != "approved" {
		return none, false, nil
	}
	ok, err := d.Store.CanViewACameraAt(ctx, arg)
	if err != nil {
		return none, false, fail(ctx, http.StatusInternalServerError, "camera lookup failed", err)
	}
	return rows[0], ok, nil
}

// siteRow loads a location the caller may read the conditions of. In order:
// the location must be one the caller may see, or a public one where a
// camera they may view stands (404 otherwise, the same answer for another
// account's location and for one that does not exist); its account must be
// in service if it is private (403). Every site-conditions operation that
// names a location starts here, the stored history included.
func (d Deps) siteRow(ctx context.Context, id int32) (db.ListLocationsV1Row, error) {
	row, _, err := d.siteAccess(ctx, id)
	return row, err
}

// siteAccess is siteRow, also saying whether the caller came in through a
// camera of theirs standing at a public location (viaCamera) rather than as
// a member of the location's own account (or staff, or its account's token).
func (d Deps) siteAccess(ctx context.Context, id int32) (row db.ListLocationsV1Row, viaCamera bool, err error) {
	row, err = oneLocation(ctx, d.Store, id)
	if err != nil {
		var se huma.StatusError
		if !errors.As(err, &se) || se.GetStatus() != http.StatusNotFound {
			return row, false, err
		}
		public, ok, perr := d.publicLocationOfACamera(ctx, id)
		if perr != nil {
			return row, false, perr
		}
		if !ok {
			return row, false, err // oneLocation's own 404, unchanged
		}
		row, viaCamera = public, true
	}
	if err := d.siteAllowed(ctx, row); err != nil {
		return db.ListLocationsV1Row{}, false, err
	}
	return row, viaCamera, nil
}

// siteLocation is siteRow as the point the live readings are worked out
// for: the location must also have coordinates (404, with a message that
// says so, which only someone already allowed to see the location reaches).
func (d Deps) siteLocation(ctx context.Context, id int32) (Site, error) {
	row, err := d.siteRow(ctx, id)
	if err != nil {
		return Site{}, err
	}
	if !row.Lat.Valid || !row.Lng.Valid {
		return Site{}, fail(ctx, http.StatusNotFound, "this location has no coordinates; set them on the location to turn its site conditions on")
	}
	return Site{LocationID: row.SublocationID, Lat: row.Lat.Float64, Lng: row.Lng.Float64,
		NoaaStationID: row.NoaaStationID, UsgsSiteID: row.UsgsSiteID}, nil
}

// siteFeed reads one of a location's readings into out.
func (d Deps) siteFeed(ctx context.Context, feed string, site Site, out any) error {
	if d.SiteFeed == nil {
		return fail(ctx, http.StatusServiceUnavailable, "this reading is not available on this server")
	}
	status, body := d.SiteFeed(ctx, feed, site)
	switch status {
	case http.StatusOK:
		if err := json.Unmarshal(body, out); err != nil {
			return fail(ctx, http.StatusInternalServerError, feed+" could not be read", err)
		}
		return nil
	case http.StatusBadGateway:
		return fail(ctx, http.StatusBadGateway, "the "+feed+" source could not be reached")
	case http.StatusServiceUnavailable:
		return fail(ctx, http.StatusServiceUnavailable, "the lightning feed is out of date; treat it as unknown, not as clear")
	}
	return fail(ctx, http.StatusInternalServerError, feed+" failed", fmt.Errorf("status %d", status))
}

// ── Shapes ───────────────────────────────────────────────────────────

type siteWeatherOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         Weather
}

type siteConditionsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         Conditions
}

type siteLightningOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         Lightning
}

type siteAlertsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Data []Alert `json:"data"`
	}
}

// Strike is one lightning strike the satellite saw near a location.
type Strike struct {
	At         string  `json:"at" doc:"When, ISO 8601 UTC"`
	DistanceMi float64 `json:"distance_mi" doc:"From the location, in miles"`
	BearingDeg float64 `json:"bearing_deg" doc:"The direction from the location to the strike, in degrees clockwise from north" minimum:"0" maximum:"359"`
}

type siteStrikesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Data      []Strike `json:"data" doc:"Newest first"`
		Source    string   `json:"source" doc:"Where the strikes come from: satellite detection (NOAA GOES). Informational only, not a certified safety system"`
		UpdatedAt string   `json:"updated_at" doc:"When the feed was last read, ISO 8601 UTC"`
	}
}

// SiteReading is a stored weather sample: what the recorder read from one
// source at one time. Every value is absent when that source did not give it.
type SiteReading struct {
	Source        string    `json:"source" doc:"Where it came from: open-meteo (a weather model's value for the location's coordinates), nws:{station} (measured at the nearest National Weather Service station) or station:{id} (measured on the site)" example:"open-meteo"`
	Kind          string    `json:"kind" enum:"observed,model,reanalysis" doc:"model: computed by a weather model for the coordinates. observed: measured"`
	ObservedAt    time.Time `json:"observed_at" doc:"The time the reading is for"`
	DistanceMi    *float64  `json:"distance_mi,omitempty" doc:"How far the measuring station is from the location; absent for a reading at the location itself"`
	TempF         *float64  `json:"temp_f,omitempty"`
	FeelsF        *float64  `json:"feels_f,omitempty"`
	HumidityPct   *float64  `json:"humidity_pct,omitempty"`
	WindMph       *float64  `json:"wind_mph,omitempty"`
	GustMph       *float64  `json:"gust_mph,omitempty"`
	WindDirDeg    *float64  `json:"wind_dir_deg,omitempty"`
	PrecipIn      *float64  `json:"precip_in,omitempty"`
	VisibilityMi  *float64  `json:"visibility_mi,omitempty"`
	CloudCoverPct *float64  `json:"cloud_cover_pct,omitempty"`
	WeatherCode   *int      `json:"weather_code,omitempty" doc:"The WMO weather code"`
}

// SiteLightning is the stored satellite lightning status of a location.
type SiteLightning struct {
	Status      string    `json:"status" enum:"clear,caution,alert" doc:"alert: a strike within 10 miles in the 30 minutes before observed_at. caution: within 30 miles. clear: neither"`
	NearestMi   *float64  `json:"nearest_mi,omitempty"`
	Strikes10mi int32     `json:"strikes_10mi"`
	Strikes30mi int32     `json:"strikes_30mi"`
	ObservedAt  time.Time `json:"observed_at" doc:"When the status was worked out"`
	Source      string    `json:"source" doc:"Satellite detection (NOAA GOES). Informational only, not a certified safety system"`
}

// SiteConditions is one location's line in list-account-site-conditions.
type SiteConditions struct {
	LocationID     int32          `json:"location_id"`
	Name           string         `json:"name"`
	Service        string         `json:"service" enum:"on,frozen" doc:"frozen: the location is private and its account is not in service, so nothing is shown for it (NationCam staff still get its readings)"`
	HasCoordinates bool           `json:"has_coordinates" doc:"false: nothing can be read for this location until its coordinates are set"`
	Reading        *SiteReading   `json:"reading,omitempty" doc:"The latest stored weather reading, from the best source that has one. Absent when nothing was stored in the last 90 minutes (the location is not recorded, or its sources are down)"`
	Lightning      *SiteLightning `json:"lightning,omitempty" doc:"The latest stored lightning status. Absent when none was stored in the last 20 minutes: treat that as unknown, never as clear"`
	AlertsInForce  *int32         `json:"alerts_in_force,omitempty" doc:"How many National Weather Service alerts are in force. Absent unless the recorder fetched this location's alerts in the last 35 minutes (the alert service could not be reached, or the location is not recorded): unknown, never zero"`
}

type siteConditionsListInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
}

type siteConditionsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Data []SiteConditions `json:"data"`
	}
}

// f4 is a REAL column as a number, to two decimals: a REAL holds about
// seven digits and anything beyond those is noise.
func f4(v pgtype.Float4) *float64 {
	if !v.Valid {
		return nil
	}
	f := math.Round(float64(v.Float32)*100) / 100
	return &f
}

func siteReading(r db.ListLatestSiteObservationsRow) *SiteReading {
	out := &SiteReading{
		Source: r.Source, Kind: r.Kind, ObservedAt: r.ObservedAt.UTC(), DistanceMi: f4(r.DistanceMi),
		TempF: f4(r.TempF), FeelsF: f4(r.FeelsF), HumidityPct: f4(r.HumidityPct),
		WindMph: f4(r.WindMph), GustMph: f4(r.GustMph), WindDirDeg: f4(r.WindDirDeg),
		PrecipIn: f4(r.PrecipIn), VisibilityMi: f4(r.VisibilityMi), CloudCoverPct: f4(r.CloudCoverPct),
	}
	if r.WeatherCode.Valid {
		code := int(r.WeatherCode.Int16)
		out.WeatherCode = &code
	}
	return out
}

// siteSummaries turns the stored rows of some locations into their lines.
// The primary weather reading of a location is the one from the source
// siteweather.Precedence ranks best among the samples of the last
// siteReadingFresh; when none is that new, the newest one in the window,
// whatever its source. The lightning status is the satellite row, if it is
// recent enough to still mean anything. An alert count is known only for a
// location the alerts query answered for (its alerts were fetched lately);
// a weather sample says nothing about alerts.
func siteSummaries(now time.Time, obs []db.ListLatestSiteObservationsRow, alerts []db.CountSiteAlertsInForceRow) (readings map[int32]*SiteReading, strikes map[int32]*SiteLightning, inForce map[int32]*int32) {
	readings, strikes, inForce = map[int32]*SiteReading{}, map[int32]*SiteLightning{}, map[int32]*int32{}
	type pick struct {
		fresh bool
		rank  int
		at    time.Time
	}
	best := map[int32]pick{}
	for _, r := range obs {
		if r.Source == siteweather.SourceGLM {
			if r.LightningStatus.Valid && now.Sub(r.ObservedAt) <= siteLightningMaxAge {
				l := &SiteLightning{Status: r.LightningStatus.String, NearestMi: f4(r.LightningNearestMi),
					ObservedAt: r.ObservedAt.UTC(), Source: lightning.Source}
				if r.Strikes10mi != nil {
					l.Strikes10mi = *r.Strikes10mi
				}
				if r.Strikes30mi != nil {
					l.Strikes30mi = *r.Strikes30mi
				}
				strikes[r.SublocationID] = l
			}
			continue
		}
		is := pick{fresh: now.Sub(r.ObservedAt) <= siteReadingFresh, rank: siteweather.Rank(r.Source), at: r.ObservedAt}
		if was, ok := best[r.SublocationID]; ok {
			var better bool
			switch {
			case is.fresh != was.fresh:
				better = is.fresh
			case is.fresh:
				better = is.rank < was.rank
			default: // neither is fresh: the newer one, the better source on a tie
				better = is.at.After(was.at) || (is.at.Equal(was.at) && is.rank < was.rank)
			}
			if !better {
				continue
			}
		}
		best[r.SublocationID] = is
		readings[r.SublocationID] = siteReading(r)
	}
	for _, a := range alerts {
		n := a.Alerts
		inForce[a.SublocationID] = &n
	}
	return readings, strikes, inForce
}

// ── Operations ───────────────────────────────────────────────────────

func registerSiteConditions(api huma.API, d Deps) {
	store := d.Store
	tags := []string{tagSite}
	who := " The location is read by id and must be one the caller may see: a token of its account, a member of its account (a restricted viewer only where a camera was picked for them) or NationCam staff. " +
		"A public, approved location of another account or of none is also read by a caller who may view a camera that stands there (a token of the camera's account, or a member of it who may view that camera); a private location never is. " +
		"Anything else answers 404, the same as an id that does not exist. 403 for a private location of an account that is not in service. 404 for a location with no coordinates."

	huma.Register(api, huma.Operation{
		OperationID: "get-location-weather",
		Method:      http.MethodGet,
		Path:        "/locations/{location_id}/weather",
		Summary:     "Get the weather at one of an account's locations",
		Description: "Current conditions with the outdoor estimates (heat stress, UV, air quality, rain in the next hour, storm potential), from Open-Meteo, reused for ten minutes. Weather data by Open-Meteo.com." + who +
			" 502 if the weather service is down and there is no earlier reading to serve.",
		Tags:     tags,
		Security: requires(scopeReadWeather),
	}, func(ctx context.Context, in *locationPath) (*siteWeatherOutput, error) {
		site, err := d.siteLocation(ctx, in.LocationID)
		if err != nil {
			return nil, err
		}
		out := &siteWeatherOutput{CacheControl: sitePrivateCache}
		return out, d.siteFeed(ctx, FeedWeather, site, &out.Body)
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-location-conditions",
		Method:      http.MethodGet,
		Path:        "/locations/{location_id}/conditions",
		Summary:     "Get the forecast, tides and river stage at one of an account's locations",
		Description: "A three-day forecast and the next 12 hours (Open-Meteo), with NOAA tide predictions and USGS river stage where a station is near, reused for 30 minutes. " +
			"Each part is independent: one that could not be fetched is empty or absent and the rest is still returned. Weather data by Open-Meteo.com." + who,
		Tags:     tags,
		Security: requires(scopeReadWeather),
	}, func(ctx context.Context, in *locationPath) (*siteConditionsOutput, error) {
		site, err := d.siteLocation(ctx, in.LocationID)
		if err != nil {
			return nil, err
		}
		out := &siteConditionsOutput{CacheControl: sitePrivateCache}
		return out, d.siteFeed(ctx, FeedConditions, site, &out.Body)
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-location-lightning",
		Method:      http.MethodGet,
		Path:        "/locations/{location_id}/lightning",
		Summary:     "Get the lightning status around one of an account's locations",
		Description: "Strikes seen by satellite (NOAA GOES) near the location in the last 30 minutes, worked out at the moment of the request. Informational only: this is not ground-based detection and not a certified safety system." + who +
			" 503 when the feed is more than five minutes old: treat that as unknown, never as clear.",
		Tags:     tags,
		Security: requires(scopeReadWeather),
	}, func(ctx context.Context, in *locationPath) (*siteLightningOutput, error) {
		site, err := d.siteLocation(ctx, in.LocationID)
		if err != nil {
			return nil, err
		}
		out := &siteLightningOutput{CacheControl: "no-store"}
		return out, d.siteFeed(ctx, FeedLightning, site, &out.Body)
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-location-lightning-strikes",
		Method:      http.MethodGet,
		Path:        "/locations/{location_id}/lightning/strikes",
		Summary:     "List the lightning strikes near one of an account's locations",
		Description: "Each strike the satellite (NOAA GOES) saw within 30 miles of the location in the last 60 minutes, newest first, with its distance and direction from the location. Informational only: not ground-based detection and not a certified safety system." + who +
			" 503 when the feed is more than five minutes old: an empty list always means none were seen, never that it is not known.",
		Tags:     tags,
		Security: requires(scopeReadWeather),
	}, func(ctx context.Context, in *locationPath) (*siteStrikesOutput, error) {
		site, err := d.siteLocation(ctx, in.LocationID)
		if err != nil {
			return nil, err
		}
		var raw struct {
			Strikes   []Strike `json:"strikes"`
			Source    string   `json:"source"`
			UpdatedAt string   `json:"updated_at"`
		}
		if err := d.siteFeed(ctx, FeedStrikes, site, &raw); err != nil {
			return nil, err
		}
		out := &siteStrikesOutput{CacheControl: "no-store"}
		out.Body.Source, out.Body.UpdatedAt = raw.Source, raw.UpdatedAt
		if out.Body.Data = raw.Strikes; out.Body.Data == nil {
			out.Body.Data = []Strike{}
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-location-alerts",
		Method:      http.MethodGet,
		Path:        "/locations/{location_id}/alerts",
		Summary:     "List the weather alerts in force at one of an account's locations",
		Description: "Active National Weather Service watches, warnings and advisories for the location's coordinates, most severe first, reused for five minutes. " +
			"If the service cannot be reached the list is empty rather than an error." + who,
		Tags:     tags,
		Security: requires(scopeReadWeather),
	}, func(ctx context.Context, in *locationPath) (*siteAlertsOutput, error) {
		site, err := d.siteLocation(ctx, in.LocationID)
		if err != nil {
			return nil, err
		}
		var raw struct {
			Alerts []Alert `json:"alerts"`
		}
		if err := d.siteFeed(ctx, FeedAlerts, site, &raw); err != nil {
			return nil, err
		}
		out := &siteAlertsOutput{CacheControl: sitePrivateCache}
		if out.Body.Data = raw.Alerts; out.Body.Data == nil {
			out.Body.Data = []Alert{}
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-account-site-conditions",
		Method:      http.MethodGet,
		Path:        "/accounts/{account_id}/site-conditions",
		Summary:     "List the latest stored conditions of an account's locations",
		Description: "One line for each of the account's locations the caller may see (a restricted viewer: only those holding a camera picked for them), up to 500, oldest location first: " +
			"the latest weather reading the recorder stored, the latest stored satellite lightning status, and how many National Weather Service alerts are in force. " +
			"It reads only what is stored and asks no weather service, so it is cheap enough for a wall of cameras. " +
			"Only locations of an account on a plan are recorded (every 15 minutes); for any other, and for a location with no coordinates, the three parts are absent, which means unknown. " +
			"The reading is from the best source among the samples of the last 30 minutes (a station on the site, then the weather model, then the nearest NWS station); when none is that new, the newest stored one. " +
			"`alerts_in_force` is present, possibly 0, only when the recorder fetched the location's alerts in the last 35 minutes; absent means unknown, never none. " +
			"A private location of an account that is not in service is listed with service `frozen` and nothing else. " +
			"The lightning status is satellite detection (NOAA GOES), informational only: not a certified safety system. An account the caller does not belong to answers 404.",
		Tags:     tags,
		Security: requires(scopeReadWeather),
	}, func(ctx context.Context, in *siteConditionsListInput) (*siteConditionsListOutput, error) {
		picked, ok, err := viewOf(ctx, store, &in.AccountID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
		}
		if !ok {
			return nil, fail(ctx, http.StatusNotFound, "account not found")
		}
		staffCaller := caller(ctx).Admin
		if staffCaller { // staff pass for any id: make sure there is an account
			if _, err := store.GetAccountV1(ctx, in.AccountID); isNotFound(err) {
				return nil, fail(ctx, http.StatusNotFound, "account not found")
			} else if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "account lookup failed", err)
			}
		}
		rows, err := store.ListLocationsV1(ctx, db.ListLocationsV1Params{AccountID: &in.AccountID, PickedFor: picked, RowLimit: siteConditionsMax})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "location list failed", err)
		}
		out := &siteConditionsListOutput{CacheControl: sitePrivateCache}
		out.Body.Data = make([]SiteConditions, 0, len(rows))
		// Every row is this account's, so whether its private locations are
		// in service is one lookup, made only if there is a private one. The
		// service field states it for everyone; staff (who are never
		// refused) still get the readings of a frozen location.
		frozenPrivate := false
		if slices.ContainsFunc(rows, func(r db.ListLocationsV1Row) bool { return r.Visibility == "private" }) {
			if frozenPrivate, err = d.privateOff(ctx, in.AccountID); err != nil {
				return nil, err
			}
		}
		var shown []int32
		withheld := map[int32]bool{}
		for _, r := range rows {
			line := SiteConditions{LocationID: r.SublocationID, Name: r.Name, Service: "on", HasCoordinates: r.Lat.Valid && r.Lng.Valid}
			if frozenPrivate && r.Visibility == "private" {
				line.Service = "frozen"
				if !staffCaller {
					withheld[r.SublocationID] = true
				}
			}
			if line.HasCoordinates && !withheld[r.SublocationID] {
				shown = append(shown, r.SublocationID)
			}
			out.Body.Data = append(out.Body.Data, line)
		}
		if len(shown) == 0 {
			return out, nil
		}
		now := d.now()
		obs, err := store.ListLatestSiteObservations(ctx, db.ListLatestSiteObservationsParams{LocationIds: shown, Since: now.Add(-siteReadingMaxAge), Until: now})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "stored conditions lookup failed", err)
		}
		alerts, err := store.CountSiteAlertsInForce(ctx, db.CountSiteAlertsInForceParams{LocationIds: shown, SeenSince: now.Add(-siteAlertSeenWithin), CheckedSince: now.Add(-siteAlertsCheckedWithin), At: now})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "stored alerts lookup failed", err)
		}
		readings, strikes, inForce := siteSummaries(now, obs, alerts)
		for i := range out.Body.Data {
			line := &out.Body.Data[i]
			if withheld[line.LocationID] || !line.HasCoordinates {
				continue
			}
			line.Reading, line.Lightning, line.AlertsInForce = readings[line.LocationID], strikes[line.LocationID], inForce[line.LocationID]
		}
		return out, nil
	})

	registerSiteHistory(api, d)
}
