-- What is planted in the zone, chosen from the app's crop profiles. Kept
-- so the app can show it and suggest the next phase.
ALTER TABLE irrigation_preferences
  ADD COLUMN crop varchar(40),
  ADD COLUMN crop_phase varchar(40),
  ADD COLUMN soil_type varchar(40);
