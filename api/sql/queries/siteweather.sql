-- Weather recording (DAN-587). internal/siteweather is the only reader and
-- writer. Nothing here deletes.

-- ListRecorderSites is every camera whose location the weather recorder may
-- record: active or paused, at a location, owned by an account that has a
-- plan. A camera with no account, and one whose account has no plan (a free
-- personal account, a company account that never paid), is never returned.
-- Whether the plan is in service right now (not frozen, not ended) is
-- plans.Resolve's answer, applied by recorderSitesAt in cmd/server. Locations
-- without coordinates are returned so staff can be told about them; nothing
-- is recorded for one.
-- name: ListRecorderSites :many
SELECT v.video_id, v.account_id, sub.sublocation_id, sub.lat, sub.lng,
       sub.timezone, sub.nws_station_id, sub.nws_station_mi,
       a.plan AS account_plan,
       COALESCE(a.billing_status, 'exempt')::text AS billing_status, a.grace_ends_at,
       a.service_override, a.service_override_until
FROM videos v
JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
LEFT JOIN accounts a ON a.account_id = v.account_id
WHERE v.status IN ('active', 'paused')
  AND v.account_id IS NOT NULL
  AND a.plan IS NOT NULL AND a.plan <> ''
ORDER BY sub.sublocation_id, v.video_id;

-- InsertSiteObservation writes one sample once: a second writer of the same
-- (location, source, time) changes nothing. Returns the rows written.
-- name: InsertSiteObservation :execrows
INSERT INTO site_observations (
  sublocation_id, account_id, source, kind, observed_at, status, error, backfilled,
  lat, lng, distance_mi, temp_f, feels_f, humidity_pct, wind_mph, gust_mph, wind_dir_deg,
  precip_in, precip_interval_s, visibility_mi, cloud_cover_pct, weather_code,
  lightning_status, lightning_nearest_mi, strikes_10mi, strikes_30mi,
  lightning_alert_min, lightning_caution_min
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8,
  $9, $10, $11, $12, $13, $14, $15, $16, $17,
  $18, $19, $20, $21, $22,
  $23, $24, $25, $26,
  $27, $28
)
ON CONFLICT (sublocation_id, source, observed_at) DO NOTHING;

-- UpsertSiteAlert records an alert seen in force: first_seen_at is kept from
-- the first sighting, last_seen_at and the end time follow the latest one.
-- name: UpsertSiteAlert :exec
INSERT INTO site_alerts (sublocation_id, source, alert_id, event, severity, headline, onset, ends, first_seen_at, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)
ON CONFLICT (sublocation_id, source, alert_id) DO UPDATE
SET last_seen_at = GREATEST(site_alerts.last_seen_at, EXCLUDED.last_seen_at),
    ends = COALESCE(EXCLUDED.ends, site_alerts.ends);

-- name: ListOpenCameraPlacements :many
SELECT video_id, sublocation_id, from_at FROM camera_placements WHERE to_at IS NULL ORDER BY video_id;

-- name: OpenCameraPlacement :exec
INSERT INTO camera_placements (video_id, sublocation_id, from_at) VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING;

-- name: CloseCameraPlacement :exec
UPDATE camera_placements SET to_at = $2 WHERE video_id = $1 AND to_at IS NULL;

-- SetSublocationWeatherStation stores the observation station the recorder
-- found for a location, and its timezone when the upstream gave one.
-- name: SetSublocationWeatherStation :exec
UPDATE sublocations
SET nws_station_id = $2, nws_station_mi = $3,
    timezone = COALESCE(NULLIF(sqlc.arg(timezone)::text, ''), timezone)
WHERE sublocation_id = $1;

-- SetSublocationTimezone fills a location's timezone once.
-- name: SetSublocationTimezone :exec
UPDATE sublocations SET timezone = $2 WHERE sublocation_id = $1 AND timezone IS NULL;

-- CountSiteObservationGaps is how many samples failed per location since a time.
-- name: CountSiteObservationGaps :many
SELECT sublocation_id, COUNT(*)::int AS gaps
FROM site_observations
WHERE status = 'failed' AND observed_at >= $1
GROUP BY sublocation_id
ORDER BY sublocation_id;
