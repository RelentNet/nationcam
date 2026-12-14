-- Billing state (DAN-627). What a state gives is plans.Resolve's answer; the
-- queries here only read and move the columns. Nothing here is Redis-cached.

-- Everything billing knows about one account, with how many cameras it has.
-- name: GetAccountBilling :one
SELECT a.account_id, a.name, (a.personal_owner_id IS NOT NULL)::bool AS personal,
       a.plan, a.photo_retention,
       a.billing_status, a.billing_source, a.camera_seats, a.paid_through,
       a.grace_ends_at, a.frozen_at, a.hold_ends_at, a.cancel_at_period_end,
       a.service_override, a.service_override_until, a.service_override_note,
       a.stripe_customer_id, a.stripe_subscription_id, a.streams_stopped_at,
       (SELECT COUNT(*) FROM videos v WHERE v.account_id = a.account_id)::int AS cameras_used
FROM accounts a
WHERE a.account_id = $1;

-- SetAccountBilling writes every column staff can change; the caller reads
-- them first (under LockAccount) and passes back what it does not change.
-- name: SetAccountBilling :execrows
UPDATE accounts
SET billing_status = sqlc.arg(billing_status), billing_source = sqlc.narg(billing_source),
    camera_seats = sqlc.narg(camera_seats), paid_through = sqlc.narg(paid_through),
    grace_ends_at = sqlc.narg(grace_ends_at), frozen_at = sqlc.narg(frozen_at),
    hold_ends_at = sqlc.narg(hold_ends_at),
    service_override = sqlc.narg(service_override),
    service_override_until = sqlc.narg(service_override_until),
    service_override_note = sqlc.arg(service_override_note),
    updated_at = now()
WHERE account_id = sqlc.arg(account_id);

-- InsertBillingEvent adds one row to the ledger. With a provider_event_id it
-- inserts nothing (no row returned) when that id was recorded before: that
-- is how an event, or a once-only notice, is handled exactly once.
-- name: InsertBillingEvent :one
INSERT INTO billing_events (account_id, provider, provider_event_id, kind, from_status, to_status, detail, actor)
VALUES (sqlc.narg(account_id), sqlc.arg(provider), sqlc.narg(provider_event_id), sqlc.arg(kind),
        sqlc.narg(from_status), sqlc.narg(to_status), sqlc.arg(detail), sqlc.arg(actor))
ON CONFLICT (provider, provider_event_id) WHERE provider_event_id IS NOT NULL DO NOTHING
RETURNING event_id;

-- An account's ledger, newest first. before_id is the last id of the previous
-- page (0 to start).
-- name: ListBillingEvents :many
SELECT event_id, account_id, provider, provider_event_id, kind, from_status, to_status, detail, actor, created_at
FROM billing_events
WHERE account_id = sqlc.arg(account_id)::int
  AND (sqlc.arg(before_id)::bigint = 0 OR event_id < sqlc.arg(before_id)::bigint)
ORDER BY event_id DESC
LIMIT sqlc.arg(row_limit)::int;

-- ── The hourly job ───────────────────────────────────────────

-- ListBillingDue is every account the clock has a move for: an invoice
-- account whose paid period ended, a past-due one whose grace ran out, a
-- frozen one whose hold ran out. An account staff are holding active
-- (service_override) is left where it is until the override ends.
-- name: ListBillingDue :many
SELECT a.account_id, a.billing_status
FROM accounts a
WHERE (a.service_override IS DISTINCT FROM 'active'
       OR (a.service_override_until IS NOT NULL AND a.service_override_until <= sqlc.arg(now)::timestamptz))
  AND ((a.billing_status = 'active' AND a.billing_source = 'invoice'
        AND a.paid_through IS NOT NULL AND a.paid_through <= sqlc.arg(now)::timestamptz)
    OR (a.billing_status = 'past_due' AND a.grace_ends_at <= sqlc.arg(now)::timestamptz)
    OR (a.billing_status = 'frozen' AND a.hold_ends_at <= sqlc.arg(now)::timestamptz))
ORDER BY a.account_id;

-- The three moves. Each repeats its whole condition, so a move the job
-- decided on a moment ago matches no row when staff (or another instance)
-- changed the account in between.
-- name: BillingToPastDue :execrows
UPDATE accounts
SET billing_status = 'past_due', grace_ends_at = sqlc.arg(grace_ends_at)::timestamptz, updated_at = now()
WHERE account_id = sqlc.arg(account_id)
  AND billing_status = 'active' AND billing_source = 'invoice'
  AND paid_through IS NOT NULL AND paid_through <= sqlc.arg(now)::timestamptz
  AND (service_override IS DISTINCT FROM 'active'
       OR (service_override_until IS NOT NULL AND service_override_until <= sqlc.arg(now)::timestamptz));

-- name: BillingToFrozen :execrows
UPDATE accounts
SET billing_status = 'frozen', frozen_at = sqlc.arg(now)::timestamptz,
    hold_ends_at = sqlc.arg(hold_ends_at)::timestamptz, updated_at = now()
WHERE account_id = sqlc.arg(account_id)
  AND billing_status = 'past_due' AND grace_ends_at <= sqlc.arg(now)::timestamptz
  AND (service_override IS DISTINCT FROM 'active'
       OR (service_override_until IS NOT NULL AND service_override_until <= sqlc.arg(now)::timestamptz));

-- name: BillingToEnded :execrows
UPDATE accounts
SET billing_status = 'ended', updated_at = now()
WHERE account_id = sqlc.arg(account_id)
  AND billing_status = 'frozen' AND hold_ends_at <= sqlc.arg(now)::timestamptz
  AND (service_override IS DISTINCT FROM 'active'
       OR (service_override_until IS NOT NULL AND service_override_until <= sqlc.arg(now)::timestamptz));

-- ListBillingWatched is every account whose streams the job may have to stop
-- or start again, or that is due a notice: any that is not plainly in
-- service, plus any whose streams a freeze stopped. The job asks plans.Resolve
-- about each; this only keeps the untouched majority out of the pass.
-- name: ListBillingWatched :many
SELECT a.account_id, a.plan, a.photo_retention, a.billing_status, a.grace_ends_at, a.hold_ends_at,
       a.service_override, a.service_override_until, a.streams_stopped_at
FROM accounts a
WHERE a.billing_status NOT IN ('exempt', 'active')
   OR a.service_override IS NOT NULL
   OR a.streams_stopped_at IS NOT NULL
ORDER BY a.account_id;

-- The running cameras of an account that have a process on the streaming
-- server, and whether each is private (its own visibility or its location's).
-- name: ListAccountStreams :many
SELECT v.video_id, v.stream_id::text AS stream_id,
       (v.visibility = 'private' OR COALESCE(sub.visibility, 'public') = 'private')::bool AS private
FROM videos v
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.account_id = sqlc.arg(account_id)::int AND v.status = 'active' AND v.stream_id IS NOT NULL
ORDER BY v.video_id;

-- name: SetAccountStreamsStopped :exec
UPDATE accounts SET streams_stopped_at = sqlc.narg(streams_stopped_at) WHERE account_id = sqlc.arg(account_id);
