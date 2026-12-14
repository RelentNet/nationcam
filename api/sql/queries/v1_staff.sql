-- Queries only the /api/v1 staff operations use (DAN-584).

-- Every account, for NationCam staff, by id so a page never shifts.
--   account_id  only that account (to read one back after a change).
-- name: ListAccountsStaffV1 :many
SELECT a.account_id, a.name, a.personal_owner_id, a.api_access,
       a.created_by, a.created_at, a.updated_at,
       a.plan, a.photo_retention, a.project_end_date,
       a.billing_status, a.billing_source, a.camera_seats, a.paid_through,
       a.grace_ends_at, a.hold_ends_at, a.service_override, a.service_override_until,
       (SELECT COUNT(*) FROM account_members m WHERE m.account_id = a.account_id)::int AS member_count,
       (SELECT COUNT(*) FROM sublocations sub WHERE sub.account_id = a.account_id)::int AS sublocation_count,
       (SELECT COUNT(*) FROM videos v WHERE v.account_id = a.account_id)::int AS video_count,
       -- Seats (DAN-627): the cameras that count against camera_seats, and
       -- since when the account has had more of them than it pays for.
       account_seat_cameras(a.account_id)::int AS seat_cameras, a.over_seats_since, a.always_review
FROM accounts a
WHERE (sqlc.narg(account_id)::int IS NULL OR a.account_id = sqlc.narg(account_id)::int)
  AND a.account_id > sqlc.arg(after_id)::int
ORDER BY a.account_id
LIMIT sqlc.arg(row_limit)::int;

-- Every state with what staff edit, by name. The counts are of every
-- location and camera, whatever its status or visibility.
--   state_id  only that state.
-- name: ListStatesStaffV1 :many
SELECT s.state_id, s.name, s.slug, s.description, s.about, s.upcoming,
       s.hero_url, s.hero_kind, s.logo_url, s.sponsor_url, s.sponsor_link,
       s.title_url, s.tourism_name, s.tourism_url,
       s.created_at, s.updated_at,
       (SELECT COUNT(*) FROM sublocations sub WHERE sub.state_id = s.state_id)::int AS location_count,
       (SELECT COUNT(*) FROM videos v WHERE v.state_id = s.state_id)::int AS camera_count
FROM states s
WHERE (sqlc.narg(state_id)::int IS NULL OR s.state_id = sqlc.narg(state_id)::int)
ORDER BY s.name, s.state_id;

-- name: DeleteStateByID :execrows
DELETE FROM states WHERE state_id = $1;
