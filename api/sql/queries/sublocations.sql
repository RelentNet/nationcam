-- Public visibility (DAN-39): ListSublocationsByState and GetSublocationBySlug
-- feed the public endpoints (the state page, the sitemap, and — via the slug
-- lookup — weather/conditions/lightning), so both return approved rows only;
-- a pending or rejected sublocation's slug 404s publicly. GetSublocationByID
-- and the paginated admin list return every status and carry the
-- ownership/review columns. Video counts and first_src count active cameras
-- only, so a paused camera still lists but does not count as live.
--
-- Private (DAN-205): the two public queries also require sub.visibility =
-- 'public' (a private location's slug 404s, which takes weather/conditions/
-- lightning/alerts with it), and their first_src/video_count skip private
-- cameras. The admin queries see every visibility.

-- name: ListSublocationsByState :many
SELECT sub.sublocation_id, sub.name, sub.description, sub.state_id, sub.slug,
       sub.hero_url, sub.hero_kind, sub.logo_url, sub.sponsor_url, sub.sponsor_link, sub.title_url, sub.tourism_name, sub.tourism_url, sub.about,
       sub.lat, sub.lng, sub.host_name, sub.host_url, sub.host_since, sub.address,
       sub.noaa_station_id, sub.usgs_site_id,
       sub.created_at, sub.updated_at,
       s.name AS state_name,
       s.tourism_name AS state_tourism_name, s.tourism_url AS state_tourism_url,
       COALESCE((SELECT v2.src FROM videos v2
                 WHERE v2.sublocation_id = sub.sublocation_id AND v2.status = 'active'
                   AND v2.visibility = 'public'
                 ORDER BY v2.video_id LIMIT 1), '')::text AS first_src,
       COUNT(v.video_id)::int AS video_count
FROM sublocations sub
JOIN states s ON s.state_id = sub.state_id
LEFT JOIN videos v ON v.sublocation_id = sub.sublocation_id AND v.status = 'active' AND v.visibility = 'public'
WHERE sub.state_id = $1 AND sub.status = 'approved' AND sub.visibility = 'public'
GROUP BY sub.sublocation_id, s.name, s.tourism_name, s.tourism_url
ORDER BY sub.name;

-- name: GetSublocationBySlug :one
SELECT sub.sublocation_id, sub.name, sub.description, sub.state_id, sub.slug,
       sub.hero_url, sub.hero_kind, sub.logo_url, sub.sponsor_url, sub.sponsor_link, sub.title_url, sub.tourism_name, sub.tourism_url, sub.about,
       sub.lat, sub.lng, sub.host_name, sub.host_url, sub.host_since, sub.address,
       sub.noaa_station_id, sub.usgs_site_id,
       sub.created_at, sub.updated_at,
       s.name AS state_name,
       s.tourism_name AS state_tourism_name, s.tourism_url AS state_tourism_url,
       COALESCE((SELECT v2.src FROM videos v2
                 WHERE v2.sublocation_id = sub.sublocation_id AND v2.status = 'active'
                   AND v2.visibility = 'public'
                 ORDER BY v2.video_id LIMIT 1), '')::text AS first_src,
       COUNT(v.video_id)::int AS video_count
FROM sublocations sub
JOIN states s ON s.state_id = sub.state_id
LEFT JOIN videos v ON v.sublocation_id = sub.sublocation_id AND v.status = 'active' AND v.visibility = 'public'
WHERE sub.slug = $1 AND sub.status = 'approved' AND sub.visibility = 'public'
GROUP BY sub.sublocation_id, s.name, s.tourism_name, s.tourism_url;

-- name: GetSublocationByID :one
SELECT sub.sublocation_id, sub.name, sub.description, sub.state_id, sub.slug,
       sub.hero_url, sub.hero_kind, sub.logo_url, sub.sponsor_url, sub.sponsor_link, sub.title_url, sub.tourism_name, sub.tourism_url, sub.about,
       sub.lat, sub.lng, sub.host_name, sub.host_url, sub.host_since, sub.address,
       sub.noaa_station_id, sub.usgs_site_id,
       sub.status, sub.owner_id, sub.review_note,
       sub.created_at, sub.updated_at,
       s.name AS state_name,
       s.tourism_name AS state_tourism_name, s.tourism_url AS state_tourism_url,
       COALESCE((SELECT v2.src FROM videos v2
                 WHERE v2.sublocation_id = sub.sublocation_id AND v2.status = 'active'
                 ORDER BY v2.video_id LIMIT 1), '')::text AS first_src,
       COUNT(v.video_id)::int AS video_count
FROM sublocations sub
JOIN states s ON s.state_id = sub.state_id
LEFT JOIN videos v ON v.sublocation_id = sub.sublocation_id AND v.status = 'active'
WHERE sub.sublocation_id = $1
GROUP BY sub.sublocation_id, s.name, s.tourism_name, s.tourism_url;

-- name: CreateSublocation :one
INSERT INTO sublocations (name, description, state_id, hero_url, hero_kind, logo_url, sponsor_url, sponsor_link, about,
                          lat, lng, host_name, host_url, host_since, address, title_url, tourism_name, tourism_url,
                          noaa_station_id, usgs_site_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
RETURNING sublocation_id, name, description, state_id, slug,
          hero_url, hero_kind, logo_url, sponsor_url, sponsor_link, title_url, tourism_name, tourism_url, about,
          lat, lng, host_name, host_url, host_since, address,
          noaa_station_id, usgs_site_id,
          created_at, updated_at;

-- name: UpdateSublocation :exec
UPDATE sublocations SET name = $2, description = $3, state_id = $4,
       hero_url = $5, hero_kind = $6, logo_url = $7, sponsor_url = $8, sponsor_link = $9,
       about = $10,
       lat = $11, lng = $12, host_name = $13, host_url = $14, host_since = $15, address = $16,
       title_url = $17, tourism_name = $18, tourism_url = $19,
       noaa_station_id = $20, usgs_site_id = $21
WHERE sublocation_id = $1;

-- name: DeleteSublocation :exec
DELETE FROM sublocations WHERE sublocation_id = $1;

-- name: ListSublocationsPaginated :many
SELECT sub.sublocation_id, sub.name, sub.description, sub.state_id, sub.slug,
       sub.hero_url, sub.hero_kind, sub.logo_url, sub.sponsor_url, sub.sponsor_link, sub.title_url, sub.tourism_name, sub.tourism_url, sub.about,
       sub.lat, sub.lng, sub.host_name, sub.host_url, sub.host_since, sub.address,
       sub.noaa_station_id, sub.usgs_site_id,
       sub.status, sub.owner_id, sub.review_note,
       sub.created_at, sub.updated_at,
       s.name AS state_name,
       s.tourism_name AS state_tourism_name, s.tourism_url AS state_tourism_url,
       COALESCE((SELECT v2.src FROM videos v2
                 WHERE v2.sublocation_id = sub.sublocation_id AND v2.status = 'active'
                 ORDER BY v2.video_id LIMIT 1), '')::text AS first_src,
       COUNT(v.video_id)::int AS video_count,
       sub.visibility,
       COUNT(*) OVER()::int AS total_count
FROM sublocations sub
JOIN states s ON s.state_id = sub.state_id
LEFT JOIN videos v ON v.sublocation_id = sub.sublocation_id AND v.status = 'active'
GROUP BY sub.sublocation_id, s.name, s.tourism_name, s.tourism_url
ORDER BY sub.name
LIMIT $1 OFFSET $2;

-- ListLicensedHostURLs feeds the HLS proxy's licensed-embed-host allow-list
-- (DAN-241): the host_url of every approved sublocation that has one.
-- name: ListLicensedHostURLs :many
-- A location approved without a review (auto_approved, DAN-627) licenses
-- nobody: its host_url was written by the customer and seen by no one, and a
-- licensed host may play every public camera.
SELECT host_url FROM sublocations WHERE status = 'approved' AND host_url <> '' AND NOT auto_approved;

-- SetSublocationVisibility is the NationCam-admin visibility switch for a
-- location; a private location hides every camera in it (DAN-205).
-- An auto_approved location is made public only with confirm_unreviewed, as
-- SetVideoVisibility. Its cameras keep their own setting: one that skipped
-- review is private itself and needs its own switch.
-- name: SetSublocationVisibility :execrows
UPDATE sublocations
SET visibility = sqlc.arg(visibility),
    auto_approved = auto_approved AND sqlc.arg(visibility)::text <> 'public'
WHERE sublocation_id = sqlc.arg(sublocation_id)
  AND (sqlc.arg(visibility)::text <> 'public' OR NOT auto_approved OR sqlc.arg(confirm_unreviewed)::bool);

-- name: IsSublocationUnreviewed :one
SELECT auto_approved FROM sublocations WHERE sublocation_id = $1;
