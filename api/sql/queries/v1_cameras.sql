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
--   status      only cameras in that status (the staff lists and the review
--               queue).
--   unreviewed  true: only cameras that went live without a review
--               (auto_approved, DAN-627), for staff's "new private cameras".
-- Paging is by id: after_id is the last id of the previous page (0 to start).
-- sublocation_status, owner_id and projection are for the staff operations.
-- capture_interval_minutes is what is stored; with account_plan it gives the
-- interval the camera is really photographed at (plans.EffectiveCaptureMinutes).
-- The four billing columns are what plans.Resolve reads (DAN-627): whether the
-- account's private cameras can be watched, and what its plan is worth now.
-- name: ListCamerasV1 :many
SELECT v.video_id, v.title, v.slug, v.src, v.type, v.status, v.account_id,
       v.stream_id, v.review_note, v.about, v.created_at, v.updated_at,
       v.visibility,
       v.state_id, s.name AS state_name, s.slug AS state_slug,
       v.sublocation_id,
       COALESCE(sub.name, '') AS sublocation_name,
       COALESCE(sub.slug, '') AS sublocation_slug,
       COALESCE(sub.visibility, '') AS sublocation_visibility,
       COALESCE(sub.status, '') AS sublocation_status,
       v.owner_id, v.projection, v.still_src,
       v.capture_interval_minutes, a.plan AS account_plan,
       COALESCE(a.billing_status, 'exempt')::text AS billing_status, a.grace_ends_at,
       a.service_override, a.service_override_until,
       v.auto_approved, v.source_key, v.review_reason
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
LEFT JOIN accounts a ON a.account_id = v.account_id
WHERE (sqlc.narg(account_id)::int IS NULL OR v.account_id = sqlc.narg(account_id)::int)
  AND (sqlc.narg(camera_id)::int IS NULL OR v.video_id = sqlc.narg(camera_id)::int)
  AND (sqlc.narg(status)::text IS NULL OR v.status = sqlc.narg(status)::text)
  AND (NOT sqlc.arg(unreviewed)::bool OR v.auto_approved)
  AND v.video_id > sqlc.arg(after_id)::int
  AND (sqlc.arg(picked_for)::text = '' OR EXISTS (
        SELECT 1 FROM account_member_videos mv
        WHERE mv.account_id = v.account_id
          AND mv.user_id = sqlc.arg(picked_for)::text
          AND mv.video_id = v.video_id))
ORDER BY v.video_id
LIMIT sqlc.arg(row_limit)::int;
