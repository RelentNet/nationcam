-- Cameras as /api/v1 serves them (DAN-584). One query backs the list, the
-- single read and both status reads, so they cannot disagree about which
-- cameras a caller sees or in what order.
--
-- Filters, each optional:
--   account_id  only that account's cameras (always set for a token and for a
--               member; left null only for NationCam staff reading one camera);
--   camera_id   only that camera;
--   picked_for  a restricted viewer's user id: only the cameras picked for
--               them. '' for everyone who sees the whole account.
-- Paging is by id: after_id is the last id of the previous page (0 to start).
-- name: ListCamerasV1 :many
SELECT v.video_id, v.title, v.slug, v.src, v.type, v.status, v.account_id,
       v.stream_id, v.review_note, v.about, v.created_at, v.updated_at,
       v.visibility,
       v.state_id, s.name AS state_name, s.slug AS state_slug,
       v.sublocation_id,
       COALESCE(sub.name, '') AS sublocation_name,
       COALESCE(sub.slug, '') AS sublocation_slug,
       COALESCE(sub.visibility, '') AS sublocation_visibility
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE (sqlc.narg(account_id)::int IS NULL OR v.account_id = sqlc.narg(account_id)::int)
  AND (sqlc.narg(camera_id)::int IS NULL OR v.video_id = sqlc.narg(camera_id)::int)
  AND v.video_id > sqlc.arg(after_id)::int
  AND (sqlc.arg(picked_for)::text = '' OR EXISTS (
        SELECT 1 FROM account_member_videos mv
        WHERE mv.account_id = v.account_id
          AND mv.user_id = sqlc.arg(picked_for)::text
          AND mv.video_id = v.video_id))
ORDER BY v.video_id
LIMIT sqlc.arg(row_limit)::int;
