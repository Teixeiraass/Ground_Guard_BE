-- Per-device MQTT broker credentials. The broker (Mosquitto dynamic-security
-- plugin) keeps its own salted hash for authentication; this table only
-- records that a device has a credential and a SHA-256 of it, so the API can
-- tell "same device re-registering" from "someone else trying to take over
-- the UID" without ever storing the secret itself.
CREATE TABLE mqtt_device_credentials (
  device_uid varchar PRIMARY KEY,
  password_hash varchar NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
