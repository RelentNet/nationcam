package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
)

// What /api/v1's public catalogue borrows from the unversioned public routes
// (DAN-584). Nothing here is a second implementation: each function runs the
// same handler or helper the old route runs, with the same cache entries, so
// the two surfaces cannot drift apart while both are live.

// v1Cache returns nil (no caching) without Redis, as an untyped nil so
// apiv1's nil check holds.
func v1Cache(c *cache.Cache) apiv1.Cache {
	if c == nil {
		return nil
	}
	return c
}

// v1PosterURL is the public still of a camera on the streaming server, the
// same address streamPoster gives the web app for a proxied src; "" for an
// external source with no still source of its own, which has no still.
func v1PosterURL(videoID int32, src, stillSrc string) string {
	if HasStill(src, stillSrc) {
		return fmt.Sprintf("%s/%d/poster.jpg", hlsPathPrefix, videoID)
	}
	return ""
}

// callLegacy runs one unversioned GET handler in this process and returns
// what it answered. params are the chi URL parameters the handler reads.
func callLegacy(ctx context.Context, h http.HandlerFunc, params map[string]string, query url.Values) (int, []byte) {
	rctx := chi.NewRouteContext()
	for k, v := range params {
		rctx.URLParams.Add(k, v)
	}
	target := "/"
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(context.WithValue(ctx, chi.RouteCtxKey, rctx), http.MethodGet, target, nil)
	if err != nil {
		return http.StatusInternalServerError, nil
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// v1LocationFeed serves a location's weather, conditions, lightning and
// alerts from the handlers behind /sublocations/{slug}/…: same lookup (so a
// location that is not public is a 404), same upstream calls, same cache.
func v1LocationFeed(weather, conditions, lightningH, alerts http.HandlerFunc) func(ctx context.Context, feed, slug string) (int, []byte) {
	feeds := map[string]http.HandlerFunc{
		apiv1.FeedWeather:    weather,
		apiv1.FeedConditions: conditions,
		apiv1.FeedLightning:  lightningH,
		apiv1.FeedAlerts:     alerts,
	}
	return func(ctx context.Context, feed, slug string) (int, []byte) {
		h, ok := feeds[feed]
		if !ok {
			return http.StatusInternalServerError, nil
		}
		return callLegacy(ctx, h, map[string]string{"slug": slug}, nil)
	}
}

// v1AudioStations lists the stations for a camera's player through the
// /audio/stations handler, which never fails: a source that is down is left
// out.
func v1AudioStations(stations http.HandlerFunc) func(ctx context.Context, cameraID int32) []apiv1.AudioStation {
	return func(ctx context.Context, cameraID int32) []apiv1.AudioStation {
		q := url.Values{}
		if cameraID > 0 {
			q.Set("video_id", strconv.Itoa(int(cameraID)))
		}
		status, body := callLegacy(ctx, stations, nil, q)
		var out []apiv1.AudioStation
		if status != http.StatusOK || json.Unmarshal(body, &out) != nil {
			return nil
		}
		return out
	}
}

// v1Ad picks an ad the way /ads/next and /ads/banner do: the cached
// candidate set of the winning scope, then a fresh weighted draw.
func v1Ad(pool *pgxpool.Pool, c *cache.Cache) func(ctx context.Context, q apiv1.AdQuery) (*db.ResolveAdsRow, error) {
	return func(ctx context.Context, q apiv1.AdQuery) (*db.ResolveAdsRow, error) {
		candidates, _, err := adCandidates(ctx, pool, c, db.ResolveAdsParams{
			AdType: q.Type, VideoID: q.CameraID, SublocationID: q.LocationID, StateID: q.StateID, Placement: q.Placement,
		})
		if err != nil {
			return nil, err
		}
		return pickWeighted(candidates), nil
	}
}

// v1CheckSubmission applies POST /submissions' own trimming, caps and
// details rules, and returns the row that route would store.
func v1CheckSubmission(s apiv1.Submission) (db.CreateSubmissionParams, string) {
	req := submissionRequest{
		Name: s.Name, Email: s.Email, Message: s.Message, Kind: s.Kind,
		Company: s.Company, Phone: s.Phone, SiteCity: s.SiteCity, SiteState: s.SiteState,
	}
	if s.Details != nil {
		raw, err := json.Marshal(s.Details)
		if err != nil {
			return db.CreateSubmissionParams{}, "details must be a JSON object"
		}
		req.Details = raw
	}
	if msg := req.validate(); msg != "" {
		return db.CreateSubmissionParams{}, msg
	}
	return db.CreateSubmissionParams{
		Name: req.Name, Email: req.Email, Message: req.Message, Kind: req.Kind,
		Company: req.Company, Phone: req.Phone, SiteCity: req.SiteCity, SiteState: req.SiteState,
		Details: req.Details,
	}, ""
}

// v1Catalogue fills in what apiv1's catalogue needs. submitRL is the
// limiter POST /submissions uses, so the form has one budget whichever
// route it arrives by.
func v1Catalogue(d apiv1.Deps, pool *pgxpool.Pool, c *cache.Cache, azuracastURL string, lightningStore *lightning.Store, submitRL *mw.RateLimiter) apiv1.Deps {
	d.Cache = v1Cache(c)
	d.PosterURL = v1PosterURL
	d.RecordView = func(ctx context.Context, stateSlug, locationSlug, cameraSlug string) {
		recordView(ctx, pool, c, db.GetVideoBySlugParams{StateSlug: stateSlug, SublocationSlug: locationSlug, Slug: cameraSlug})
	}
	d.LocationFeed = v1LocationFeed(
		GetWeather(pool, c), GetConditions(pool, c),
		GetLightning(LightningSiteFromDB(pool), lightningStore), GetAlerts(AlertsSiteFromDB(pool), c),
	)
	// A member's read of a location by id (DAN-588): the same cores, no slug.
	d.SiteFeed = v1SiteFeed(c, lightningStore)
	d.AudioStations = v1AudioStations(AudioStations(pool, c, azuracastURL))
	d.Ad = v1Ad(pool, c)
	d.CheckSubmission = v1CheckSubmission
	d.SubmissionAllowed = submitRL.Allow
	return d
}
