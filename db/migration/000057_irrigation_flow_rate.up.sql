-- Flow of the zone's valve, so water use can be estimated as time irrigated
-- x flow. Optional: without it the zone reports time only. A volume measured
-- by a flow sensor (irrigation_actions.water_volume_ml) takes precedence.
ALTER TABLE irrigation_preferences
  ADD COLUMN flow_rate_ml_per_min integer
  CHECK (flow_rate_ml_per_min IS NULL OR flow_rate_ml_per_min BETWEEN 1 AND 1000000);
