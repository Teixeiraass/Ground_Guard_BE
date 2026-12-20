ALTER TABLE devices
  DROP COLUMN IF EXISTS offline_alerted_at,
  DROP COLUMN IF EXISTS battery_alerted_at,
  DROP COLUMN IF EXISTS low_moisture_alerted_at,
  DROP COLUMN IF EXISTS battery_level;

ALTER TABLE irrigation_preferences
  DROP COLUMN IF EXISTS auto_runs_count,
  DROP COLUMN IF EXISTS auto_runs_date,
  DROP COLUMN IF EXISTS last_auto_run_at,
  DROP COLUMN IF EXISTS dry_since,
  DROP COLUMN IF EXISTS skip_when_rain;
