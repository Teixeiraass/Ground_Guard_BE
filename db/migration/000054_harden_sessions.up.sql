-- Refresh tokens rotate: each use blocks the session it came from and
-- starts a new one. rotated_at marks sessions blocked that way, so a later
-- reuse of the old token can be told apart from a logout and treated as a
-- sign the token was stolen.
ALTER TABLE sessions ADD COLUMN rotated_at timestamptz;

-- refresh_token now stores a SHA-256 of the token instead of the token, so
-- a database leak no longer hands out working sessions. Existing rows hold
-- raw tokens signed with the old key; none of them can be valid anymore.
UPDATE sessions SET is_blocked = true WHERE is_blocked = false;
UPDATE sessions SET refresh_token = '';
