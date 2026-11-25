# 0008. Logins: shared passwords, signed cookies, per-day limits

- Status: Accepted
- Date: 2026-11-24
- Code: `auth.go`, `config.go`

## Context

The link goes to judges outside the account, and every turn spends
Deepgram and Anthropic credit.

## Decision

- Logins are `name:password` pairs from `USERS` or `USERS_FILE`, checked in
  constant time per entry.
- The session cookie is `name|expiry|signature` (14 days), signed with a
  key kept in `DATA_DIR`, so restarts and cold boots keep people signed in.
  Nothing is stored server-side, and a login removed from the file stops
  working at once.
- `SameSite=Strict`: only this page calls the API, which closes off CSRF.
- 10 failed logins per address per 15 minutes, using the address the
  Sprite proxy appended (earlier forwarded-for entries could be forged).
- `TURN_LIMIT` turns per user per day (200), counted in `data/usage` so a restart keeps the count; a user may set a lower limit and a dollar limit in Settings ([ADR 0011](0011-settings-page.md)).

## Consequences

No sign-up flow. Adding a judge is a line in `users.txt` and a restart.
