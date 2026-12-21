ALTER TABLE irrigation_preferences
  DROP COLUMN IF EXISTS soil_type,
  DROP COLUMN IF EXISTS crop_phase,
  DROP COLUMN IF EXISTS crop;
