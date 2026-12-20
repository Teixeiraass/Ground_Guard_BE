-- name: UpsertPushToken :one
INSERT INTO push_tokens (
    user_id,
    token,
    platform
) VALUES ($1, $2, $3)
ON CONFLICT (token) DO UPDATE
SET user_id = $1,
    platform = $3,
    updated_at = now()
RETURNING *;

-- name: ListPushTokensByUser :many
SELECT *
FROM push_tokens
WHERE user_id = $1;

-- name: DeletePushToken :exec
-- Internal cleanup only (the push provider reported the token as dead).
DELETE FROM push_tokens
WHERE token = $1;

-- name: DeletePushTokenForUser :exec
-- What a client may ask for: only its own registration. Knowing someone
-- else's token is not enough to silence their notifications.
DELETE FROM push_tokens
WHERE token = $1 AND user_id = $2;

-- name: DeletePushTokensForUser :exec
DELETE FROM push_tokens
WHERE user_id = $1;
