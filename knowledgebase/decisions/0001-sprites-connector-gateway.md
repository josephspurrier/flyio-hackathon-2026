# 0001. Reach every service through the Sprites connector gateway

- Status: Accepted
- Date: 2026-11-24
- Code: `brain.go` (client setup), `speech.go`, `mirror.go`, `Makefile` (`SERVICE_ENV`)

## Context

The agent calls Anthropic, Deepgram and Tigris. The link is handed to judges
outside the account, and the repo may be shown to them, so keys must not
live on the Sprite or in the repo.

## Decision

Call each service at `https://api.sprites.dev/v1/gateway/<provider>/<connection id>/...`.
The gateway identifies the Sprite and attaches the key. The server holds no
keys; the connection IDs live in the git-ignored `sprite.mk`.

The Anthropic Go SDK refuses to send without credentials, so it gets a
placeholder key and the header is stripped before the request leaves.

## Consequences

- No secrets on the Sprite: a leaked disk or repo exposes no key.
- Connections are made in the dashboard only; there is no API or CLI for it.
- Gateway calls only work from inside the Sprite (`sprite api` returns 404
  for them), so tools that measure the services run on the Sprite.
- The gateway forwards plain HTTP requests only: no WebSocket streaming
  for Deepgram, which shaped [0002](0002-request-per-turn-pipeline.md).
- Tigris through the gateway is path style and unsigned. A bucket listing
  must be `<bucket>?list-type=2`; `<bucket>/?...` is refused with
  "unsupported request for this connector".
