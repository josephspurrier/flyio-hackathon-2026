# Backlog

Follow-on work, by feature, highest value first within each. When an item
ships, delete it here and record it in [decisions](../decisions/README.md)
(a new ADR, or a line in an existing one's Evidence).

Each item names its first concrete step.

## Workers, Leader and projects ([ADR 0010](../decisions/0010-workers-leader-projects.md))

- [ ] **View past sessions of a worker or a Leader.** `/clear` keeps the
  old session behind a marker (a `clear` post in the project's `leader`,
  a `clear` line in the worker's log) but nothing shows it. Add
  `GET /api/projects/{id}/leader?session=N` and
  `GET /api/workers/{name}?session=N` that split at the markers, and a
  "Past sessions" list (date and first message) in the Leader's and the
  worker's menus that opens one read-only. The worker log is cut back to
  its newest 400 lines past 1 MB (`wlogMax`), so old sessions can vanish:
  keep them in their own files, or mirror them to the bucket, first.
  More slash commands to follow the same path: `/model`,
  `/compact` (summarize the session into one post instead of dropping it).

- [ ] **Recover from a declined reply in one click.** A refusal now shows
  its category and saves nothing, but the cause may still sit in the
  history (as `reasoning_extraction` did in a worker's ticket notes,
  2026-11-25). Add a "Retry without history" action to the error that
  resends the message alone, and opt the chat into the server-side
  fallback (`fallbacks: "default"`, beta `server-side-fallback-2026-07-01`)
  for the `cyber` and `frontier_llm` categories, which it retries on
  another model. Log each refusal's category to the usage records first to
  see how often each happens.

- [ ] **Show the Leader's tool rounds while they run.** A Leader turn that
  plans tickets before it writes shows only "thinking" for up to 7 s
  (measured 2026-11-24), then chips as each tool finishes. Stream
  `tool_use` block starts as an `action` with "Creating a ticket..." and
  replace it when the tool returns; measure with `leader_bench.py` (first
  text and first chip) on a planning message.
- [ ] **Let the hub sleep while workers run.** The hub holds itself up
  (`hub-workers`) to read each busy worker's outbox every 2 s. Have the
  worker POST its events to the hub's URL instead (a request wakes it),
  and drop the hold; measure the hub's wake time from "warm" and from
  "cold" first (`sprite info -s hackathon`, then one timed request).
- [x] **Skip idle workers' outboxes.** `tick` read every ready worker on a
  project each 2 s, and after a deploy updated each idle one's program.
  A read does not wake a paused ("warm") worker, but it does wake a cold
  one: opening the page woke the hub, and its read woke the worker
  (2026-11-25). Now `tick` reads only a worker with a ticket or a chat,
  and the program update waits until a ticket is given to it.
- [ ] **Stream a worker's chat reply.** Today the page polls the worker
  every second and shows the answer once its lines land in the outbox
  (2 s hub poll). Read `services/worker/logs` or a streamed outbox while a
  chat waits and push `text` lines to the page as they come; measure the
  time to first reply text before and after with a FAKE worker that
  sleeps between events.
- [ ] **Answer a chat between a ticket's rounds.** A chat sent during a
  ticket waits for the whole ticket. The worker could check its inbox for
  `chat` messages between model rounds and answer them from a second,
  read-only tool set; try it in `worker.go`'s ticket loop with a test that
  sends a chat mid-ticket in `TestWorkerChat`.
- [ ] **Network policy:** a worker's outbound traffic limited to GitHub and
  the gateway. First step: read the Sprites API's network policy route and
  try it on a throwaway `worker-test`.
- [ ] **Let a blocked worker move on.** A worker waiting on a decision
  holds its ticket, so in continuous mode it takes nothing else until the
  answer. The worker is free already (the question saved its state), so
  the hub could hand it the next ticket and queue the answer behind it:
  change `assign` in `workers.go` to skip only workers whose ticket is
  `in_progress`, and extend `TestWorkersEndToEnd`.
- [ ] **Drag a card onto a worker** (a worker dot in the header, or a
  per-worker lane) to assign it: drag and drop reorders and moves between
  columns now (`dragPress` in `web/projects.js`), assignment is still the
  panel's menu.
- [ ] **Stop from the board:** a Stop button in the ticket panel for an
  in-progress ticket, calling `POST /api/workers/{name}/stop` for its
  assignee, so you need not open the worker page.
- [ ] **Resume button on the Stopped card:** one click sends "continue" as
  a resume, for a user who does not think to type it.
- [ ] **Bound a resumed run's context:** a long ticket stopped and resumed
  several times grows `state/<ticket>.json` without limit; clip old tool
  results the way `noteTicket` clips steps.
- [ ] **A bigger live run:** a 3 to 5 ticket project (a small web game) on
  both workers in continuous mode, recording Leader turns, ticket times and
  any send-backs into the ADR's Evidence.
- [ ] **Live log follow** if the 2 s poll feels slow on the board:
  `services/worker/logs?duration=30s` in a loop, the outbox poll kept for
  catch-up.

## Backup (Tigris mirror)

- [ ] **Test an outage.** Start a server on 8092 on the Sprite with
  `MIRROR_URL` pointing at a bucket that does not exist, send a turn, and
  check that Settings says it cannot reach Tigris and the file stays
  pending.
- [ ] **Rehearse a full rebuild from a snapshot.**
  `npx -y @tigrisdata/cli forks create sprite-agent-data-416081 demo-restore`,
  then a server on an empty `DATA_DIR` pointed at the fork.
- [ ] **Deletes that survive a crash.** Write pending deletes to
  `data/mirror-pending` and replay them at start, with a test that stops
  the server between a delete and its upload.

## Voice latency

- [ ] **Record low against medium effort.** Run `effort_ab.py` on the
  Sprite and write the result into [ADR 0004](../decisions/0004-model-sonnet-low-effort.md).
- [ ] **20-turn A/B of Haiku against Sonnet** with `bench.sh`, to settle
  the default with numbers that hold (5 and 10 turns so far).
- [ ] **Synthesize the first chunk before the sentence ends.** Measure
  how long Deepgram takes on 3-word against 8-word chunks (`tts_ab.py`) to
  see whether a smaller first chunk is worth it.

## Agent tools

- [ ] **Run code on the Sprite.** A tool that runs a short Python or shell
  snippet in a scratch folder for math, dates and conversions, as an
  unprivileged user with a timeout and an output cap (so it cannot read
  `users.txt`). The most Sprites-native demo.
- [ ] **Reminders that reach you.** Pushover or AgentMail through the
  gateway ("remind me in 10 minutes", "email me that recipe"). Check
  `curl -s https://api.sprites.dev/v1/gateway/list` for what is available.
- [ ] **A time tool**, or the user's local time in the dated prompt line,
  so it never guesses the hour.

## Settings ([ADR 0011](../decisions/0011-settings-page.md))

- [ ] **Show a worker's real Sprite state.** The sidebar's green dot is
  the hub's record (ready, on, this project), not the Sprite's: a worker
  waiting for tickets is paused ("warm") and still shows green. Add
  `status(ctx, name)` to `spritesAPI` (`GET /v1/sprites/<name>`, which
  does not wake it), cache it 30 s in `listWorkers`, and draw a paused
  worker as a hollow dot, "asleep".
- [x] **A Voice tab:** the voice and speed per user (`settings.Voice`,
  `settings.Speed`); talk-over stays per device, in the same tab.
- [x] **Conversations' model and effort** per user (Model tab).
- [x] **Leader and worker model and effort**, per project and per worker
  (the composer's model chip), and per conversation too.
- [ ] **A per-user default for Leaders and workers** in the Model tab, so a
  new project or worker starts on it instead of the hub's `MODEL`.
- [ ] **Export or delete my data:** a zip of conversations, memory,
  projects and settings; delete all of it with a typed confirmation.
- [x] **Usage:** turns, tokens and estimated cost today and for 7 days,
  with personal daily turn and dollar limits.
- [ ] **Worker input tokens in Usage:** a worker reports only output
  tokens (`worker.Event.Tokens`); add `In`, `CacheRead`, `CacheWrite` to
  the event in `worker/` and pass them to `usage.add` in `workers.go`, so
  a worker's estimated cost is real.
- [ ] **A cost limit that also pauses workers mid-ticket:** today a
  worker already on a ticket finishes it. Check `a.usage` in the driver's
  loop before each `next` and stop the ticket with a note.

## Memory

- [ ] **Re-run `memcheck.sh` on Haiku** if the default model changes.
- [ ] **Edit a fact in place** on the Memory page (today: delete and add).

## Judging and submission

- [ ] **Make the URL public** when the owner decides:
  `sprite url update -s hackathon --auth public`.
- [ ] **Judge logins**: one `name:password` per judge in `users.txt`, then
  `make service`.
- [ ] **A short demo recording**: a spoken question, a web search, a
  memory saved and recalled in a new conversation, and the Backup line.
- [ ] **Submission write-up** from the README and these ADRs, before
  midnight PST on Nov 29.
