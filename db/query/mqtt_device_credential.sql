-- name: UpsertMqttDeviceCredential :one
-- Only replaces a credential of the same kind: a sensor's broker account can
-- never be overwritten through the controller flow, nor the reverse.
INSERT INTO mqtt_device_credentials (device_uid, password_hash, kind)
VALUES ($1, $2, $3)
ON CONFLICT (device_uid) DO UPDATE
SET password_hash = EXCLUDED.password_hash, updated_at = now()
WHERE mqtt_device_credentials.kind = EXCLUDED.kind
RETURNING *;

-- name: CreateMqttDeviceCredentialIfAbsent :one
INSERT INTO mqtt_device_credentials (device_uid, password_hash, kind)
VALUES ($1, $2, $3)
ON CONFLICT (device_uid) DO NOTHING
RETURNING *;

-- name: GetMqttDeviceCredential :one
SELECT * FROM mqtt_device_credentials
WHERE device_uid = $1;

-- name: DeleteMqttDeviceCredential :exec
DELETE FROM mqtt_device_credentials
WHERE device_uid = $1;
