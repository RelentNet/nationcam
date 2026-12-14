-- Accounts, members and invites (DAN-381). Nothing here is Redis-cached.

-- name: GetAccount :one
SELECT account_id, name, personal_owner_id, created_by, created_at, updated_at, api_access
FROM accounts WHERE account_id = $1;

-- LockAccount serialises membership changes on one account inside a
-- transaction, so two concurrent demotions cannot both pass the
-- last-admin check.
-- name: LockAccount :one
SELECT account_id FROM accounts WHERE account_id = $1 FOR UPDATE;

-- name: ListAccounts :many
SELECT a.account_id, a.name, a.personal_owner_id, a.created_by, a.created_at, a.updated_at,
       (SELECT COUNT(*) FROM account_members m WHERE m.account_id = a.account_id)::int AS member_count,
       (SELECT COUNT(*) FROM sublocations sub WHERE sub.account_id = a.account_id)::int AS sublocation_count,
       (SELECT COUNT(*) FROM videos v WHERE v.account_id = a.account_id)::int AS video_count
FROM accounts a
ORDER BY a.name, a.account_id;

-- name: CreateAccount :one
INSERT INTO accounts (name, created_by) VALUES ($1, $2)
RETURNING account_id;

-- CreateCompanyAccount is an account a customer makes for themselves
-- (DAN-627): 'unpaid' when self-serve payment is on, 'exempt' otherwise.
-- name: CreateCompanyAccount :one
INSERT INTO accounts (name, created_by, billing_status)
VALUES (sqlc.arg(name), sqlc.arg(created_by), sqlc.arg(billing_status))
RETURNING account_id;

-- CountAccountsCreatedBy backs the per-person limits on making company
-- accounts: how many this person made that still stand idle (never paid for:
-- unpaid, or exempt with no plan), and how many they made since `since`.
-- Counts rows that exist, so a deleted account frees a slot.
-- name: CountAccountsCreatedBy :one
SELECT COUNT(*) FILTER (WHERE billing_status = 'unpaid'
                           OR (billing_status = 'exempt' AND plan IS NULL))::int AS idle,
       COUNT(*) FILTER (WHERE created_at > sqlc.arg(since)::timestamptz)::int AS recent
FROM accounts
WHERE created_by = sqlc.arg(created_by)::text AND personal_owner_id IS NULL;

-- LockUser makes one person's account-making one at a time: a transaction
-- that holds it is the only one counting and inserting for that person, so
-- parallel calls cannot all pass the limit. Released when the transaction
-- ends.
-- name: LockUser :exec
SELECT pg_advisory_xact_lock(hashtextextended('nc:user:' || sqlc.arg(user_id)::text, 0));

-- name: CountPendingInvites :one
SELECT COUNT(*)::int FROM account_invites
WHERE account_id = $1 AND accepted_at IS NULL AND expires_at > now();

-- name: RenameAccount :execrows
UPDATE accounts SET name = $2 WHERE account_id = $1;

-- name: CountAccountSublocations :one
SELECT COUNT(*)::int FROM sublocations WHERE account_id = sqlc.arg(account_id)::int;

-- DeleteAccount removes the account row; its members, their camera picks
-- and its invites go with it (ON DELETE CASCADE). The handler refuses while
-- the account still owns a location or camera, under LockAccount: a new row
-- pointing at the account needs a key-share lock on it, so none can slip in
-- between the count and the delete and be left with account_id NULL.
-- name: DeleteAccount :execrows
DELETE FROM accounts WHERE account_id = $1;

-- name: GetPersonalAccountID :one
SELECT account_id FROM accounts WHERE personal_owner_id = sqlc.arg(user_id)::text;

-- CreatePersonalAccount matches no row (pgx.ErrNoRows) when a concurrent
-- request created it first; the caller then reads it with GetPersonalAccountID.
-- name: CreatePersonalAccount :one
INSERT INTO accounts (name, personal_owner_id, created_by)
VALUES ('Personal account', sqlc.arg(user_id)::text, sqlc.arg(user_id)::text)
ON CONFLICT (personal_owner_id) DO NOTHING
RETURNING account_id;

-- ListMyAccounts is every account the user is a member of, with their role.
-- name: ListMyAccounts :many
SELECT a.account_id, a.name, (a.personal_owner_id IS NOT NULL AND a.personal_owner_id = m.user_id)::bool AS personal,
       m.role, m.all_cameras,
       (SELECT COUNT(*) FROM sublocations sub WHERE sub.account_id = a.account_id)::int AS sublocation_count,
       (SELECT COUNT(*) FROM videos v WHERE v.account_id = a.account_id)::int AS video_count
FROM account_members m
JOIN accounts a ON a.account_id = m.account_id
WHERE m.user_id = $1
ORDER BY personal DESC, a.name, a.account_id;

-- name: GetAccountMember :one
SELECT account_id, user_id, role, all_cameras, created_at, updated_at
FROM account_members WHERE account_id = $1 AND user_id = $2;

-- name: ListAccountMembers :many
SELECT m.account_id, m.user_id, m.role, m.all_cameras, m.created_at, m.updated_at,
       COALESCE((SELECT array_agg(mv.video_id ORDER BY mv.video_id) FROM account_member_videos mv
                 WHERE mv.account_id = m.account_id AND mv.user_id = m.user_id), '{}')::int[] AS video_ids
FROM account_members m
WHERE m.account_id = $1
ORDER BY m.created_at, m.user_id;

-- name: CountAccountAdmins :one
SELECT COUNT(*)::int FROM account_members WHERE account_id = $1 AND role = 'admin';

-- name: AddAccountMember :exec
INSERT INTO account_members (account_id, user_id, role, all_cameras)
VALUES ($1, $2, $3, $4);

-- name: UpdateAccountMember :exec
UPDATE account_members SET role = $3, all_cameras = $4
WHERE account_id = $1 AND user_id = $2;

-- name: DeleteAccountMember :exec
DELETE FROM account_members WHERE account_id = $1 AND user_id = $2;

-- name: ClearMemberVideos :exec
DELETE FROM account_member_videos WHERE account_id = $1 AND user_id = $2;

-- AddMemberVideos picks cameras for a restricted viewer. Only cameras that
-- belong to the account are inserted, so a stale id on an old invite (a
-- camera deleted or moved since) is silently dropped.
-- name: AddMemberVideos :exec
INSERT INTO account_member_videos (account_id, user_id, video_id)
SELECT sqlc.arg(account_id)::int, sqlc.arg(user_id)::text, v.video_id
FROM videos v
WHERE v.account_id = sqlc.arg(account_id)::int AND v.video_id = ANY(sqlc.arg(video_ids)::int[])
ON CONFLICT DO NOTHING;

-- name: CountAccountVideosIn :one
SELECT COUNT(*)::int FROM videos
WHERE account_id = sqlc.arg(account_id)::int AND video_id = ANY(sqlc.arg(video_ids)::int[]);

-- GetMemberVideoAccess backs CanViewCamera: the user's membership in the
-- account that owns the camera, and whether the camera is one of their
-- picks. No row = not a member (or the camera has no account).
-- name: GetMemberVideoAccess :one
SELECT m.role, m.all_cameras,
       EXISTS (SELECT 1 FROM account_member_videos mv
               WHERE mv.account_id = m.account_id AND mv.user_id = m.user_id AND mv.video_id = v.video_id)::bool AS picked
FROM videos v
JOIN account_members m ON m.account_id = v.account_id
WHERE v.video_id = $1 AND m.user_id = $2;

-- name: CreateInvite :one
INSERT INTO account_invites (account_id, token_hash, role, all_cameras, video_ids, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING invite_id;

-- name: GetInviteByHash :one
SELECT invite_id, account_id, token_hash, role, all_cameras, video_ids, created_by,
       expires_at, accepted_by, accepted_at, created_at
FROM account_invites WHERE token_hash = $1;

-- MarkInviteAccepted is the single-use guard: it only matches an invite that
-- has not been accepted yet, so of two concurrent accepts exactly one gets a
-- row count of 1.
-- name: MarkInviteAccepted :execrows
UPDATE account_invites SET accepted_by = sqlc.arg(accepted_by)::text, accepted_at = now()
WHERE invite_id = sqlc.arg(invite_id) AND accepted_at IS NULL;

-- name: AssignVideoAccount :exec
UPDATE videos SET account_id = $2 WHERE video_id = $1;

-- AssignSublocationAccount moves a location; the handler moves its cameras
-- with AssignSublocationVideosAccount in the same transaction.
-- name: AssignSublocationAccount :exec
UPDATE sublocations SET account_id = $2 WHERE sublocation_id = $1;

-- name: AssignSublocationVideosAccount :exec
UPDATE videos SET account_id = $2 WHERE sublocation_id = $1;

-- ListSublocationVideoOwners is every camera of a location with the account
-- it belongs to. A location move reads it first, so each camera's archived
-- frames can follow it from the old account's area to the new one (DAN-585).
-- name: ListSublocationVideoOwners :many
SELECT video_id, account_id FROM videos WHERE sublocation_id = $1 ORDER BY video_id;

-- DropStaleVideoPicks removes picks that point at cameras no longer in the
-- picking member's account (after a camera moved to another account).
-- name: DropStaleVideoPicks :exec
DELETE FROM account_member_videos mv
USING videos v
WHERE v.video_id = mv.video_id AND v.account_id IS DISTINCT FROM mv.account_id;

-- ── Plans and photo retention (DAN-586) ──────────────────────

-- With the plan come the billing columns plans.Resolve reads (DAN-627): an
-- account's plan is only worth what its billing state leaves of it.
-- name: GetAccountPlan :one
SELECT plan, photo_retention, project_end_date,
       billing_status, grace_ends_at, hold_ends_at, service_override, service_override_until,
       -- What plans.Creating reads on top (DAN-627): cameras paid for, and
       -- whether this is a person's own account.
       camera_seats, (personal_owner_id IS NOT NULL)::bool AS personal,
       -- How many of its cameras count against those seats (private, in
       -- service), and whether everything it adds is reviewed.
       account_seat_cameras(account_id)::int AS seat_cameras, always_review
FROM accounts WHERE account_id = $1;

-- SetAccountPlan writes all three; the caller reads them first and passes
-- back what it does not change.
-- name: SetAccountPlan :execrows
UPDATE accounts
SET plan = $2, photo_retention = $3, project_end_date = $4, updated_at = now()
WHERE account_id = $1;

-- name: SetSublocationProjectEnd :execrows
UPDATE sublocations SET project_end_date = $2, updated_at = now() WHERE sublocation_id = $1;
