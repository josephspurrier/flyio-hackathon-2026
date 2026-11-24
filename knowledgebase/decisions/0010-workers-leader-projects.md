# 0010. Projects, a Leader and Sprite workers that build software

- Status: Proposed
- Date: 2026-11-24
- Code: not started

## Context

The agent should build software, not only talk: a user describes work, it
is split into tickets, and workers write the code. The Anthropic SDK has no
bus between agents (the Messages API keeps no state between calls), and no
SDK models projects, tickets or decisions, so that is our own state.

## Decision

- **Projects** hold tickets and decisions. A ticket is `backlog`, `ready`,
  `in progress`, `blocked`, `review` or `done`, with an assignee.
- **Workers** are Sprites, one per worker, created on demand by the hub,
  at most **2 per user** (hard-coded). Each is off, or on in **single**
  (one ticket, then off) or **continuous** mode (keeps taking tickets
  assigned to it).
- **Worker brain (option A):** our own tool loop with the Go SDK
  (Messages API through the Anthropic gateway), with tools for bash, read,
  write, edit, glob and grep in the worker's folder. Chosen over Managed
  Agents with a self-hosted sandbox (needs an environment key per worker,
  gateway support unverified) and Claude Code on the Sprite (not the SDK,
  harder to show in the UI).
- **The Leader** is a persistent Claude conversation per project, on the
  hub. Every event (a decision answered, a ticket finished, a question
  from a worker) starts one Leader turn; its tools create tickets, assign
  them, set status and ask questions.
- **Decisions** are threads under a project, shown with a count badge of
  those waiting on the user. A worker that is stuck asks one, and its
  ticket is blocked. The user answers; the Leader reviews, either asks a
  follow-up in the same thread or resolves it, and unblocks or reassigns.
- **Review:** a finished ticket goes to the Leader for review (`review`),
  which moves it to `done` or back to the worker with notes.
- **Code goes to GitHub**, to one demo repo,
  `josephspurrier/flyio-hackathon-worker-repo`, with a fine-grained
  personal access token limited to it (Contents and Pull requests read and
  write). Workers may push to `main` or open a pull request per ticket.
- **The hub is the bus, and it drives the workers** through the Sprites
  API with its own Sprites token, through files and a service on each
  worker:
  - The worker program runs as a Sprites **service** (`worker`) while the
    worker is on; stopping the service is off. It keeps running whether or
    not the hub is connected.
  - The hub hands over a ticket by writing `inbox/<ticket>.json` with
    `fs/write`. The worker appends its events (progress, tool calls, a
    question, done) as JSON lines to `outbox/<ticket>.jsonl` and to
    stdout.
  - The hub follows the service log (`services/worker/logs?duration=`) for
    live updates and, after a restart, catches up by reading the outbox
    with `fs/read` from the last line it stored. Nothing is lost when the
    hub restarts or redeploys.
  - A question is a `question` event; the ticket is blocked and the worker
    waits (single) or moves on (continuous). The answer is another inbox
    file.
  - Workers never call the hub and hold no hub credential.
  (Chosen over workers polling a public hub, and over one exec per ticket:
  see the spikes below.)

## Exceptions to [0001](0001-sprites-connector-gateway.md)

- Creating Sprites needs a **Sprites API token** on the hub (there is no
  Sprites connector, and Sprites has no secrets store: a service's
  environment is part of its definition). It lives in
  `~/voice/sprites.token` on the hub Sprite, mode 0600, named by
  `SPRITES_TOKEN_FILE`, and is used only to create and destroy Sprites
  named `worker-<user hash>-<n>`. It is outside `data/`, so it is never
  mirrored, and never in the repo, `sprite.mk` or the service definition.
- Nothing on the hub can read it out: the page is served from the binary,
  disk reads are limited to fixed files and pattern-checked IDs, and the
  hub's Claude (chat and Leader) has **no file or shell tools**. Those
  tools exist only on worker Sprites, which never hold the token. Keep it
  that way: a Leader with bash could read the token.
- **A GitHub token** instead of the GitHub connector, whose default scopes
  (`repo`, `read:org`) reach every repo the account can see. The token is
  in `~/voice/github.token` on the hub (0600, `GITHUB_TOKEN_FILE`), copied
  to each worker when it is created, and used only through a git
  credential helper and the API's `Authorization` header, never in a URL.
  A worker runs bash, so it can read the token; accepted because it reaches
  one repo and expires 2026-12-24.

## To verify before building

- ~~GitHub access~~ Verified 2026-11-24 from `hackathon`: the token reads
  the demo repo and gets 404 on any other; `git push` to `main` (1.2 s),
  a branch push, opening and closing a pull request through the API, and
  deleting the branch all worked.
- ~~That a Sprites token can create and destroy a Sprite from inside
  `hackathon`~~ Verified 2026-11-24: with `Authorization: Bearer <token>`,
  `POST /v1/sprites {"name":"worker-test"}` returned 201 in 0.2-0.3 s, the
  first `POST /v1/sprites/worker-test/exec` (cold start included) 200 in
  0.1 s, `DELETE /v1/sprites/worker-test` 204 in 0.2-0.3 s. A new Sprite has
  8 CPUs, 16 GB, 99 GB disk, and `claude`, `go`, `git`, `python3`, `node`
  already installed. The token sees the whole org (it listed `hackathon`),
  so the `worker-` name check in our code is the only fence.
- ~~How a worker reaches the hub~~ Spiked 2026-11-24 from a fresh
  `worker-test`: the hub's private URL answers 302 to the Sprites sign-in
  page, and there is no private network between Sprites (`hackathon` and
  `hackathon.internal` do not resolve). A Sprites token as `Bearer` does
  get through to the app, but that token is org-wide (it can delete
  `hackathon`), so it never goes on a worker. Exec, by contrast, streams
  output live (three 1 s ticks arrived over 3.06 s) and the API also has
  `fs/read`, `fs/write`, services and a per-Sprite network policy, so the
  hub drives the workers instead. A public hub URL would also work (the
  app has its own logins) but the URL stays private for now.
- ~~If the hub restarts mid-ticket~~ Spiked 2026-11-24 on `worker-test`:
  - **One exec per ticket fails.** A 30 s exec whose client was killed
    after 5 s stopped about 4 s later (9 ticks of 30), and the exec list
    was empty, so there was nothing to re-attach to. A `setsid nohup`
    child of an exec was killed when the exec returned.
  - **A service survives.** A service started with `PUT
    services/ticket` kept writing with no connection open (13, 25, then 47
    lines at 8, 20 and 45 s), its log was readable afterwards with `logs?lines=`,
    and `GET services/ticket` showed it running. A service is restarted
    when it exits (`restart_count` 1, so the 40-line loop wrote 47), so the
    worker program is a long-running daemon, not a per-ticket script.
  - A public hub with workers polling it would also survive restarts; it
    was not chosen because the API path needs no new public routes and no
    credential on the worker.
- ~~The inbox and outbox~~ Spiked 2026-11-24 on `worker-test` with a
  shell stand-in for the worker service:
  - `PUT fs/write?path=...&mkdir=true` (raw bytes) then `POST fs/rename`
    (`{"source","dest"}`) hands over a ticket atomically; the worker never
    sees a half-written file.
  - Ticket written to its `done` event read back with `fs/read`: 1076 ms,
    of which 900 ms was the stand-in's own sleeps (about 200 ms of API and
    polling).
  - `fs/read` honours `Range: bytes=<n>-` (206), so the hub catches up from
    the byte offset it last stored, not the whole file.
  - Live follow works with a Go-style duration: `services/worker/logs?
    lines=1&duration=4s` stayed open 4.07 s and streamed each tick as it
    was written. A bare number (`4`, `4000`) returns at once. The hub
    re-opens the follow in a loop and uses the outbox for anything missed.
- The network policy: limiting each worker's outbound traffic to GitHub
  and the gateway.
