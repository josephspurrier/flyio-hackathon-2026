# 0009. Back up to Tigris in the background, with the disk as the source of truth

- Status: Accepted
- Date: 2026-11-24
- Code: `mirror.go`, `mirror_test.go`, `main.go`, `GET /api/mirror`

## Context

The data lives only on the Sprite's disk ([0006](0006-json-files-on-disk.md)).
The storage on offer was Managed Postgres, Tigris and Upstash Redis.
Reading and writing the store directly would put a network round trip on
every turn.

## Decision

Mirror the files to a private Tigris bucket through the gateway:

- A write marks its file and returns. About a second later one upload
  sends it (several writes to the same file become one). Uploads run 8 at
  a time; failures retry every 30 s; stopping the service sends whatever
  is left.
- At start the server downloads what only the bucket has (8 at a time) and
  uploads what only the disk has, or what differs in size.
- Only `conversations/` and `memory/` are copied; the session key and TLS
  files stay on the disk.
- The bucket has snapshots and soft delete (7 days) as its own undo.
- Settings shows a Backup line from `GET /api/mirror`: last in sync, files
  waiting, or failing. It says "failing", not the error, because errors
  carry the gateway URL and its connection ID.

## Evidence (on the Sprite, 2026-11-24)

- The 9 existing files went up at the first start, byte for byte.
- A server on an empty `DATA_DIR` got all 9 back, identical to the live
  ones.
- 10 bench turns' writes and deletes reached the bucket within a few
  seconds. Each gateway call takes 0.2 to 0.3 s, off the turn's path.
- `to first audio` over 10 Sonnet turns: median 3.2 s without, 3.3 s with,
  inside Sonnet's spread (2.0 to 4.9 s).
- `TestMirrorParallel`: 50 files with 20 ms per call take about 0.3 s, not
  1 s.
- Snapshot `1795561214620814720` taken with the 9 files then live.

## Consequences

- Losing the disk loses at most the last second of writes.
- A delete that had not synced before a crash comes back at the next
  start (in the [backlog](../backlog/backlog.md)).
