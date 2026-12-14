-- Weather recording (DAN-587). internal/siteweather is the only writer; the
-- last two queries are read by /v1 for an account's members (DAN-588).
-- Nothing here deletes.

-- ListRecorderSites is every camera whose location the weather recorder may
-- record: active or paused, at a location, owned by an account that has a
-- plan. A camera with no account, and one whose account has no plan (a free
-- personal account, a company account that never paid), is never returned.
-- Whether the plan is in service right now (not frozen, not ended) is
-- plans.Resolve's answer, applied by recorderSitesAt in cmd/server. Locations
-- without coordinates are returned so staff can be told about them; nothing
-- is recorded for one. location_account_id is the location's own account
-- (NULL for none): the owner stored with its samples. What the recorder
-- found earlier for the location (site_weather_meta) comes with it.
-- name: ListRecorderSites :many
SELECT v.video_id, v.account_id, sub.sublocation_id, sub.lat, sub.lng,
       sub.account_id AS location_account_id,
       m.timezone, m.nws_station_id, m.nws_station_mi,
       a.plan AS account_plan,
       COALESCE(a.billing_status, 'exempt')::text AS billing_status, a.grace_ends_at,
       a.service_override, a.service_override_until
FROM videos v
JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
LEFT JOIN accounts a ON a.account_id = v.account_id
LEFT JOIN site_weather_meta m ON m.sublocation_id = sub.sublocation_id
WHERE v.status IN ('active', 'paused')
  AND v.account_id IS NOT NULL
  AND a.plan IS NOT NULL AND a.plan <> ''
ORDER BY sub.sublocation_id, v.video_id;

-- InsertSiteObservation offers one sample. A stored value is never changed;
-- only gaps and NULLs are filled:
--   no row for the key yet                the sample is written
--   stored 'failed', offered 'ok'         the gap row becomes the reading, and
--                                         recorded_at becomes now(), so a late
--                                         fill shows as late
--   stored 'ok', offered 'ok'             each column that is NULL in the stored
--                                         row takes the offered value (the NWS
--                                         first publishes an observation with
--                                         values missing); a stored value stays,
--                                         and so does recorded_at
--   offered 'failed' over any stored row  nothing
-- So two servers offering the same sample store it once, and a gap row never
-- replaces a reading. Returns the rows written or changed (0 or 1).
-- name: InsertSiteObservation :execrows
INSERT INTO site_observations AS o (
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
ON CONFLICT (sublocation_id, source, observed_at) DO UPDATE
SET status = 'ok',
    error = '',
    kind = CASE WHEN o.status = 'failed' THEN EXCLUDED.kind ELSE o.kind END,
    account_id = CASE WHEN o.status = 'failed' THEN COALESCE(EXCLUDED.account_id, o.account_id) ELSE o.account_id END,
    backfilled = CASE WHEN o.status = 'failed' THEN EXCLUDED.backfilled ELSE o.backfilled END,
    recorded_at = CASE WHEN o.status = 'failed' THEN now() ELSE o.recorded_at END,
    lat = COALESCE(o.lat, EXCLUDED.lat),
    lng = COALESCE(o.lng, EXCLUDED.lng),
    distance_mi = COALESCE(o.distance_mi, EXCLUDED.distance_mi),
    temp_f = COALESCE(o.temp_f, EXCLUDED.temp_f),
    feels_f = COALESCE(o.feels_f, EXCLUDED.feels_f),
    humidity_pct = COALESCE(o.humidity_pct, EXCLUDED.humidity_pct),
    wind_mph = COALESCE(o.wind_mph, EXCLUDED.wind_mph),
    gust_mph = COALESCE(o.gust_mph, EXCLUDED.gust_mph),
    wind_dir_deg = COALESCE(o.wind_dir_deg, EXCLUDED.wind_dir_deg),
    precip_in = COALESCE(o.precip_in, EXCLUDED.precip_in),
    precip_interval_s = COALESCE(o.precip_interval_s, EXCLUDED.precip_interval_s),
    visibility_mi = COALESCE(o.visibility_mi, EXCLUDED.visibility_mi),
    cloud_cover_pct = COALESCE(o.cloud_cover_pct, EXCLUDED.cloud_cover_pct),
    weather_code = COALESCE(o.weather_code, EXCLUDED.weather_code),
    lightning_status = COALESCE(o.lightning_status, EXCLUDED.lightning_status),
    lightning_nearest_mi = COALESCE(o.lightning_nearest_mi, EXCLUDED.lightning_nearest_mi),
    strikes_10mi = COALESCE(o.strikes_10mi, EXCLUDED.strikes_10mi),
    strikes_30mi = COALESCE(o.strikes_30mi, EXCLUDED.strikes_30mi),
    lightning_alert_min = COALESCE(o.lightning_alert_min, EXCLUDED.lightning_alert_min),
    lightning_caution_min = COALESCE(o.lightning_caution_min, EXCLUDED.lightning_caution_min)
WHERE EXCLUDED.status = 'ok'
  AND (o.status = 'failed'
       OR ROW(COALESCE(o.lat, EXCLUDED.lat),
          COALESCE(o.lng, EXCLUDED.lng),
          COALESCE(o.distance_mi, EXCLUDED.distance_mi),
          COALESCE(o.temp_f, EXCLUDED.temp_f),
          COALESCE(o.feels_f, EXCLUDED.feels_f),
          COALESCE(o.humidity_pct, EXCLUDED.humidity_pct),
          COALESCE(o.wind_mph, EXCLUDED.wind_mph),
          COALESCE(o.gust_mph, EXCLUDED.gust_mph),
          COALESCE(o.wind_dir_deg, EXCLUDED.wind_dir_deg),
          COALESCE(o.precip_in, EXCLUDED.precip_in),
          COALESCE(o.precip_interval_s, EXCLUDED.precip_interval_s),
          COALESCE(o.visibility_mi, EXCLUDED.visibility_mi),
          COALESCE(o.cloud_cover_pct, EXCLUDED.cloud_cover_pct),
          COALESCE(o.weather_code, EXCLUDED.weather_code),
          COALESCE(o.lightning_status, EXCLUDED.lightning_status),
          COALESCE(o.lightning_nearest_mi, EXCLUDED.lightning_nearest_mi),
          COALESCE(o.strikes_10mi, EXCLUDED.strikes_10mi),
          COALESCE(o.strikes_30mi, EXCLUDED.strikes_30mi),
          COALESCE(o.lightning_alert_min, EXCLUDED.lightning_alert_min),
          COALESCE(o.lightning_caution_min, EXCLUDED.lightning_caution_min))
          IS DISTINCT FROM
          ROW(o.lat, o.lng, o.distance_mi, o.temp_f, o.feels_f, o.humidity_pct, o.wind_mph, o.gust_mph, o.wind_dir_deg, o.precip_in, o.precip_interval_s, o.visibility_mi, o.cloud_cover_pct, o.weather_code, o.lightning_status, o.lightning_nearest_mi, o.strikes_10mi, o.strikes_30mi, o.lightning_alert_min, o.lightning_caution_min));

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

-- OpenCameraPlacement and CloseCameraPlacement are run together, in one
-- transaction, by siteweather.PG.MovePlacements: a camera that moved has its
-- old row closed and its new one opened, or neither.
-- name: OpenCameraPlacement :exec
INSERT INTO camera_placements (video_id, sublocation_id, from_at) VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING;

-- name: CloseCameraPlacement :exec
UPDATE camera_placements SET to_at = $2 WHERE video_id = $1 AND to_at IS NULL;

-- SetSiteWeatherStation stores the observation station the recorder found
-- for a location, and its timezone when the upstream gave one. It writes
-- site_weather_meta, never sublocations: a location's own row (and the
-- updated_at public responses carry) is not the recorder's to touch.
-- name: SetSiteWeatherStation :exec
INSERT INTO site_weather_meta AS m (sublocation_id, nws_station_id, nws_station_mi, timezone, looked_up_at)
VALUES ($1, $2, $3, NULLIF(sqlc.arg(timezone)::text, ''), now())
ON CONFLICT (sublocation_id) DO UPDATE
SET nws_station_id = EXCLUDED.nws_station_id,
    nws_station_mi = EXCLUDED.nws_station_mi,
    timezone = COALESCE(EXCLUDED.timezone, m.timezone),
    looked_up_at = now(),
    updated_at = now();

-- SetSiteWeatherTimezone fills a location's timezone once.
-- name: SetSiteWeatherTimezone :exec
INSERT INTO site_weather_meta AS m (sublocation_id, timezone)
VALUES ($1, sqlc.arg(timezone)::text)
ON CONFLICT (sublocation_id) DO UPDATE
SET timezone = EXCLUDED.timezone, updated_at = now()
WHERE m.timezone IS NULL;

-- CountSiteObservationGaps is how many samples failed per location since a time.
-- name: CountSiteObservationGaps :many
SELECT sublocation_id, COUNT(*)::int AS gaps
FROM site_observations
WHERE status = 'failed' AND observed_at >= $1
GROUP BY sublocation_id
ORDER BY sublocation_id;

-- ListLatestSiteObservations is the newest good sample of each source for
-- each of the given locations inside a window: what list-account-site-conditions
-- shows (DAN-588). A gap row and a sample filled in later are never "the
-- latest reading". Which source is the primary one is siteweather.Precedence's
-- answer, applied by the caller.
-- name: ListLatestSiteObservations :many
SELECT DISTINCT ON (o.sublocation_id, o.source)
       o.sublocation_id, o.source, o.kind, o.observed_at, o.distance_mi,
       o.temp_f, o.feels_f, o.humidity_pct, o.wind_mph, o.gust_mph, o.wind_dir_deg,
       o.precip_in, o.visibility_mi, o.cloud_cover_pct, o.weather_code,
       o.lightning_status, o.lightning_nearest_mi, o.strikes_10mi, o.strikes_30mi
FROM site_observations o
WHERE o.sublocation_id = ANY(sqlc.arg(location_ids)::int[])
  AND o.status = 'ok' AND NOT o.backfilled
  AND o.observed_at >= sqlc.arg(since)::timestamptz
  AND o.observed_at <= sqlc.arg(until)::timestamptz
ORDER BY o.sublocation_id, o.source, o.observed_at DESC;

-- SetSiteAlertsChecked notes that the NWS alerts were fetched for a location
-- at a time, whether or not any were in force. Only a fetch that succeeded
-- (and whose alerts were all stored) is noted, so "no alert rows" can be told
-- from "not known". Like the other two it writes site_weather_meta only.
-- name: SetSiteAlertsChecked :exec
INSERT INTO site_weather_meta AS m (sublocation_id, alerts_checked_at)
VALUES ($1, sqlc.arg(checked_at)::timestamptz)
ON CONFLICT (sublocation_id) DO UPDATE
SET alerts_checked_at = GREATEST(m.alerts_checked_at, EXCLUDED.alerts_checked_at),
    updated_at = now();

-- CountSiteAlertsInForce is how many recorded alerts are in force at each of
-- the given locations: seen by the recorder since seen_since and not ended.
-- Only a location whose alerts were fetched since checked_since has a row,
-- and its count may be 0: a known zero. No row means not known (the fetch
-- failed, the NWS is paused or not a source, the location is not recorded),
-- never "none".
-- name: CountSiteAlertsInForce :many
SELECT m.sublocation_id, COUNT(a.alert_id)::int AS alerts
FROM site_weather_meta m
LEFT JOIN site_alerts a ON a.sublocation_id = m.sublocation_id
  AND a.last_seen_at >= sqlc.arg(seen_since)::timestamptz
  AND (a.ends IS NULL OR a.ends > sqlc.arg(at)::timestamptz)
WHERE m.sublocation_id = ANY(sqlc.arg(location_ids)::int[])
  AND m.alerts_checked_at >= sqlc.arg(checked_since)::timestamptz
  AND m.alerts_checked_at <= sqlc.arg(at)::timestamptz
GROUP BY m.sublocation_id
ORDER BY m.sublocation_id;

-- Conditions on frames (DAN-577 step 3). The three reads below are all a
-- day of a camera's frames costs, however many frames it has: the linking is
-- done in memory by siteweather.Link.

-- ListCameraPlacements is where a camera has stood while it was recorded,
-- oldest first. A camera that was never recorded has none.
-- name: ListCameraPlacements :many
SELECT video_id, sublocation_id, from_at, to_at
FROM camera_placements
WHERE video_id = $1
ORDER BY from_at;

-- ListSiteObservationsBetween is every stored sample of the given locations
-- in a span of time, gap rows and samples filled in later included: one
-- range read on the (sublocation_id, observed_at) index per location.
-- name: ListSiteObservationsBetween :many
SELECT o.sublocation_id, o.source, o.kind, o.observed_at, o.status, o.error, o.backfilled,
       o.distance_mi, o.temp_f, o.feels_f, o.humidity_pct, o.wind_mph, o.gust_mph, o.wind_dir_deg,
       o.precip_in, o.precip_interval_s, o.visibility_mi, o.cloud_cover_pct, o.weather_code,
       o.lightning_status, o.lightning_nearest_mi, o.strikes_10mi, o.strikes_30mi
FROM site_observations o
WHERE o.sublocation_id = ANY(sqlc.arg(location_ids)::int[])
  AND o.observed_at >= sqlc.arg(since)::timestamptz
  AND o.observed_at <= sqlc.arg(until)::timestamptz
ORDER BY o.sublocation_id, o.observed_at, o.source;

-- ListSiteAlertsBetween is every alert of the given locations that could
-- have been in force inside a span of time: it had begun (its onset, or
-- when the recorder first saw it) by the end of the span and the recorder
-- still saw it at seen_since or later. Whether one was in force at a given
-- moment is siteweather.Link's answer. Both halves are ranges on an index:
-- "begun" on site_alerts_began, whose expression is the LEAST(...) below
-- character for character (keep them the same, or the index is not used),
-- and "still seen" on site_alerts_seen.
-- name: ListSiteAlertsBetween :many
SELECT a.sublocation_id, a.alert_id, a.event, a.severity, a.onset, a.ends, a.first_seen_at, a.last_seen_at
FROM site_alerts a
WHERE a.sublocation_id = ANY(sqlc.arg(location_ids)::int[])
  AND LEAST(a.first_seen_at, COALESCE(a.onset, a.first_seen_at)) <= sqlc.arg(until)::timestamptz
  AND a.last_seen_at >= sqlc.arg(seen_since)::timestamptz
ORDER BY a.sublocation_id, a.first_seen_at, a.alert_id;

-- SublocationHasCoordinates says whether a location has coordinates; no row
-- when there is no such location.
-- name: SublocationHasCoordinates :one
SELECT (lat IS NOT NULL AND lng IS NOT NULL)::boolean AS has_coordinates
FROM sublocations
WHERE sublocation_id = $1;

-- History and days (DAN-577 step 4). Reads, and one write: a closed day.
-- Nothing here deletes.

-- GetSiteWeatherMeta is what the recorder found out about a location; no
-- row before it has.
-- name: GetSiteWeatherMeta :one
SELECT sublocation_id, timezone, nws_station_id, nws_station_mi
FROM site_weather_meta
WHERE sublocation_id = $1;

-- ListSiteObservationsPage is one page of a location's stored samples in
-- (since, until], oldest first, gap rows and samples filled in later
-- included. A sample belongs to the time it ends at, so the span is open at
-- its start and closed at its end. The page starts after (after_at,
-- after_source) when after_at is given: the key of the last row of the page
-- before. One range read on the (sublocation_id, observed_at) index.
-- name: ListSiteObservationsPage :many
SELECT o.sublocation_id, o.source, o.kind, o.observed_at, o.recorded_at, o.status, o.error, o.backfilled,
       o.account_id, o.distance_mi, o.temp_f, o.feels_f, o.humidity_pct, o.wind_mph, o.gust_mph, o.wind_dir_deg,
       o.precip_in, o.precip_interval_s, o.visibility_mi, o.cloud_cover_pct, o.weather_code,
       o.lightning_status, o.lightning_nearest_mi, o.strikes_10mi, o.strikes_30mi,
       o.lightning_alert_min, o.lightning_caution_min
FROM site_observations o
WHERE o.sublocation_id = sqlc.arg(location_id)
  AND o.observed_at > sqlc.arg(since)::timestamptz
  AND o.observed_at <= sqlc.arg(until)::timestamptz
  AND (sqlc.narg(source)::text IS NULL OR o.source = sqlc.narg(source)::text)
  AND (sqlc.narg(after_at)::timestamptz IS NULL
       OR (o.observed_at, o.source) > (sqlc.narg(after_at)::timestamptz, sqlc.arg(after_source)::text))
ORDER BY o.observed_at, o.source
LIMIT sqlc.arg(row_limit);

-- ListSiteAlertHistory is one page of the alerts the recorder saw at a
-- location that had begun (first seen, or their onset) by until and were
-- still seen at since or later, newest first. The page starts after
-- (before_seen, before_id) when before_seen is given. The span is read on
-- the same two indexes as ListSiteAlertsBetween.
-- name: ListSiteAlertHistory :many
SELECT a.sublocation_id, a.source, a.alert_id, a.event, a.severity, a.headline,
       a.onset, a.ends, a.first_seen_at, a.last_seen_at
FROM site_alerts a
WHERE a.sublocation_id = sqlc.arg(location_id)
  AND LEAST(a.first_seen_at, COALESCE(a.onset, a.first_seen_at)) <= sqlc.arg(until)::timestamptz
  AND a.last_seen_at >= sqlc.arg(since)::timestamptz
  AND (sqlc.narg(before_seen)::timestamptz IS NULL
       OR (a.first_seen_at, a.alert_id) < (sqlc.narg(before_seen)::timestamptz, sqlc.arg(before_id)::text))
ORDER BY a.first_seen_at DESC, a.alert_id DESC
LIMIT sqlc.arg(row_limit);

-- UpsertSiteDay stores one source's figures for a closed local day. A day
-- already stored is replaced only by one worked out from at least as many
-- samples, so a pass that saw less (a second server, a database that lost
-- rows) never makes a closed day poorer. Returns the rows written (0 or 1).
-- name: UpsertSiteDay :execrows
INSERT INTO site_days AS d (
  sublocation_id, day, source, timezone,
  rain_in, rain_hours, max_wind_mph, max_gust_mph, min_temp_f, max_temp_f,
  lightning_alert_min, lightning_caution_min, samples, expected_samples, alerts,
  rain_samples, rain_expected, computed_at
) VALUES (
  $1, $2, $3, $4,
  $5, $6, $7, $8, $9, $10,
  $11, $12, $13, $14, $15,
  $16, $17, now()
)
ON CONFLICT (sublocation_id, day, source) DO UPDATE
SET timezone = EXCLUDED.timezone,
    rain_in = EXCLUDED.rain_in, rain_hours = EXCLUDED.rain_hours,
    max_wind_mph = EXCLUDED.max_wind_mph, max_gust_mph = EXCLUDED.max_gust_mph,
    min_temp_f = EXCLUDED.min_temp_f, max_temp_f = EXCLUDED.max_temp_f,
    lightning_alert_min = EXCLUDED.lightning_alert_min, lightning_caution_min = EXCLUDED.lightning_caution_min,
    samples = EXCLUDED.samples, expected_samples = EXCLUDED.expected_samples,
    rain_samples = EXCLUDED.rain_samples, rain_expected = EXCLUDED.rain_expected,
    alerts = EXCLUDED.alerts, computed_at = now()
WHERE EXCLUDED.samples >= d.samples;

-- ListSiteDays is the closed days of a location between two days, both
-- included.
-- name: ListSiteDays :many
SELECT sublocation_id, day, source, timezone,
       rain_in, rain_hours, max_wind_mph, max_gust_mph, min_temp_f, max_temp_f,
       lightning_alert_min, lightning_caution_min, samples, expected_samples,
       rain_samples, rain_expected, alerts, computed_at
FROM site_days
WHERE sublocation_id = sqlc.arg(location_id)
  AND day >= sqlc.arg(from_day)::date AND day <= sqlc.arg(to_day)::date
ORDER BY day, source;

-- GetAccountWeatherDayRules is an account's own rules for what counts as a
-- weather day; NULL when it uses the defaults. No row for no such account.
-- name: GetAccountWeatherDayRules :one
SELECT weather_day_rules FROM accounts WHERE account_id = $1;

-- SetAccountWeatherDayRules stores an account's rules; NULL returns it to
-- the defaults. Returns the rows changed (0 for no such account).
-- name: SetAccountWeatherDayRules :execrows
UPDATE accounts SET weather_day_rules = sqlc.narg(rules)::jsonb, updated_at = now() WHERE account_id = sqlc.arg(account_id);

-- Gap fill (DAN-577 step 5).

-- ListLocationPlacements is every stay of a camera at a location, open and
-- closed: the times the location was recorded for one of its cameras.
-- name: ListLocationPlacements :many
SELECT video_id, from_at, to_at
FROM camera_placements
WHERE sublocation_id = sqlc.arg(location_id)
ORDER BY from_at;

-- FirstSiteRecorded is when the recorder first stored anything for a
-- location at the time (a sample or a gap row; nothing filled in later).
-- name: FirstSiteRecorded :one
SELECT observed_at
FROM site_observations
WHERE sublocation_id = sqlc.arg(location_id) AND NOT backfilled
ORDER BY observed_at
LIMIT 1;

-- TryWeatherGapFillLock takes, without waiting, the lock of the weather gap
-- fill after boot, held until the transaction it runs in ends: two servers
-- starting together fill once.
-- name: TryWeatherGapFillLock :one
SELECT pg_try_advisory_xact_lock(hashtextextended('nc:weather-gap-fill', 0))::bool AS locked;

-- ListChangedSiteDays is the local days of the given locations (each with
-- its IANA timezone) that have something stored after their closed summary
-- was worked out, or no summary at all: a sample or gap row recorded after
-- the day's computed_at (a reading filled in later, a station's late
-- report), or an alert first seen after it that was in force that day. A
-- sample belongs to the time it ends at, so the midnight sample is the day
-- before's. Only rows observed (alerts last seen) after since are read: one
-- range on site_observations_time and one on site_alerts_seen per location.
-- latest is the newest such row: the day-close pass remembers it, so a day
-- it could not make different is not offered again with nothing new.
-- name: ListChangedSiteDays :many
WITH sites AS (
  SELECT (sqlc.arg(location_ids)::int[])[i] AS sublocation_id, (sqlc.arg(timezones)::text[])[i] AS tz
  FROM generate_subscripts(sqlc.arg(location_ids)::int[], 1) AS i
),
obs AS (
  SELECT o.sublocation_id, ((o.observed_at - interval '1 microsecond') AT TIME ZONE s.tz)::date AS day,
         max(o.recorded_at) AS latest
  FROM sites s
  JOIN site_observations o ON o.sublocation_id = s.sublocation_id
  WHERE o.observed_at > sqlc.arg(since)::timestamptz
  GROUP BY 1, 2
),
alerted AS (
  SELECT a.sublocation_id, g.day::date AS day, max(a.first_seen_at) AS latest
  FROM sites s
  JOIN site_alerts a ON a.sublocation_id = s.sublocation_id
  CROSS JOIN LATERAL generate_series(
    (LEAST(a.first_seen_at, COALESCE(a.onset, a.first_seen_at)) AT TIME ZONE s.tz)::date,
    (a.last_seen_at AT TIME ZONE s.tz)::date,
    interval '1 day') AS g(day)
  WHERE a.last_seen_at > sqlc.arg(since)::timestamptz
  GROUP BY 1, 2
),
changed AS (
  SELECT c.sublocation_id, c.day, max(c.latest) AS latest
  FROM (SELECT * FROM obs UNION ALL SELECT * FROM alerted) c
  GROUP BY 1, 2
)
SELECT c.sublocation_id::int AS sublocation_id, c.day::date AS day, c.latest::timestamptz AS latest
FROM changed c
WHERE c.latest > COALESCE((SELECT max(d.computed_at) FROM site_days d
                           WHERE d.sublocation_id = c.sublocation_id AND d.day = c.day), '-infinity'::timestamptz)
ORDER BY 1, 2;
