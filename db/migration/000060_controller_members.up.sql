-- Other people can share a property (a controller and its sensors) with
-- its owner. The owner stays in controller_devices.user_id; members are
-- listed here with what they may do:
--   OPERATOR: see everything, irrigate, schedule and edit preferences;
--   VIEWER:   see everything, change nothing.
CREATE TABLE controller_members (
  id bigserial PRIMARY KEY,
  controller_device_id bigint NOT NULL REFERENCES controller_devices (id) ON DELETE CASCADE,
  user_id bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  role varchar(20) NOT NULL CHECK (role IN ('OPERATOR', 'VIEWER')),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (controller_device_id, user_id)
);

CREATE INDEX ON controller_members (user_id);

-- The owner shares a short code (by message, in person); whoever types it
-- in the app joins with the role chosen. Only its hash is stored, and it
-- can be used once.
CREATE TABLE controller_invites (
  id bigserial PRIMARY KEY,
  uuid uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
  controller_device_id bigint NOT NULL REFERENCES controller_devices (id) ON DELETE CASCADE,
  invited_by bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  role varchar(20) NOT NULL CHECK (role IN ('OPERATOR', 'VIEWER')),
  code_hash varchar(64) NOT NULL UNIQUE,
  expires_at timestamptz NOT NULL,
  accepted_by bigint REFERENCES users (id) ON DELETE SET NULL,
  accepted_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX ON controller_invites (controller_device_id);
