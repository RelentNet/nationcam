-- API tokens (DAN-584). Nothing here is Redis-cached: a revoked token must
-- stop working at once.

-- name: GetAccountAPIAccess :one
SELECT api_access FROM accounts WHERE account_id = $1;

-- name: SetAccountAPIAccess :execrows
UPDATE accounts SET api_access = $2 WHERE account_id = $1;

-- name: CreateAPIToken :one
INSERT INTO api_tokens (account_id, name, token_hash, hint, scopes, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING token_id, created_at;

-- Every token of the account, revoked ones included, newest first.
-- name: ListAPITokens :many
SELECT token_id, account_id, name, hint, scopes, created_by, created_at,
       expires_at, last_used_at, revoked_at
FROM api_tokens
WHERE account_id = $1
ORDER BY created_at DESC, token_id DESC;

-- Tokens that still work, for the per-account cap.
-- name: CountLiveAPITokens :one
SELECT COUNT(*)::int FROM api_tokens
WHERE account_id = $1 AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > now());

-- name: RevokeAPIToken :execrows
UPDATE api_tokens SET revoked_at = now(), revoked_by = $3
WHERE account_id = $1 AND token_id = $2 AND revoked_at IS NULL;

-- The token a request presented, only if it still works: not revoked, not
-- expired, and its account still has API access.
-- name: GetLiveAPITokenByHash :one
SELECT t.token_id, t.account_id, t.scopes, t.last_used_at
FROM api_tokens t
JOIN accounts a ON a.account_id = t.account_id
WHERE t.token_hash = $1
  AND t.revoked_at IS NULL
  AND (t.expires_at IS NULL OR t.expires_at > now())
  AND a.api_access;

-- name: TouchAPIToken :exec
UPDATE api_tokens SET last_used_at = now() WHERE token_id = $1;
