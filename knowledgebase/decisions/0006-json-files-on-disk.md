# 0006. Store conversations and memory as JSON files on the Sprite's disk

- Status: Accepted
- Date: 2026-11-24
- Code: `store.go`, `memory.go`

## Context

Each judge has a handful of conversations and a few facts. A Sprite's disk
persists across restarts, deploys and cold boots.

## Decision

- `data/conversations/<user hash>/<id>.json` and
  `data/memory/<user hash>.json`. The user hash is the first 8 bytes of
  sha256(name), in hex, so names never appear in paths.
- Writes go to a temporary file and are renamed into place, so a crash
  cannot leave half a file. Files are 0600, folders 0700.
- IDs from URLs are checked against a pattern so they cannot name another
  file.
- Claude sees the last 30 messages of a conversation; the file keeps
  everything.

## Consequences

- No database to run, and reads cost nothing on a turn's path.
- Losing the Sprite loses the data, which led to the backup in
  [0009](0009-tigris-background-mirror.md).
- Postgres or Redis would add a network round trip to every turn for no
  benefit at this size.
