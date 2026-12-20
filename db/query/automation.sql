-- name: ListAutomaticIrrigationCandidates :many
-- Zones in automatic mode whose sensor is on a controller of an active user.
SELECT
  p.id AS preference_id,
  p.device_id,
  p.moisture_threshold,
  p.dry_time_minutes,
  p.irrigation_duration_seconds,
  p.max_irrigations_per_day,
  p.start_hour,
  p.end_hour,
  p.skip_when_rain,
  p.dry_since,
  p.last_auto_run_at,
  p.auto_runs_date,
  p.auto_runs_count,
  c.user_id::bigint AS user_id,
  d.is_online,
  d.soil_moisture,
  d.latitude,
  d.longitude
FROM irrigation_preferences p
JOIN devices d ON d.id = p.device_id
JOIN controller_devices c ON c.id = d.controller_device_id
JOIN users u ON u.id = c.user_id AND u.status = 'ACTIVE'
WHERE p.enabled = true AND p.irrigation_mode = 'INTELIGENTE';

-- name: SetIrrigationPreferenceDrySince :exec
UPDATE irrigation_preferences
SET dry_since = sqlc.narg(dry_since)
WHERE id = sqlc.arg(id);

-- name: RecordAutomaticIrrigationRun :exec
-- The soil has to be dry for the whole wait time again before the next run.
UPDATE irrigation_preferences
SET last_auto_run_at = sqlc.arg(run_at),
    dry_since = NULL,
    auto_runs_count = CASE WHEN auto_runs_date = sqlc.arg(run_date)::date THEN auto_runs_count + 1 ELSE 1 END,
    auto_runs_date = sqlc.arg(run_date)::date
WHERE id = sqlc.arg(id);

-- name: ListDevicesForAlerts :many
SELECT
  d.id,
  d.name,
  d.is_online,
  d.last_seen,
  d.soil_moisture,
  d.battery_level,
  d.low_moisture_alerted_at,
  d.battery_alerted_at,
  d.offline_alerted_at,
  c.user_id::bigint AS user_id,
  p.moisture_threshold AS preference_threshold,
  COALESCE(p.enabled AND p.irrigation_mode = 'INTELIGENTE', false)::boolean AS automatic
FROM devices d
JOIN controller_devices c ON c.id = d.controller_device_id
JOIN users u ON u.id = c.user_id AND u.status = 'ACTIVE'
LEFT JOIN irrigation_preferences p ON p.device_id = d.id;

-- name: UpdateDeviceAlertMarks :exec
UPDATE devices
SET low_moisture_alerted_at = sqlc.narg(low_moisture_alerted_at),
    battery_alerted_at = sqlc.narg(battery_alerted_at),
    offline_alerted_at = sqlc.narg(offline_alerted_at)
WHERE id = sqlc.arg(id);
