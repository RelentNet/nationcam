-- Billing state (DAN-627). What a state gives is plans.Resolve's answer; the
-- queries here only read and move the columns. Nothing here is Redis-cached.

-- Everything billing knows about one account, with how many cameras it has.
-- name: GetAccountBilling :one
SELECT a.account_id, a.name, (a.personal_owner_id IS NOT NULL)::bool AS personal,
       a.plan, a.photo_retention,
       a.billing_status, a.billing_source, a.camera_seats, a.paid_through,
       a.grace_ends_at, a.frozen_at, a.hold_ends_at, a.cancel_at_period_end,
       a.service_override, a.service_override_until, a.service_override_note,
       a.stripe_customer_id, a.stripe_subscription_id,
       -- Since when a freeze has been holding any of its streams stopped.
       (SELECT v.billing_stopped_at FROM videos v
        WHERE v.account_id = a.account_id AND v.billing_stopped_at IS NOT NULL
        ORDER BY v.billing_stopped_at LIMIT 1) AS streams_stopped_at,
       (SELECT COUNT(*) FROM videos v WHERE v.account_id = a.account_id)::int AS cameras_used,
       -- The cameras that count against camera_seats (private, in service),
       -- since when there have been more of them than that, and the
       -- account's "review everything" switch.
       account_seat_cameras(a.account_id)::int AS seat_cameras, a.over_seats_since, a.always_review,
       (SELECT COUNT(*) FROM sublocations sl WHERE sl.account_id = a.account_id)::int AS locations_used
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

-- An account staff are holding active (service_override = 'active') is never
-- moved by the clock, and the time it spends held does not count against its
-- grace or its hold: when the override ends, the clock it was on restarts in
-- full. An override that ran out by its date is ended by the job, which is
-- these two queries; one staff clear by hand is ended by the staff edit. Until
-- then the override stays on the row, expired, and the moves below leave the
-- account alone, so no account is ever moved before its dates were put right.
-- name: ListBillingOverridesEnded :many
SELECT a.account_id, a.billing_status, a.service_override_until, a.grace_ends_at, a.hold_ends_at
FROM accounts a
WHERE a.service_override = 'active'
  AND a.service_override_until IS NOT NULL AND a.service_override_until <= sqlc.arg(now)::timestamptz
ORDER BY a.account_id;

-- BillingEndOverride clears an expired 'active' override and writes the
-- restarted date of the state the account is in: grace_ends_at for past_due,
-- hold_ends_at for frozen (the caller passes both; neither is ever moved
-- earlier). It repeats what the list saw, so it matches nothing when staff
-- changed the account in between.
-- name: BillingEndOverride :execrows
UPDATE accounts
SET grace_ends_at = CASE WHEN billing_status = 'past_due'
                         THEN GREATEST(grace_ends_at, sqlc.arg(grace_ends_at)::timestamptz) ELSE grace_ends_at END,
    hold_ends_at = CASE WHEN billing_status = 'frozen'
                        THEN GREATEST(hold_ends_at, sqlc.arg(hold_ends_at)::timestamptz) ELSE hold_ends_at END,
    service_override = NULL, service_override_until = NULL, service_override_note = '',
    updated_at = now()
WHERE account_id = sqlc.arg(account_id)
  AND billing_status = sqlc.arg(billing_status)
  AND service_override = 'active'
  AND service_override_until = sqlc.arg(override_until)::timestamptz
  AND service_override_until <= sqlc.arg(now)::timestamptz;

-- ListBillingDue is every account the clock has a move for: an invoice
-- account whose paid period ended, a past-due one whose grace ran out, a
-- frozen one whose hold ran out. An account with an 'active' override on it,
-- expired or not, is not listed: see above.
-- name: ListBillingDue :many
SELECT a.account_id, a.billing_status
FROM accounts a
WHERE a.service_override IS DISTINCT FROM 'active'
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
  AND service_override IS DISTINCT FROM 'active';

-- name: BillingToFrozen :execrows
UPDATE accounts
SET billing_status = 'frozen', frozen_at = sqlc.arg(now)::timestamptz,
    hold_ends_at = sqlc.arg(hold_ends_at)::timestamptz, updated_at = now()
WHERE account_id = sqlc.arg(account_id)
  AND billing_status = 'past_due' AND grace_ends_at <= sqlc.arg(now)::timestamptz
  AND service_override IS DISTINCT FROM 'active';

-- BillingToEnded is the only statement that writes 'ended'.
-- name: BillingToEnded :execrows
UPDATE accounts
SET billing_status = 'ended', updated_at = now()
WHERE account_id = sqlc.arg(account_id)
  AND billing_status = 'frozen' AND hold_ends_at <= sqlc.arg(now)::timestamptz
  AND service_override IS DISTINCT FROM 'active';

-- ListBillingWatched is every account whose streams the job may have to
-- stop, or that is due a notice: any that is not plainly in service. The job
-- asks plans.Resolve about each; this only keeps the untouched majority out
-- of the pass.
-- name: ListBillingWatched :many
SELECT a.account_id, a.plan, a.photo_retention, a.billing_status, a.grace_ends_at, a.hold_ends_at,
       a.service_override, a.service_override_until
FROM accounts a
WHERE a.billing_status NOT IN ('exempt', 'active')
   OR a.service_override IS NOT NULL
ORDER BY a.account_id;

-- ── Streams ──────────────────────────────────────────────────
-- videos.billing_stopped_at marks a camera whose process a freeze stopped. It
-- is on the camera, not the account, so it follows the camera to another
-- account and is settled one camera at a time.

-- The cameras of an account that a freeze may have to stop (running, with a
-- process on the streaming server) or has stopped; whether each is private
-- (its own visibility or its location's) and whether it is marked.
-- name: ListAccountStreams :many
SELECT v.video_id, v.stream_id::text AS stream_id,
       (v.visibility = 'private' OR COALESCE(sub.visibility, 'public') = 'private')::bool AS private,
       (v.billing_stopped_at IS NOT NULL)::bool AS stopped
FROM videos v
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.account_id = sqlc.arg(account_id)::int AND v.stream_id IS NOT NULL
  AND (v.status = 'active' OR v.billing_stopped_at IS NOT NULL)
ORDER BY v.video_id;

-- Every camera a freeze stopped, whatever account it is in now.
-- name: ListStoppedStreams :many
SELECT video_id FROM videos WHERE billing_stopped_at IS NOT NULL ORDER BY video_id;

-- One camera as billing.Syncer reads it, immediately before it stops or
-- starts the camera's process: where it is now, and what its account gets
-- now (the columns plans.Resolve reads).
-- name: GetCameraStream :one
SELECT v.video_id, v.account_id, v.status, v.stream_id, v.billing_stopped_at,
       (v.visibility = 'private' OR COALESCE(sub.visibility, 'public') = 'private')::bool AS private,
       a.plan, COALESCE(a.billing_status, 'exempt')::text AS billing_status, a.grace_ends_at,
       a.service_override, a.service_override_until,
       -- Seats: what plans.SeatsOf reads.
       a.camera_seats, a.over_seats_since, COALESCE(a.personal_owner_id IS NOT NULL, FALSE)::bool AS personal
FROM videos v
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
LEFT JOIN accounts a ON a.account_id = v.account_id
WHERE v.video_id = $1;

-- name: SetCameraStreamStopped :exec
UPDATE videos SET billing_stopped_at = sqlc.narg(stopped_at) WHERE video_id = sqlc.arg(video_id);

-- ── Card payments (DAN-627, the payment step) ────────────────
-- The payment provider's customer is the link between its events and an
-- account. billing.Apply decides what a subscription does to an account;
-- these only read and write.

-- name: GetAccountByStripeCustomer :one
SELECT account_id FROM accounts WHERE stripe_customer_id = sqlc.arg(customer)::text;

-- Records the provider's customer on an account that has none. An account's
-- customer is never replaced: events are matched to accounts by it.
-- name: SetAccountStripeCustomer :execrows
UPDATE accounts SET stripe_customer_id = sqlc.arg(customer)::text, updated_at = now()
WHERE account_id = sqlc.arg(account_id) AND stripe_customer_id IS NULL;

-- Every account that has a customer at the payment provider: what the boot
-- pass re-reads.
-- name: ListStripeAccounts :many
SELECT account_id FROM accounts WHERE stripe_customer_id IS NOT NULL ORDER BY account_id;

-- ApplyAccountSubscription writes what billing.Apply worked out from a
-- subscription, under LockAccount. The rules Apply keeps are repeated here so
-- that no caller can break them: it matches nothing when asked to write
-- 'ended' (only BillingToEnded does that), and a grace or a hold the account
-- is already on is never moved earlier.
-- name: ApplyAccountSubscription :execrows
UPDATE accounts
SET grace_ends_at = CASE WHEN billing_status = 'past_due' AND sqlc.arg(billing_status)::text = 'past_due'
                         THEN GREATEST(grace_ends_at, sqlc.narg(grace_ends_at)::timestamptz)
                         ELSE sqlc.narg(grace_ends_at)::timestamptz END,
    hold_ends_at = CASE WHEN billing_status = 'frozen' AND sqlc.arg(billing_status)::text = 'frozen'
                        THEN GREATEST(hold_ends_at, sqlc.narg(hold_ends_at)::timestamptz)
                        ELSE sqlc.narg(hold_ends_at)::timestamptz END,
    frozen_at = sqlc.narg(frozen_at),
    billing_status = sqlc.arg(billing_status)::text, billing_source = sqlc.narg(billing_source),
    camera_seats = sqlc.narg(camera_seats), paid_through = sqlc.narg(paid_through),
    cancel_at_period_end = sqlc.arg(cancel_at_period_end),
    stripe_subscription_id = sqlc.narg(stripe_subscription_id),
    plan = sqlc.narg(plan), photo_retention = sqlc.narg(photo_retention),
    updated_at = now()
WHERE account_id = sqlc.arg(account_id)
  AND (sqlc.arg(billing_status)::text <> 'ended' OR billing_status = 'ended');

-- Whether a provider's event was recorded before (InsertBillingEvent is what
-- decides; this only saves the work of a repeat).
-- name: BillingEventSeen :one
SELECT EXISTS (SELECT 1 FROM billing_events
               WHERE provider = sqlc.arg(provider)::text AND provider_event_id = sqlc.arg(provider_event_id)::text)::bool AS seen;

-- How many ledger rows of one kind an account got since a time: the limit on
-- starting checkouts.
-- name: CountBillingEventsSince :one
SELECT COUNT(*)::int FROM billing_events
WHERE account_id = sqlc.arg(account_id)::int AND kind = sqlc.arg(kind)::text
  AND created_at > sqlc.arg(since)::timestamptz;

-- ── Seats (DAN-627) ──────────────────────────────────────────
-- An account billed for a number of cameras, in service, with more private
-- cameras in service than that is over its seats (plans.Seats says the same
-- from the same columns). The job stamps the first time it sees an account
-- over and clears the stamp when it is back within; the stamp is only the
-- start of the grace, never what decides whether an account is over.

-- name: MarkAccountsOverSeats :many
UPDATE accounts a SET over_seats_since = sqlc.arg(now)::timestamptz
WHERE a.over_seats_since IS NULL
  AND a.personal_owner_id IS NULL AND a.camera_seats IS NOT NULL
  AND a.billing_status IN ('active', 'past_due')
  AND account_seat_cameras(a.account_id) > a.camera_seats
RETURNING a.account_id;

-- name: ClearAccountsWithinSeats :many
UPDATE accounts a SET over_seats_since = NULL
WHERE a.over_seats_since IS NOT NULL
  AND NOT (a.personal_owner_id IS NULL AND a.camera_seats IS NOT NULL
           AND a.billing_status IN ('active', 'past_due')
           AND account_seat_cameras(a.account_id) > a.camera_seats)
RETURNING a.account_id;

-- The accounts whose grace for being over their seats has run out: the ones
-- whose newest private cameras the job stops.
-- name: ListAccountsSeatsDue :many
SELECT account_id FROM accounts
WHERE over_seats_since IS NOT NULL AND over_seats_since <= sqlc.arg(cutoff)::timestamptz
ORDER BY account_id;

-- The cameras of an account that count against its seats (the same rule as
-- account_seat_cameras), oldest first: plans.OverSeats says which of them are
-- beyond the seat count.
-- name: ListAccountSeatCameras :many
SELECT v.video_id, v.created_at
FROM videos v
LEFT JOIN sublocations sl ON sl.sublocation_id = v.sublocation_id
WHERE v.account_id = sqlc.arg(account_id)::int AND v.status IN ('active', 'paused')
  AND (v.visibility = 'private' OR COALESCE(sl.visibility, 'public') = 'private')
ORDER BY v.created_at, v.video_id;

-- name: SetAccountAlwaysReview :execrows
UPDATE accounts SET always_review = sqlc.arg(always_review), updated_at = now()
WHERE account_id = sqlc.arg(account_id);
