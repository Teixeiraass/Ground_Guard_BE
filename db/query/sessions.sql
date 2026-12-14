-- name: CreateSession :one
INSERT INTO sessions (
  id,
  user_id,
  refresh_token,
  user_agent,
  client_ip,
  is_blocked,
  expires_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7
) RETURNING *;

-- name: GetSession :one
SELECT * FROM sessions
WHERE id = $1 LIMIT 1;

-- name: BlockSession :exec
UPDATE sessions
SET is_blocked = true
WHERE id = $1;

-- name: BlockAllSessionsForUser :exec
UPDATE sessions
SET is_blocked = true
WHERE user_id = $1 AND is_blocked = false;

-- name: RotateSession :one
-- Atomic: of two concurrent refreshes with the same token only one gets a row.
UPDATE sessions
SET is_blocked = true, rotated_at = now()
WHERE id = $1 AND is_blocked = false
RETURNING id;

-- name: BlockOtherSessionsForUser :exec
UPDATE sessions
SET is_blocked = true
WHERE user_id = $1 AND id <> $2 AND is_blocked = false;
