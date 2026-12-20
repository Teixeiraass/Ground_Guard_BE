-- Automatic (INTELIGENTE) irrigation keeps its own state per zone: since
-- when the soil has been dry, and how many runs it made today.
ALTER TABLE irrigation_preferences
  ADD COLUMN skip_when_rain boolean NOT NULL DEFAULT true,
  ADD COLUMN dry_since timestamptz,
  ADD COLUMN last_auto_run_at timestamptz,
  ADD COLUMN auto_runs_date date,
  ADD COLUMN auto_runs_count integer NOT NULL DEFAULT 0;

-- Battery reported by the sensor, and when each alert was sent: an alert is
-- sent once per episode and cleared when the condition goes away.
ALTER TABLE devices
  ADD COLUMN battery_level integer CHECK (battery_level BETWEEN 0 AND 100),
  ADD COLUMN low_moisture_alerted_at timestamptz,
  ADD COLUMN battery_alerted_at timestamptz,
  ADD COLUMN offline_alerted_at timestamptz;
