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

-- CanViewACameraAt says whether a caller may view at least one camera that
-- stands at a location now: a token of the camera's account, or a member of
-- it (an admin, a viewer of all cameras, or a restricted viewer the camera
-- was picked for). The same rule as oneCamera, asked of every camera at the
-- location at once. It is what lets a caller read the site conditions of a
-- public location that is not their account's (DAN-588); it grants nothing
-- else. token_account is NULL for a signed-in caller, user_id '' for a token.
-- name: CanViewACameraAt :one
SELECT EXISTS (
  SELECT 1 FROM videos v
  WHERE v.sublocation_id = sqlc.arg(location_id)::int
    AND v.account_id IS NOT NULL
    AND (v.account_id = sqlc.narg(token_account)::int
         OR (sqlc.arg(user_id)::text <> '' AND EXISTS (
               SELECT 1 FROM account_members m
               WHERE m.account_id = v.account_id
                 AND m.user_id = sqlc.arg(user_id)::text
                 AND (m.role = 'admin' OR m.all_cameras OR EXISTS (
                        SELECT 1 FROM account_member_videos mv
                        WHERE mv.account_id = v.account_id
                          AND mv.user_id = m.user_id
                          AND mv.video_id = v.video_id)))))
)::bool AS can_view;

-- ViewableCameraAccountAt is the account through which a signed-in caller
-- may view a camera standing at a location now, by the same rule as
-- CanViewACameraAt (the lowest account id when several do): the account
-- whose weather-day rules that caller's days at the location are judged by
-- when the location is not their account's own. 0 when there is none.
-- name: ViewableCameraAccountAt :one
SELECT COALESCE(min(v.account_id), 0)::int AS account_id
FROM videos v
JOIN account_members m ON m.account_id = v.account_id AND m.user_id = sqlc.arg(user_id)::text
WHERE v.sublocation_id = sqlc.arg(location_id)::int
  AND (m.role = 'admin' OR m.all_cameras OR EXISTS (
         SELECT 1 FROM account_member_videos mv
         WHERE mv.account_id = v.account_id AND mv.user_id = m.user_id AND mv.video_id = v.video_id));
