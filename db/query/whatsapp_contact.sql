-- name: GetWhatsappContact :one
SELECT * FROM whatsapp_contacts WHERE user_id = $1 LIMIT 1;

-- name: StartWhatsappVerification :one
-- A new number (or a new code for the same one) must be proven again.
INSERT INTO whatsapp_contacts (user_id, phone, enabled, verified_at, code_hash, code_expires_at, code_attempts, updated_at)
VALUES ($1, $2, false, NULL, $3, $4, 0, now())
ON CONFLICT (user_id) DO UPDATE
SET phone = EXCLUDED.phone,
    enabled = false,
    verified_at = NULL,
    code_hash = EXCLUDED.code_hash,
    code_expires_at = EXCLUDED.code_expires_at,
    code_attempts = 0,
    updated_at = now()
RETURNING *;

-- name: IncrementWhatsappCodeAttempts :one
UPDATE whatsapp_contacts
SET code_attempts = code_attempts + 1, updated_at = now()
WHERE user_id = $1
RETURNING code_attempts;

-- name: ConfirmWhatsappContact :one
UPDATE whatsapp_contacts
SET verified_at = now(), enabled = true, code_hash = NULL, code_expires_at = NULL, code_attempts = 0, updated_at = now()
WHERE user_id = $1
RETURNING *;

-- name: SetWhatsappEnabled :one
UPDATE whatsapp_contacts
SET enabled = $2, updated_at = now()
WHERE user_id = $1 AND verified_at IS NOT NULL
RETURNING *;

-- name: DeleteWhatsappContact :exec
DELETE FROM whatsapp_contacts WHERE user_id = $1;
