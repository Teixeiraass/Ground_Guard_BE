# Security

## Reporting a vulnerability

Please do not open a public issue. Write to **contato@groundguard.com** with
what you found, how to reproduce it and what it allows. You will get an
answer within 5 working days. Please give us a reasonable time to fix it
before disclosing.

## How the system is protected

**Accounts and sessions**
- Passwords: bcrypt, 8 characters to 72 bytes. Login and signup do not
  reveal whether an email is registered.
- Tokens are PASETO v2, typed (access or refresh) and bound to a session.
  Refresh tokens are single use and stored hashed; a spent token used again
  later closes every session of the account.
- Logout, a password change or reset, a ban and account deletion revoke
  access at once, not when the token expires.

**Devices**
- Every sensor and controller has its own broker account (username = client
  id = hardware UID), restricted to its own topics. No anonymous access;
  devices connect over TLS.
- Claiming a controller needs a proof of possession handed over an
  encrypted BLE session keyed by the code on the device's label.
- Firmware updates are signed offline over version, hash and size. The API
  holds only the public key; controllers refuse unsigned or older images.

**API**
- Rate limits per IP and per account; request bodies bounded; a deadline on
  every request; multi-step changes run in database transactions.
- Access logs never contain query strings or path secrets.
- The container image carries no configuration and runs unprivileged.

## Operating it safely

- Every secret comes from the environment (see `app.env.example`). Nothing
  secret is committed; `keys/`, `mqtt/certs/` and `mqtt/state/` are ignored.
- Set `TRUSTED_PROXIES` behind a reverse proxy and `GIN_MODE=release`.
- Keep the firmware signing private key and the broker CA key off the
  server.
- `GET /healthz` (process up) and `GET /readyz` (database reachable) are
  meant for the orchestrator.
