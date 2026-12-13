-- Proof of possession for claiming a controller: the controller generates a
-- secret, registers its SHA-256 here, and hands the secret to the owner's
-- app over BLE. Claiming requires presenting that secret.
ALTER TABLE controller_devices ADD COLUMN claim_hash varchar;

-- A broker account belongs to exactly one kind of device. Without this a
-- UID registered as a sensor could have its credential overwritten through
-- the controller flow (and vice versa).
ALTER TABLE mqtt_device_credentials ADD COLUMN kind varchar(20) NOT NULL DEFAULT 'controller';
UPDATE mqtt_device_credentials c SET kind = 'sensor'
WHERE EXISTS (SELECT 1 FROM devices d WHERE UPPER(d.device_uid) = UPPER(c.device_uid))
  AND NOT EXISTS (SELECT 1 FROM controller_devices cd WHERE UPPER(cd.controller_device_uid) = UPPER(c.device_uid));
ALTER TABLE mqtt_device_credentials ALTER COLUMN kind DROP DEFAULT;
