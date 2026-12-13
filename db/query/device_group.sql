-- name: CreateDeviceGroup :one
INSERT INTO device_groups (
    user_id,
    name
) VALUES ($1, $2)
RETURNING *;

-- name: GetDeviceGroup :one
SELECT *
FROM device_groups
WHERE uuid = $1 AND user_id = $2
LIMIT 1;

-- name: ListDeviceGroupsByUser :many
SELECT *
FROM device_groups
WHERE user_id = $1
ORDER BY name;

-- name: UpdateDeviceGroupName :one
UPDATE device_groups
SET name = $3,
    updated_at = now()
WHERE uuid = $1 AND user_id = $2
RETURNING *;

-- name: DeleteDeviceGroup :one
DELETE FROM device_groups
WHERE uuid = $1 AND user_id = $2
RETURNING uuid;

-- name: ListDevicesByGroupID :many
-- Only devices the group's owner still owns: a sensor that moved to another
-- account must not keep showing its readings (or taking commands) here.
SELECT d.*
FROM devices d
JOIN device_groups g ON g.id = d.group_id
JOIN controller_devices c ON c.id = d.controller_device_id
WHERE d.group_id = $1 AND c.user_id = g.user_id
ORDER BY d.name;
