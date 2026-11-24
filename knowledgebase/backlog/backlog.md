# Backlog

Follow-on work, by feature, highest value first within each. When an item
ships, delete it here and record it in [decisions](../decisions/README.md)
(a new ADR, or a line in an existing one's Evidence).

Each item names its first concrete step.

## Workers, Leader and projects ([ADR 0010](../decisions/0010-workers-leader-projects.md))

- [ ] **Connect GitHub** in the Sprites dashboard (owner), with an account
  or org made for the workers.
- [ ] **Spike the GitHub gateway:** `curl -s <gateway>/github/<conn>/user`
  from the Sprite, then a branch and a commit on a throwaway repo, then
  `git push` through it.
- [x] **Spike creating a worker** (done 2026-11-24, see the ADR): a Sprites token on `hackathon` creates
  and destroys `worker-test`; time it.
- [ ] **Spike worker to hub:** a worker Sprite reaching the hub's private
  URL with a worker token.
- [ ] **Store:** projects, tickets, decisions and workers as JSON under
  `data/`, mirrored like the rest, with tests.
- [ ] **Leader:** a persistent conversation per project with ticket and
  decision tools.
- [ ] **Worker:** the tool loop (bash, read, write, edit, glob, grep), the
  long poll, off, single and continuous modes, pull requests.
- [ ] **UI:** projects, tickets by status, the Decisions badge and
  threads, the two worker slots with their modes.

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

## Memory

- [ ] **Re-run `memcheck.sh` on Haiku** if the default model changes.
- [ ] **Edit a fact in place** in the Memory panel (today: delete and add).

## Judging and submission

- [ ] **Make the URL public** when the owner decides:
  `sprite url update -s hackathon --auth public`.
- [ ] **Judge logins**: one `name:password` per judge in `users.txt`, then
  `make service`.
- [ ] **A short demo recording**: a spoken question, a web search, a
  memory saved and recalled in a new conversation, and the Backup line.
- [ ] **Submission write-up** from the README and these ADRs, before
  midnight PST on Nov 29.
