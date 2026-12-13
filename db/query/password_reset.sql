-- name: CreatePasswordResetToken :one
INSERT INTO password_reset_tokens (
  user_id,
  token_hash,
  expires_at
) VALUES (
  $1, $2, $3
) RETURNING *;

-- name: GetValidPasswordResetToken :one
SELECT * FROM password_reset_tokens
WHERE token_hash = $1 AND used_at IS NULL AND expires_at > now()
LIMIT 1;

-- name: MarkPasswordResetTokenUsed :exec
UPDATE password_reset_tokens
SET used_at = now()
WHERE id = $1;

-- name: ConsumePasswordResetToken :one
-- Atomic: of two concurrent requests with the same token only one gets a row.
UPDATE password_reset_tokens
SET used_at = now()
WHERE token_hash = $1 AND used_at IS NULL AND expires_at > now()
RETURNING *;

-- name: InvalidatePasswordResetTokensForUser :exec
UPDATE password_reset_tokens
SET used_at = now()
WHERE user_id = $1 AND used_at IS NULL;

-- name: GetLatestPasswordResetRequest :one
-- Used to throttle reset emails per account.
SELECT created_at FROM password_reset_tokens
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT 1;
