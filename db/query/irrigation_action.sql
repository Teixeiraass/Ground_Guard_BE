-- name: CreateIrrigationAction :one
INSERT INTO irrigation_actions (
    device_id,
    user_id,
    duration_seconds,
    status,
    trigger_type,
    error_message,
    schedule_id
) VALUES (
    $1,$2,$3,$4,$5,$6,$7
)
RETURNING *;

-- name: ListActiveIrrigationActions :many
-- Every irrigation still running, with what the completion job needs to
-- decide whether to stop it: the duration it was started with (kept on the
-- action, so it survives its schedule being deleted) and, when it came from
-- a HUMIDITY schedule that still exists, the moisture target.
SELECT
    ia.id                   AS id,
    ia.uuid                 AS uuid,
    ia.device_id            AS device_id,
    ia.user_id              AS user_id,
    ia.started_at           AS started_at,
    ia.duration_seconds     AS duration_seconds,
    ia.schedule_id          AS schedule_id,
    isch.irrigation_mode    AS irrigation_mode,
    isch.moisture_threshold AS moisture_threshold,
    d.uuid                  AS device_uuid,
    d.is_online             AS device_is_online,
    d.soil_moisture         AS soil_moisture
FROM irrigation_actions ia
LEFT JOIN irrigation_schedules isch ON isch.id = ia.schedule_id
JOIN devices d ON d.id = ia.device_id
WHERE ia.status = 'ATIVO';

-- name: FinishActiveIrrigationActionByDevice :many
-- Closes the device's running irrigation without a STOP command: the device
-- said it is no longer irrigating, or it can't be reached any more.
UPDATE irrigation_actions
SET
    status = 'FINALIZADO',
    finished_at = now(),
    duration_seconds = GREATEST(0, EXTRACT(EPOCH FROM (now() - started_at)))::int,
    error_message = sqlc.narg(error_message)::text
WHERE device_id = sqlc.arg(device_id)
  AND status = 'ATIVO'
  AND started_at <= now() - make_interval(secs => sqlc.arg(min_age_seconds)::int)
RETURNING *;

-- name: ExistsActiveIrrigationForController :one
-- Whether any sensor of the controller is watering right now, by the
-- server's record or by what an online sensor itself reports.
SELECT EXISTS (
    SELECT 1
    FROM devices d
    WHERE d.controller_device_id = $1
      AND (
        (d.is_online AND d.is_irrigating)
        OR EXISTS (
          SELECT 1 FROM irrigation_actions ia
          WHERE ia.device_id = d.id AND ia.status = 'ATIVO'
        )
      )
);

-- name: GetIrrigationAction :one
SELECT * FROM irrigation_actions
WHERE uuid = $1 LIMIT 1;

-- name: GetActiveIrrigationActionByDevice :one
SELECT *
FROM irrigation_actions
WHERE device_id = sqlc.arg(device_id)
AND status = 'ATIVO'
LIMIT 1;

-- name: ExistsActiveIrrigationAction :one
SELECT EXISTS (
    SELECT 1
    FROM irrigation_actions
    WHERE device_id = $1
      AND status = 'ATIVO'
);

-- name: ListIrrigationAction :many
-- The user's own irrigations, plus those on a shared property that were
-- started by its owner or one of its members (not by a previous owner of
-- a sensor that changed hands).
SELECT ia.* FROM irrigation_actions ia
WHERE ia.user_id = $1
   OR EXISTS (
     SELECT 1
     FROM devices d
     JOIN controller_devices c ON c.id = d.controller_device_id
     WHERE d.id = ia.device_id
       AND (c.user_id = $1
            OR EXISTS (SELECT 1 FROM controller_members m WHERE m.controller_device_id = c.id AND m.user_id = $1))
       AND (ia.user_id = c.user_id
            OR EXISTS (SELECT 1 FROM controller_members m WHERE m.controller_device_id = c.id AND m.user_id = ia.user_id))
   )
ORDER BY ia.id
LIMIT $2
OFFSET $3;

-- name: UpdateIrrigationAction :one
UPDATE irrigation_actions
SET
    finished_at = $2,
    duration_seconds = $3,
    status = $4,
    water_volume_ml = $5,
    error_message = $6
WHERE uuid = $1
RETURNING *;

-- name: DeleteIrrigationAction :exec
DELETE FROM irrigation_actions WHERE id = $1;