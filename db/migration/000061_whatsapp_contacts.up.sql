-- A user's WhatsApp number for critical alerts. It only receives alerts
-- once the user proved it is theirs with a code sent to it, and while
-- enabled stays true.
CREATE TABLE whatsapp_contacts (
  user_id bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  phone varchar(20) NOT NULL,
  enabled boolean NOT NULL DEFAULT false,
  verified_at timestamptz,
  code_hash varchar(64),
  code_expires_at timestamptz,
  code_attempts integer NOT NULL DEFAULT 0,
  updated_at timestamptz NOT NULL DEFAULT now()
);
