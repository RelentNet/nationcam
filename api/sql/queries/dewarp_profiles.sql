-- Dewarp profiles: the camera models a videos.projection names by slug. See
-- "Camera projection (dewarp)" in AGENTS.md.

-- name: ListDewarpProfiles :many
SELECT * FROM dewarp_profiles ORDER BY slug;

-- name: CreateDewarpProfile :one
-- A slug that already exists inserts nothing (pgx.ErrNoRows): the handler
-- answers 409 rather than overwrite a profile cameras may be using.
INSERT INTO dewarp_profiles
  (slug, label, sensors, panel_aspect, spacing, focal, k1, k2, sensor_pitch, center_y, blend, hfov, vfov, vshift)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (slug) DO NOTHING
RETURNING *;

-- name: UpdateDewarpProfile :one
-- The slug is the key cameras store, so it is never changed.
UPDATE dewarp_profiles
SET label = $2, sensors = $3, panel_aspect = $4, spacing = $5, focal = $6,
    k1 = $7, k2 = $8, sensor_pitch = $9, center_y = $10, blend = $11,
    hfov = $12, vfov = $13, vshift = $14
WHERE slug = $1
RETURNING *;

-- name: DeleteDewarpProfile :execrows
-- Deletes the profile only while no camera's projection names it, in one
-- statement so a camera cannot be pointed at it between a check and the
-- delete. 0 rows = not stored, or still in use (CountVideosUsingDewarpProfile
-- tells which).
DELETE FROM dewarp_profiles p
WHERE p.slug = $1
  AND NOT EXISTS (SELECT 1 FROM videos v WHERE v.projection->>'profile' = p.slug);

-- name: CountVideosUsingDewarpProfile :one
-- Cameras of any status or visibility whose projection names the profile.
SELECT count(*) FROM videos v WHERE v.projection->>'profile' = sqlc.arg('slug')::text;

-- name: CountVideosByDewarpProfile :many
-- How many cameras use each profile, for the admin list.
SELECT (v.projection->>'profile')::text AS slug, count(*) AS cameras
FROM videos v
WHERE v.projection->>'profile' IS NOT NULL
GROUP BY 1
ORDER BY 1;
