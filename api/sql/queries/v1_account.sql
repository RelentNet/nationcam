-- Locations as /api/v1 serves them (DAN-584); the same pattern as
-- ListCamerasV1. Filters, each optional:
--   account_id   only that account's locations;
--   location_id  only that location;
--   picked_for   a restricted viewer's user id: only locations holding a
--                camera picked for them. '' for everyone who sees the whole
--                account.
--   status       only locations in that status (the staff lists and the
--                review queue).
-- Paging is by id: after_id is the last id of the previous page (0 to start).
-- The branding, about and weather-station columns are for the staff operations.
-- camera_count counts every camera at the location, any status.
-- name: ListLocationsV1 :many
SELECT sub.sublocation_id, sub.name, sub.slug, sub.description, sub.status,
       sub.account_id, sub.review_note, sub.visibility, sub.address,
       sub.lat, sub.lng, sub.host_name, sub.host_url, sub.host_since,
       sub.created_at, sub.updated_at,
       sub.state_id, s.name AS state_name, s.slug AS state_slug,
       (SELECT COUNT(*) FROM videos v WHERE v.sublocation_id = sub.sublocation_id)::int AS camera_count,
       sub.owner_id, sub.about,
       sub.hero_url, sub.hero_kind, sub.logo_url, sub.sponsor_url, sub.sponsor_link,
       sub.title_url, sub.tourism_name, sub.tourism_url,
       COALESCE(sub.noaa_station_id, '') AS noaa_station_id,
       COALESCE(sub.usgs_site_id, '') AS usgs_site_id,
       sub.project_end_date, sub.auto_approved, sub.review_reason
FROM sublocations sub
JOIN states s ON s.state_id = sub.state_id
WHERE (sqlc.narg(account_id)::int IS NULL OR sub.account_id = sqlc.narg(account_id)::int)
  AND (sqlc.narg(location_id)::int IS NULL OR sub.sublocation_id = sqlc.narg(location_id)::int)
  AND (sqlc.narg(status)::text IS NULL OR sub.status = sqlc.narg(status)::text)
  AND sub.sublocation_id > sqlc.arg(after_id)::int
  AND (sqlc.arg(picked_for)::text = '' OR EXISTS (
        SELECT 1 FROM account_member_videos mv
        JOIN videos pv ON pv.video_id = mv.video_id
        WHERE mv.account_id = sub.account_id
          AND mv.user_id = sqlc.arg(picked_for)::text
          AND pv.sublocation_id = sub.sublocation_id))
ORDER BY sub.sublocation_id
LIMIT sqlc.arg(row_limit)::int;

-- The states a location can be in, for /api/v1: just what a caller needs to
-- pick one.
-- name: ListStatesV1 :many
SELECT state_id, name, slug FROM states ORDER BY name;

-- One account with its counts, for /api/v1 (a token's own account, or any
-- account for staff).
-- name: GetAccountV1 :one
SELECT a.account_id, a.name, (a.personal_owner_id IS NOT NULL)::bool AS personal,
       (SELECT COUNT(*) FROM sublocations s WHERE s.account_id = a.account_id)::int AS sublocation_count,
       (SELECT COUNT(*) FROM videos v WHERE v.account_id = a.account_id)::int AS video_count
FROM accounts a
WHERE a.account_id = $1;
