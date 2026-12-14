-- name: CreateControllerDeviceConfigurationCommand :one
INSERT INTO controller_device_configuration_commands (
    controller_device_id,
    action,
    timezone
) VALUES ($1, $2, $3)
RETURNING *;

-- name: GetControllerDeviceConfigurationCommand :one
SELECT *
FROM controller_device_configuration_commands
WHERE uuid = $1
LIMIT 1;

-- name: GetLatestControllerDeviceConfigurationCommand :one
SELECT *
FROM controller_device_configuration_commands
WHERE controller_device_id = $1
ORDER BY created_at DESC
LIMIT 1;

-- name: GetPendingControllerDeviceConfigurationCommands :many
SELECT c.*
FROM controller_device_configuration_commands c
WHERE c.status = 'PENDING'
  AND c.attempts < $1
  AND (c.next_attempt_at IS NULL OR c.next_attempt_at <= now())
ORDER BY c.created_at;

-- name: MarkControllerDeviceConfigurationAttempt :one
UPDATE controller_device_configuration_commands
SET
    attempts = attempts + 1,
    last_attempt_at = now(),
    next_attempt_at = $2,
    status = $3,
    error_message = $4,
    updated_at = now()
WHERE uuid = $1
RETURNING *;

-- name: UpdateControllerDeviceConfigurationStatus :one
UPDATE controller_device_configuration_commands
SET
    -- Explicit type: the same parameter in SET and in the CASE comparison
    -- otherwise makes Postgres reject the statement (42P08).
    status = sqlc.arg(status)::varchar,
    error_message = sqlc.narg(error_message)::text,
    acknowledged_at = CASE WHEN sqlc.arg(status)::varchar = 'ACKNOWLEDGED' THEN now() ELSE acknowledged_at END,
    updated_at = now()
WHERE uuid = sqlc.arg(uuid)
  AND status NOT IN ('ACKNOWLEDGED', 'FAILED')
RETURNING *;
