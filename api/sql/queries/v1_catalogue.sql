-- The public catalogue as /api/v1 serves it (DAN-584): /catalogue/... What is
-- public is decided by the same predicate as the unversioned public queries
-- in videos.sql and sublocations.sql (DAN-39, DAN-205): a camera is public
-- when its status is 'active' or 'paused', its visibility is 'public', and
-- its location, if any, is 'approved' and 'public'; a location is public when
-- it is 'approved' and 'public'. Change the rule there and here together;
-- sql/v1_catalogue_test.go holds these two to those queries.

-- ListPublicCamerasV1 backs GET /catalogue/cameras: the public cameras, with
-- the filters and orders GET /videos has (by state, by location, by name,
-- most watched, newest) in one query, so every order pages the same way.
-- The column list is GetVideoBySlug's on purpose: the two rows are the same
-- Go shape, so the list and the single read build one camera.
--   sort  'popular' (most watched), 'newest', anything else by name.
-- name: ListPublicCamerasV1 :many
SELECT v.video_id, v.title, v.src, v.type, v.slug, v.state_id, v.sublocation_id,
       v.status, v.view_count, v.about, v.created_by, v.created_at, v.updated_at, v.projection, v.still_src,
       s.name AS state_name, s.slug AS state_slug,
       COALESCE(sub.name, '') AS sublocation_name,
       COALESCE(sub.slug, '') AS sublocation_slug
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.status IN ('active', 'paused')
  AND v.visibility = 'public'
  AND (v.sublocation_id IS NULL OR (sub.status = 'approved' AND sub.visibility = 'public'))
  AND (sqlc.narg(state_id)::int IS NULL OR v.state_id = sqlc.narg(state_id)::int)
  AND (sqlc.narg(location_id)::int IS NULL OR v.sublocation_id = sqlc.narg(location_id)::int)
ORDER BY CASE WHEN sqlc.arg(sort)::text = 'popular' THEN v.view_count END DESC NULLS LAST,
         CASE WHEN sqlc.arg(sort)::text = 'newest' THEN v.created_at END DESC NULLS LAST,
         v.title, v.video_id
LIMIT sqlc.arg(row_limit)::int OFFSET sqlc.arg(row_offset)::int;

-- ListPublicLocationsV1 backs GET /catalogue/states/{slug}/locations and
-- GET /catalogue/locations/{slug}: ListSublocationsByState and
-- GetSublocationBySlug in one query, by name. Beside first_src it carries
-- first_camera_id, the id of that same first live public camera (0 when
-- there is none): v1 never returns first_src, a streaming-server address,
-- and builds the poster address from the id instead. camera_count counts
-- live ('active') public cameras, as video_count does there.
-- name: ListPublicLocationsV1 :many
SELECT sub.sublocation_id, sub.name, sub.description, sub.state_id, sub.slug,
       sub.hero_url, sub.hero_kind, sub.logo_url, sub.sponsor_url, sub.sponsor_link, sub.title_url, sub.tourism_name, sub.tourism_url, sub.about,
       sub.lat, sub.lng, sub.host_name, sub.host_url, sub.host_since, sub.address,
       sub.created_at, sub.updated_at,
       s.name AS state_name, s.slug AS state_slug,
       s.tourism_name AS state_tourism_name, s.tourism_url AS state_tourism_url,
       COALESCE((SELECT v2.video_id FROM videos v2
                 WHERE v2.sublocation_id = sub.sublocation_id AND v2.status = 'active'
                   AND v2.visibility = 'public'
                 ORDER BY v2.video_id LIMIT 1), 0)::int AS first_camera_id,
       COALESCE((SELECT v2.src FROM videos v2
                 WHERE v2.sublocation_id = sub.sublocation_id AND v2.status = 'active'
                   AND v2.visibility = 'public'
                 ORDER BY v2.video_id LIMIT 1), '')::text AS first_src,
       COALESCE((SELECT v2.still_src FROM videos v2
                 WHERE v2.sublocation_id = sub.sublocation_id AND v2.status = 'active'
                   AND v2.visibility = 'public'
                 ORDER BY v2.video_id LIMIT 1), '')::text AS first_still_src,
       COUNT(v.video_id)::int AS camera_count
FROM sublocations sub
JOIN states s ON s.state_id = sub.state_id
LEFT JOIN videos v ON v.sublocation_id = sub.sublocation_id AND v.status = 'active' AND v.visibility = 'public'
WHERE sub.status = 'approved' AND sub.visibility = 'public'
  AND (sqlc.narg(state_id)::int IS NULL OR sub.state_id = sqlc.narg(state_id)::int)
  AND (sqlc.narg(slug)::text IS NULL OR sub.slug = sqlc.narg(slug)::text)
GROUP BY sub.sublocation_id, s.name, s.slug, s.tourism_name, s.tourism_url
ORDER BY sub.name, sub.sublocation_id;
