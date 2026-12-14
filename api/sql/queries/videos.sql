-- Public visibility (DAN-39): a camera is public when its status is 'active'
-- or 'paused' (a paused camera renders a placeholder, DAN-40) AND its
-- sublocation, if any, is 'approved'. Every query below that feeds a public
-- endpoint — the lists (which also feed the sitemap and the search index),
-- the per-camera page, related cameras, the popular/newest sorts, and via
-- GetVideoBySlug the frames/snapshot/stream endpoints — applies the same
-- predicate, so pending, inactive and rejected rows never leak.
--
-- Private cameras (DAN-205): the predicate also requires v.visibility =
-- 'public' and, when the camera has a sublocation, sub.visibility = 'public'
-- (a private location hides every camera in it). Private cameras are reached
-- only through GetPlayableVideoSource behind the authenticated routes.

-- name: ListVideos :many
SELECT v.video_id, v.title, v.src, v.type, v.slug, v.state_id, v.sublocation_id,
       v.status, v.about, v.created_by, v.created_at, v.updated_at, v.projection,
       s.name AS state_name,
       COALESCE(sub.name, '') AS sublocation_name
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.status IN ('active', 'paused')
  AND v.visibility = 'public'
  AND (v.sublocation_id IS NULL OR (sub.status = 'approved' AND sub.visibility = 'public'))
ORDER BY v.title;

-- name: ListVideosByState :many
SELECT v.video_id, v.title, v.src, v.type, v.slug, v.state_id, v.sublocation_id,
       v.status, v.about, v.created_by, v.created_at, v.updated_at, v.projection,
       s.name AS state_name,
       COALESCE(sub.name, '') AS sublocation_name
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.state_id = $1
  AND v.status IN ('active', 'paused')
  AND v.visibility = 'public'
  AND (v.sublocation_id IS NULL OR (sub.status = 'approved' AND sub.visibility = 'public'))
ORDER BY v.title;

-- name: ListVideosBySublocation :many
SELECT v.video_id, v.title, v.src, v.type, v.slug, v.state_id, v.sublocation_id,
       v.status, v.about, v.created_by, v.created_at, v.updated_at, v.projection,
       s.name AS state_name,
       COALESCE(sub.name, '') AS sublocation_name
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.sublocation_id = $1
  AND v.status IN ('active', 'paused')
  AND v.visibility = 'public'
  AND sub.status = 'approved' AND sub.visibility = 'public'
ORDER BY v.title;

-- GetVideoByID backs the admin create/update responses, so it returns any
-- status and carries the ownership/review columns.
-- name: GetVideoByID :one
SELECT v.video_id, v.title, v.src, v.type, v.slug, v.state_id, v.sublocation_id,
       v.status, v.about, v.owner_id, v.stream_id, v.review_note,
       v.created_by, v.created_at, v.updated_at, v.projection,
       s.name AS state_name,
       COALESCE(sub.name, '') AS sublocation_name
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.video_id = $1;

-- GetVideoBySlug backs the public per-camera page at
-- /locations/{state_slug}/{sublocation_slug}/{slug}. Cameras with no sublocation
-- match on an empty sublocation_slug.
-- name: GetVideoBySlug :one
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
  AND s.slug = sqlc.arg(state_slug)
  AND COALESCE(sub.slug, '') = sqlc.arg(sublocation_slug)
  AND v.slug = sqlc.arg(slug);

-- ListRelatedVideos returns other cameras to show alongside a camera page:
-- same sublocation first, then the rest of the state.
-- name: ListRelatedVideos :many
SELECT v.video_id, v.title, v.src, v.type, v.slug, v.state_id, v.sublocation_id,
       v.status, v.about, v.created_by, v.created_at, v.updated_at,
       s.name AS state_name, s.slug AS state_slug,
       COALESCE(sub.name, '') AS sublocation_name,
       COALESCE(sub.slug, '') AS sublocation_slug
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.status IN ('active', 'paused')
  AND v.visibility = 'public'
  AND (v.sublocation_id IS NULL OR (sub.status = 'approved' AND sub.visibility = 'public'))
  AND v.video_id <> $1
  AND (v.sublocation_id = $2 OR v.state_id = $3)
ORDER BY (v.sublocation_id IS NOT DISTINCT FROM $2) DESC, v.title
LIMIT 6;

-- ListVideosByViews backs GET /videos?sort=views — the "Most watched" ranking,
-- ties broken by title so the order is stable.
-- name: ListVideosByViews :many
SELECT v.video_id, v.title, v.src, v.type, v.slug, v.state_id, v.sublocation_id,
       v.status, v.view_count, v.about, v.created_by, v.created_at, v.updated_at, v.projection,
       s.name AS state_name,
       COALESCE(sub.name, '') AS sublocation_name
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.status IN ('active', 'paused')
  AND v.visibility = 'public'
  AND (v.sublocation_id IS NULL OR (sub.status = 'approved' AND sub.visibility = 'public'))
ORDER BY v.view_count DESC, v.title;

-- ListVideosByCreated backs GET /videos?sort=newest — the "Newest" ranking,
-- ties broken by title so the order is stable.
-- name: ListVideosByCreated :many
SELECT v.video_id, v.title, v.src, v.type, v.slug, v.state_id, v.sublocation_id,
       v.status, v.view_count, v.about, v.created_by, v.created_at, v.updated_at, v.projection,
       s.name AS state_name,
       COALESCE(sub.name, '') AS sublocation_name
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.status IN ('active', 'paused')
  AND v.visibility = 'public'
  AND (v.sublocation_id IS NULL OR (sub.status = 'approved' AND sub.visibility = 'public'))
ORDER BY v.created_at DESC, v.title;

-- ListArchiveSources is the snapshot archive's source list: active cameras
-- only. Paused cameras are public (placeholder) but not capturing, and
-- pending/rejected ones must not be archived at all. Visibility is ignored on
-- purpose: private cameras keep being archived (DAN-205); their frames are
-- served only through the authenticated /private/videos routes.
--
-- account_id, capture_interval_minutes and the account's plan are what the
-- job needs to work out how often to photograph the camera (DAN-208): the
-- stored interval, or the plan's fastest when that is slower.
--
-- private and the billing columns are for plans.Resolve (DAN-627): a private
-- camera of an account whose service is off (frozen) is not photographed, and
-- a public one is photographed at the standard interval.
-- name: ListArchiveSources :many
SELECT v.video_id, v.src, v.projection, v.still_src,
       v.account_id, v.capture_interval_minutes, a.plan AS account_plan,
       (v.visibility = 'private' OR COALESCE(sub.visibility, 'public') = 'private')::bool AS private,
       COALESCE(a.billing_status, 'exempt')::text AS billing_status, a.grace_ends_at,
       a.service_override, a.service_override_until
FROM videos v
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
LEFT JOIN accounts a ON a.account_id = v.account_id
WHERE v.status = 'active'
  AND (v.sublocation_id IS NULL OR sub.status = 'approved')
ORDER BY v.video_id;

-- name: ListVideoSources :many
SELECT DISTINCT src FROM videos;

-- name: IncrementVideoViews :exec
UPDATE videos SET view_count = view_count + $2 WHERE video_id = $1;

-- name: CreateVideo :one
INSERT INTO videos (title, src, type, state_id, sublocation_id, status, about, created_by, still_src)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING video_id, title, src, type, slug, state_id, sublocation_id, status, about, created_by, created_at, updated_at;

-- name: UpdateVideo :exec
UPDATE videos SET title = $2, src = $3, type = $4, state_id = $5, sublocation_id = $6, status = $7, about = $8 WHERE video_id = $1;

-- name: DeleteVideo :exec
DELETE FROM videos WHERE video_id = $1;

-- ListVideosPaginated backs the admin dashboard, so it deliberately returns
-- every status — filtering here made deactivated cameras unreachable from the
-- dashboard with no way to reactivate them. Carries owner_id/stream_id/
-- review_note so the admin console can tell owner-submitted cameras apart,
-- and visibility/sublocation_visibility (DAN-205): this is the admin list of
-- every camera, private ones included.
-- name: ListVideosPaginated :many
SELECT v.video_id, v.title, v.src, v.type, v.slug, v.state_id, v.sublocation_id,
       v.status, v.about, v.owner_id, v.stream_id, v.review_note,
       v.created_by, v.created_at, v.updated_at, v.projection,
       s.name AS state_name,
       COALESCE(sub.name, '') AS sublocation_name,
       v.visibility,
       COALESCE(sub.visibility, '') AS sublocation_visibility,
       COUNT(*) OVER()::int AS total_count
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
ORDER BY v.title
LIMIT $1 OFFSET $2;

-- GetPublicVideoSource backs the HLS proxy (DAN-241): the stored (raw) src of
-- a camera that is publicly visible — same predicate as GetVideoBySlug — so a
-- pending, inactive, rejected or private camera never streams or posters
-- publicly. Returns no row otherwise.
-- name: GetPublicVideoSource :one
SELECT v.src, v.projection, v.still_src
FROM videos v
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.video_id = $1
  AND v.status IN ('active', 'paused')
  AND v.visibility = 'public'
  AND (v.sublocation_id IS NULL OR (sub.status = 'approved' AND sub.visibility = 'public'));

-- GetPlayableVideoSource backs the HLS proxy, the stream-token endpoint and
-- the authenticated private routes (DAN-205): the raw src of a camera that is
-- live (active/paused, sublocation approved) whatever its visibility, plus
-- whether it is private (its own visibility or its sublocation's). Callers
-- gate a private one on CanViewCamera / a private-scope signature, and on its
-- account's billing state (DAN-627): account_id and the billing columns are
-- what plans.Resolve reads to say whether private viewing is on.
-- name: GetPlayableVideoSource :one
SELECT v.src, v.projection, v.still_src,
       (v.visibility = 'private' OR COALESCE(sub.visibility, 'public') = 'private')::bool AS private,
       v.account_id,
       COALESCE(a.billing_status, 'exempt')::text AS billing_status, a.grace_ends_at,
       a.service_override, a.service_override_until
FROM videos v
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
LEFT JOIN accounts a ON a.account_id = v.account_id
WHERE v.video_id = $1
  AND v.status IN ('active', 'paused')
  AND (v.sublocation_id IS NULL OR sub.status = 'approved');

-- GetVideoArchiveOwner backs every archive read that starts from a camera id
-- (the public /snapshots file route, the public frame lists, the
-- authenticated private routes): whether the camera is private (its own
-- visibility or its location's; such a camera's frames 404 on the public
-- route), and the account it belongs to, which says where in the archive its
-- frames are (DAN-585). No row for an unknown id. The billing columns are what
-- plans.Resolve reads (DAN-627): a private camera's stills and frames are not
-- served to its members while its account's service is off.
-- name: GetVideoArchiveOwner :one
SELECT (v.visibility = 'private' OR COALESCE(sub.visibility, 'public') = 'private')::bool AS private,
       v.account_id,
       COALESCE(a.billing_status, 'exempt')::text AS billing_status, a.grace_ends_at,
       a.service_override, a.service_override_until
FROM videos v
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
LEFT JOIN accounts a ON a.account_id = v.account_id
WHERE v.video_id = $1;

-- SetVideoVisibility is the NationCam-admin visibility switch for a camera.
-- A camera that went live without a review (auto_approved, DAN-627) is made
-- public only with confirm_unreviewed, and that clears the flag: the switch
-- is its review. Without it the statement matches no row; the caller tells
-- "no such camera" from "not confirmed" with IsVideoUnreviewed.
-- name: SetVideoVisibility :execrows
UPDATE videos
SET visibility = sqlc.arg(visibility),
    auto_approved = auto_approved AND sqlc.arg(visibility)::text <> 'public'
WHERE video_id = sqlc.arg(video_id)
  AND (sqlc.arg(visibility)::text <> 'public' OR NOT auto_approved OR sqlc.arg(confirm_unreviewed)::bool);

-- name: IsVideoUnreviewed :one
SELECT auto_approved FROM videos WHERE video_id = $1;

-- SetVideoProjection is the NationCam-admin dewarp switch for a camera
-- (DAN-567). The handler stores dewarp's canonical JSON, or NULL to clear.
-- name: SetVideoProjection :execrows
UPDATE videos SET projection = $2 WHERE video_id = $1;

-- SetVideoStillSrc sets or clears ('') where a camera's still is read from.
-- Its own statement so UpdateVideo's callers that do not know the column
-- cannot clear it.
-- name: SetVideoStillSrc :execrows
UPDATE videos SET still_src = $2 WHERE video_id = $1;

-- ListCameraRetention is what the snapshot archive's retention pass needs to
-- know about every camera that belongs to an account, whatever its status:
-- the account's plan and override, and the camera's project end date (its
-- location's, else its account's). A camera with no account is not listed and
-- keeps the standard rule (DAN-586).
-- name: ListCameraRetention :many
SELECT v.video_id, a.account_id, a.plan, a.photo_retention,
       COALESCE(sub.project_end_date, a.project_end_date)::date AS project_end_date,
       a.billing_status, a.grace_ends_at, a.service_override, a.service_override_until
FROM videos v
JOIN accounts a ON a.account_id = v.account_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
ORDER BY v.video_id;

-- ListAccountRetention is the retention rule of every account, whether or not
-- it has a camera: the snapshot archive prunes each account's area
-- (accounts/{account_id}) by the account in the path, including directories
-- of cameras that have since been deleted (DAN-585). An account not listed
-- does not exist; its directory is kept whole.
-- The billing columns are read with the rule, in this one query (DAN-627):
-- a frozen account's photos are held whole, and if this read fails the pass
-- deletes nothing of any account's.
-- name: ListAccountRetention :many
SELECT a.account_id, a.plan, a.photo_retention, a.project_end_date,
       a.billing_status, a.grace_ends_at, a.service_override, a.service_override_until
FROM accounts a
ORDER BY a.account_id;

-- SetVideoCaptureInterval stores how often the archive photographs a camera
-- (1, 5 or 15 minutes; the CHECK refuses anything else). Whether the
-- camera's plan allows it is the API's gate, not this query's.
-- name: SetVideoCaptureInterval :execrows
UPDATE videos SET capture_interval_minutes = $2, updated_at = now() WHERE video_id = $1;
