-- name: CreateControllerInvite :one
INSERT INTO controller_invites (controller_device_id, invited_by, role, code_hash, expires_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetOpenControllerInviteByCodeHash :one
-- FOR UPDATE: two people typing the same code at once must not both join.
SELECT *
FROM controller_invites
WHERE code_hash = $1 AND accepted_at IS NULL AND expires_at > now()
LIMIT 1
FOR UPDATE;

-- name: MarkControllerInviteAccepted :exec
UPDATE controller_invites
SET accepted_by = $2, accepted_at = now()
WHERE id = $1;

-- name: ListOpenControllerInvites :many
SELECT *
FROM controller_invites
WHERE controller_device_id = $1 AND accepted_at IS NULL AND expires_at > now()
ORDER BY created_at DESC;

-- name: DeleteControllerInvite :one
DELETE FROM controller_invites
WHERE uuid = $1 AND controller_device_id = $2 AND accepted_at IS NULL
RETURNING uuid;

-- name: UpsertControllerMember :one
INSERT INTO controller_members (controller_device_id, user_id, role)
VALUES ($1, $2, $3)
ON CONFLICT (controller_device_id, user_id) DO UPDATE SET role = EXCLUDED.role
RETURNING *;

-- name: ListControllerMembers :many
SELECT m.role, m.created_at, u.uuid AS user_uuid, u.full_name, u.email
FROM controller_members m
JOIN users u ON u.id = m.user_id
WHERE m.controller_device_id = $1
ORDER BY m.created_at;

-- name: UpdateControllerMemberRole :one
UPDATE controller_members m
SET role = $3
FROM users u
WHERE u.id = m.user_id AND m.controller_device_id = $1 AND u.uuid = $2
RETURNING m.*;

-- name: DeleteControllerMember :one
DELETE FROM controller_members m
USING users u
WHERE u.id = m.user_id AND m.controller_device_id = $1 AND u.uuid = $2
RETURNING m.id;

-- name: LeaveController :one
DELETE FROM controller_members m
USING controller_devices c
WHERE c.id = m.controller_device_id AND c.uuid = $1 AND m.user_id = $2
RETURNING m.id;

-- name: DeleteControllerInvitesForController :exec
-- A controller that changes hands starts with no members and no invites.
DELETE FROM controller_invites WHERE controller_device_id = $1;

-- name: DeleteControllerMembersForController :exec
DELETE FROM controller_members WHERE controller_device_id = $1;

-- name: DeleteMembershipsForUser :exec
DELETE FROM controller_members WHERE user_id = $1;

-- name: GetControllerMemberRole :one
SELECT role
FROM controller_members
WHERE controller_device_id = $1 AND user_id = $2
LIMIT 1;

-- name: ListControllerMembershipsByUser :many
SELECT controller_device_id, role
FROM controller_members
WHERE user_id = $1;

-- name: GetDeviceAccessRole :one
-- OWNER, OPERATOR or VIEWER; no row when the user can't see the sensor.
SELECT (CASE WHEN c.user_id = $2 THEN 'OWNER' ELSE m.role END)::text AS role
FROM devices d
JOIN controller_devices c ON c.id = d.controller_device_id
LEFT JOIN controller_members m ON m.controller_device_id = c.id AND m.user_id = $2
WHERE d.uuid = $1 AND (c.user_id = $2 OR m.user_id IS NOT NULL)
LIMIT 1;

-- name: ListDeviceAudienceByUID :many
-- Everyone who follows a sensor live: its owner and the members.
SELECT c.user_id::bigint AS user_id
FROM devices d
JOIN controller_devices c ON c.id = d.controller_device_id
WHERE d.device_uid = $1 AND c.user_id IS NOT NULL
UNION
SELECT m.user_id
FROM devices d
JOIN controller_members m ON m.controller_device_id = d.controller_device_id
WHERE d.device_uid = $1;

-- name: ListControllerMemberUserIDs :many
SELECT user_id
FROM controller_members
WHERE controller_device_id = $1;
