-- Webhooks (DAN-584): an account's subscriptions and the delivery queue.

-- name: CreateWebhook :one
INSERT INTO webhooks (account_id, url, events, secret, description, created_by)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING webhook_id, created_at;

-- The secret is deliberately not selected: it is shown once, at creation.
-- name: ListWebhooks :many
SELECT w.webhook_id, w.account_id, w.url, w.events, w.description, w.created_by, w.created_at,
       -- 'epoch' stands for "never": the column cannot be null for the generated code.
       COALESCE((SELECT MAX(d.delivered_at) FROM webhook_deliveries d WHERE d.webhook_id = w.webhook_id), 'epoch'::timestamptz)::timestamptz AS last_delivered_at,
       (SELECT COUNT(*) FROM webhook_deliveries d
        WHERE d.webhook_id = w.webhook_id AND d.failed_at IS NOT NULL AND d.created_at > now() - interval '24 hours')::int AS failed_last_day
FROM webhooks w
WHERE w.account_id = $1
ORDER BY w.webhook_id;

-- name: CountWebhooks :one
SELECT COUNT(*)::int FROM webhooks WHERE account_id = $1;

-- name: DeleteWebhook :execrows
DELETE FROM webhooks WHERE account_id = $1 AND webhook_id = $2;

-- Queue one delivery for every webhook of the account that listens for the
-- event. Returns how many were queued.
-- name: EnqueueWebhookEvent :execrows
INSERT INTO webhook_deliveries (webhook_id, event, payload)
SELECT w.webhook_id, sqlc.arg(event)::text, sqlc.arg(payload)::jsonb
FROM webhooks w
WHERE w.account_id = sqlc.arg(account_id)::int AND sqlc.arg(event)::text = ANY(w.events);

-- Queue one delivery for one webhook (the test event).
-- name: EnqueueWebhookDelivery :execrows
INSERT INTO webhook_deliveries (webhook_id, event, payload)
SELECT w.webhook_id, sqlc.arg(event)::text, sqlc.arg(payload)::jsonb
FROM webhooks w
WHERE w.account_id = sqlc.arg(account_id)::int AND w.webhook_id = sqlc.arg(webhook_id)::int;

-- The recent deliveries of one webhook, newest first.
-- name: ListWebhookDeliveries :many
SELECT d.delivery_id, d.event, d.attempts, d.next_attempt_at, d.last_status, d.last_error,
       d.delivered_at, d.failed_at, d.created_at
FROM webhook_deliveries d
JOIN webhooks w ON w.webhook_id = d.webhook_id
WHERE w.account_id = $1 AND d.webhook_id = $2
ORDER BY d.delivery_id DESC
LIMIT 50;

-- Take up to row_limit deliveries that are due and lease them: the attempt
-- is counted and next_attempt_at pushed out, so another sender (or this one
-- after a crash mid-send) does not pick the same row up straight away.
-- name: ClaimWebhookDeliveries :many
WITH due AS (
  SELECT d.delivery_id FROM webhook_deliveries d
  WHERE d.delivered_at IS NULL AND d.failed_at IS NULL AND d.next_attempt_at <= now()
  ORDER BY d.next_attempt_at
  LIMIT sqlc.arg(row_limit)::int
  FOR UPDATE SKIP LOCKED
)
UPDATE webhook_deliveries d
SET attempts = d.attempts + 1, next_attempt_at = now() + interval '10 minutes'
FROM due, webhooks w
WHERE d.delivery_id = due.delivery_id AND w.webhook_id = d.webhook_id
RETURNING d.delivery_id, d.webhook_id, d.event, d.payload, d.attempts, d.created_at, w.url, w.secret;

-- name: MarkWebhookDelivered :exec
UPDATE webhook_deliveries SET delivered_at = now(), last_status = $2, last_error = ''
WHERE delivery_id = $1;

-- name: MarkWebhookRetry :exec
UPDATE webhook_deliveries SET last_status = $2, last_error = $3, next_attempt_at = $4
WHERE delivery_id = $1;

-- name: MarkWebhookFailed :exec
UPDATE webhook_deliveries SET failed_at = now(), last_status = $2, last_error = $3
WHERE delivery_id = $1;

-- Finished deliveries are kept a week as a record, then removed.
-- name: PruneWebhookDeliveries :execrows
DELETE FROM webhook_deliveries
WHERE (delivered_at IS NOT NULL OR failed_at IS NOT NULL) AND created_at < now() - interval '7 days';
