package handler

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
)

// Weather, conditions, alerts and lightning are each worked out for a point
// (weatherAt, conditionsAt, alertsAt, lightningAt). Two callers reach those
// cores (DAN-588):
//
//   - the public routes, by slug, through the public lookup: a location that
//     is not public has no slug as far as they are concerned (404);
//   - a member's read of a location by id (/v1/locations/{id}/…), through
//     v1SiteFeed, after apiv1 has checked that the caller may see the
//     location. That path never has a slug.

// sitePoint is a place the readings are worked out for.
type sitePoint struct {
	// Key names the place in Redis keys and log lines: the slug on the
	// public routes, "loc:{id}" for a member. A slug never holds a colon
	// (generate_slug strips it), so the two cannot name the same entry.
	Key      string
	Lat, Lng float64
	// The location's own tide station and river gauge: see sourceOverride.
	NoaaStationID, UsgsSiteID pgtype.Text
}

// publicSite resolves a slug to a public location with coordinates. ok is
// false for an unknown slug, a location that is not public (pending,
// rejected, private) and one with no coordinates: all are a 404.
type publicSite func(ctx context.Context, slug string) (p sitePoint, ok bool)

// publicSiteFromDB is the production publicSite: GetSublocationBySlug, the
// query that carries the rule for what is public.
func publicSiteFromDB(pool *pgxpool.Pool) publicSite {
	return func(ctx context.Context, slug string) (sitePoint, bool) {
		sub, err := db.New(pool).GetSublocationBySlug(ctx, slug)
		if err != nil || !sub.Lat.Valid || !sub.Lng.Valid {
			return sitePoint{}, false
		}
		return sitePoint{Key: sub.Slug, Lat: sub.Lat.Float64, Lng: sub.Lng.Float64,
			NoaaStationID: sub.NoaaStationID, UsgsSiteID: sub.UsgsSiteID}, true
	}
}

// memberSiteKey is how a location read by id is named in Redis and the log.
func memberSiteKey(locationID int32) string {
	return "loc:" + strconv.Itoa(int(locationID))
}

// ── Strikes ──────────────────────────────────────────────────────────

// StrikesRadiusMi and StrikesWindow bound the strikes list: the caution
// radius, and everything the store keeps.
const (
	StrikesRadiusMi = lightning.CautionRadiusMi
	StrikesWindow   = lightning.Retention
)

type lightningStrike struct {
	At         string  `json:"at"`
	DistanceMi float64 `json:"distance_mi"`
	BearingDeg float64 `json:"bearing_deg"`
}

type lightningStrikesResponse struct {
	Strikes   []lightningStrike `json:"strikes"`
	Source    string            `json:"source"`
	UpdatedAt string            `json:"updated_at"`
}

// bearingDeg is the compass direction from one point to another, in whole
// degrees clockwise from north.
func bearingDeg(lat1, lon1, lat2, lon2 float64) float64 {
	rad := math.Pi / 180
	p1, p2, dl := lat1*rad, lat2*rad, (lon2-lon1)*rad
	y := math.Sin(dl) * math.Cos(p2)
	x := math.Cos(p1)*math.Sin(p2) - math.Sin(p1)*math.Cos(p2)*math.Cos(dl)
	deg := math.Mod(math.Atan2(y, x)/rad+360, 360)
	return math.Mod(math.Round(deg), 360)
}

// strikesAt lists the strikes the satellite saw within StrikesRadiusMi of a
// point in the last StrikesWindow, newest first. Like lightningAt it answers
// 503 when the feed is out of date, so an empty list always means "none
// seen", never "not known".
func strikesAt(w http.ResponseWriter, store *lightning.Store, lat, lon float64, t time.Time) {
	w.Header().Set("Cache-Control", "no-store")
	if store == nil || store.Stale(t) {
		var updated *string
		if store != nil && !store.UpdatedAt().IsZero() {
			s := rfc3339(store.UpdatedAt())
			updated = &s
		}
		writeJSON(w, http.StatusServiceUnavailable, lightningUnavailable{Error: "lightning data unavailable", UpdatedAt: updated})
		return
	}
	out := lightningStrikesResponse{Strikes: []lightningStrike{}, Source: lightning.Source, UpdatedAt: rfc3339(store.UpdatedAt())}
	flashes := store.Flashes()
	sort.SliceStable(flashes, func(i, j int) bool { return flashes[i].Time.After(flashes[j].Time) })
	for _, f := range flashes {
		if f.Time.After(t) || t.Sub(f.Time) > StrikesWindow {
			continue
		}
		mi := lightning.DistanceMi(lat, lon, f.Lat, f.Lon)
		if mi > StrikesRadiusMi {
			continue
		}
		out.Strikes = append(out.Strikes, lightningStrike{
			At: rfc3339(f.Time), DistanceMi: math.Round(mi*10) / 10, BearingDeg: bearingDeg(lat, lon, f.Lat, f.Lon),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// ── A member's read, by location id ──────────────────────────────────

// v1SiteFeed answers apiv1.Deps.SiteFeed: one reading for a location the
// caller was already allowed to see, worked out by the same cores as the
// public routes. Nothing here takes or looks up a slug.
func v1SiteFeed(c *cache.Cache, store *lightning.Store) func(ctx context.Context, feed string, site apiv1.Site) (int, []byte) {
	return siteFeed(c, store, fetchNWSAlerts, time.Now)
}

func siteFeed(c *cache.Cache, store *lightning.Store, alerts func(ctx context.Context, lat, lon float64) ([]nwsAlert, error), now func() time.Time) func(ctx context.Context, feed string, site apiv1.Site) (int, []byte) {
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }
	return func(ctx context.Context, feed string, site apiv1.Site) (int, []byte) {
		p := sitePoint{Key: memberSiteKey(site.LocationID), Lat: site.Lat, Lng: site.Lng,
			NoaaStationID: text(site.NoaaStationID), UsgsSiteID: text(site.UsgsSiteID)}
		rec := httptest.NewRecorder()
		switch feed {
		case apiv1.FeedWeather:
			weatherAt(rec, ctx, c, p)
		case apiv1.FeedConditions:
			conditionsAt(rec, ctx, c, p)
		case apiv1.FeedAlerts:
			alertsAt(rec, ctx, c, p.Key, p.Lat, p.Lng, alerts)
		case apiv1.FeedLightning:
			lightningAt(rec, store, p.Lat, p.Lng, now())
		case apiv1.FeedStrikes:
			strikesAt(rec, store, p.Lat, p.Lng, now())
		default:
			return http.StatusInternalServerError, nil
		}
		return rec.Code, rec.Body.Bytes()
	}
}
