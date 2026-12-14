-- Admin review queue (DAN-39): GET /review and the approve/reject cascades.

-- name: ListPendingSublocations :many
SELECT sub.sublocation_id, sub.name, sub.description, sub.state_id, sub.slug,
       sub.status, sub.owner_id, sub.account_id, sub.review_note,
       sub.lat, sub.lng, sub.host_name, sub.host_url, sub.host_since, sub.address,
       sub.created_at, sub.updated_at,
       s.name AS state_name, s.slug AS state_slug,
       COUNT(v.video_id)::int AS video_count,
       sub.visibility
FROM sublocations sub
JOIN states s ON s.state_id = sub.state_id
LEFT JOIN videos v ON v.sublocation_id = sub.sublocation_id
WHERE sub.status = 'pending'
GROUP BY sub.sublocation_id, s.name, s.slug
ORDER BY sub.created_at;

-- name: ListPendingVideos :many
SELECT v.video_id, v.title, v.slug, v.src, v.type, v.state_id, v.sublocation_id,
       v.status, v.owner_id, v.account_id, v.stream_id, v.review_note, v.about,
       v.created_at, v.updated_at, v.projection,
       s.name AS state_name, s.slug AS state_slug,
       COALESCE(sub.name, '') AS sublocation_name,
       COALESCE(sub.slug, '') AS sublocation_slug,
       COALESCE(sub.status, '') AS sublocation_status,
       v.visibility,
       COALESCE(sub.visibility, '') AS sublocation_visibility
FROM videos v
JOIN states s ON s.state_id = v.state_id
LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
WHERE v.status = 'pending'
ORDER BY v.created_at;

-- RejectPendingVideosInSublocation is the cascade when a sublocation is
-- rejected: its still-pending cameras are rejected with the same note. The
-- stream ids come back so the handler can stop each Restreamer process.
-- name: RejectPendingVideosInSublocation :many
UPDATE videos SET status = 'rejected', review_note = $2
WHERE sublocation_id = $1 AND status = 'pending'
RETURNING video_id, stream_id;

-- RejectUnreviewedVideosInSublocation is the cascade when staff turn down a
-- location that went live without a review (DAN-627): its cameras that nobody
-- reviewed either (still pending, or live and auto_approved) are rejected
-- with the same note. A camera staff approved is left alone. The stream ids
-- come back so each process can be stopped, and the source keys so each
-- address can be blocked.
-- name: RejectUnreviewedVideosInSublocation :many
UPDATE videos SET status = 'rejected', review_note = $2
WHERE sublocation_id = $1
  AND (status = 'pending' OR (auto_approved AND status IN ('active', 'paused')))
RETURNING video_id, stream_id, source_key, account_id;

-- ── Review blocks (DAN-627) ──────────────────────────────────
-- What staff turned down on an account that had gone live unreviewed. The
-- create paths look here before storing something live.

-- name: AddReviewBlock :exec
INSERT INTO account_review_blocks (account_id, kind, match_key, note, created_by)
VALUES (sqlc.arg(account_id), sqlc.arg(kind), sqlc.arg(match_key), sqlc.arg(note), sqlc.arg(created_by))
ON CONFLICT (account_id, kind, match_key)
DO UPDATE SET note = EXCLUDED.note, created_by = EXCLUDED.created_by, created_at = now();

-- BlockUnreviewedVideo records the block for one camera, when it is one that
-- went live with no review and has an address to match on; otherwise it
-- writes nothing. For the unversioned reject route, which reads no more of
-- the camera than its status.
-- name: BlockUnreviewedVideo :exec
INSERT INTO account_review_blocks (account_id, kind, match_key, note, created_by)
SELECT v.account_id, 'camera', v.source_key, sqlc.arg(note)::text, sqlc.arg(created_by)::text
FROM videos v
WHERE v.video_id = sqlc.arg(video_id)::int AND v.auto_approved
  AND v.account_id IS NOT NULL AND v.source_key <> ''
ON CONFLICT (account_id, kind, match_key)
DO UPDATE SET note = EXCLUDED.note, created_by = EXCLUDED.created_by, created_at = now();

-- name: GetReviewBlock :one
SELECT block_id, account_id, kind, match_key, note, created_by, created_at
FROM account_review_blocks
WHERE account_id = sqlc.arg(account_id) AND kind = sqlc.arg(kind) AND match_key = sqlc.arg(match_key);
