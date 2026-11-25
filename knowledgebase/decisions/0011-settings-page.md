# 0011. Settings: one JSON file per user, prompts that follow the built-in ones

- Status: Accepted
- Date: 2026-11-25
- Code: `settings.go`, `web/settings.js`, `web/theme.js`, `brain.go`, `leader.go`, `workers.go`, `worker/worker.go`

## Context

The user wanted to change their display name, time zone, theme (system,
light or dark), the accent color (purple until now) and each of the four
system prompts, from a page opened by their name at the bottom of the
sidebar. Memory was a dialog; it became a tab of the same page, then its
own page (`#/memory`, the sidebar's Memory button) without the tabs, since
the sidebar already opens it. Later: the voice moved in from the
composer's menu, conversations got a model and effort, and Usage with
daily limits was added.

## Decision

- **Storage:** `data/settings/<userHash>.json`, keyed by the owner hash
  projects and workers use, so the Leader and the workers' driver find a
  user's prompts without a login name. Mirrored to Tigris like memory.
  `GET /api/settings` returns the settings, the login and the four
  built-in prompts; `POST` takes the whole object back (the page always
  sends all of it), validates it and returns it normalized.
- **Empty means default.** A prompt saved identical to its built-in one is
  stored empty, so a user who never changed a prompt gets later
  improvements to it. Reset puts the built-in one back by saving empty.
- **Where each prompt goes:** Conversations: `brain.go`'s system prompt
  (the turn's time, the user's name and memories stay in the second
  block). Leader: `leaderPrompt`, per turn. Workers: the hub puts the
  owner's prompt in each inbox message's `system` (the chat prompt on a
  chat, the ticket prompt otherwise); the worker uses it when set. An
  older worker binary ignores the field and keeps its built-in prompt.
  Nothing restarts: the next turn or message uses the new prompt.
- **Time zone:** the saved one wins over the browser's `X-Timezone`.
- **Theme without a flash:** `web/theme.js` runs in `<head>` before paint
  from a `localStorage` copy (`appearance`), setting `data-theme` and
  `--accent-base`; `--accent` and `--accent-soft` are mixed from it with
  `color-mix`. The server copy reaches other devices on the next load.
- **Voice tab:** the voice and speed are saved to the account and used
  for every reply read aloud (conversations, Leaders, worker chats); the
  server picks the query's (a preview), then Settings, then the hub's. A
  browser's old `localStorage` voice and speed are moved into Settings
  once. Changing them plays nothing: a Play button reads a sample (and
  becomes Stop while it plays). The chat's gear menu links here, naming
  the voice and speed in use. The top bar's status pill sits left of the
  tabs, so showing it never shifts them. "Let me talk over it" stays per device: it depends on whether you
  wear headphones there.
- **Model tab:** conversations only (Haiku, Sonnet, Opus 5.5, or the
  hub's `MODEL`), effort low to high (or the hub's `EFFORT`). Effort stops
  at high because xhigh and max return 400 on some of these models without
  thinking settings this code does not send. It is the default for
  conversations; Leaders and workers default to the hub's model.
- **One chat, Leader or worker:** a chip under the composer (`#pick`,
  `web/settings.js`) sets a model and effort on just that thing
  (`modelPick`, embedded in `conversation`, `project` and `workerRec`).
  A conversation's falls back to Settings, then the hub; a Leader's and a
  worker's to the hub. A new chat has no id until its first message, so
  the pick waits in `convPick` and rides on that `/api/turn` as
  `?model=&effort=`. A worker's travels on each inbox `worker.Message`
  (`Model`, `Effort`), like the prompt, so no restart or redeploy is
  needed and a ticket already running keeps the model it started with.
- **Usage tab:** `usage.go` keeps turns and tokens per user, UTC day,
  source (chat, leader, worker) and model in `data/usage/<owner>.json`,
  31 days, mirrored. It replaced `auth.go`'s in-memory count, which a
  restart reset. Cost is an estimate from a price table (list prices on
  2026-11-25; web searches at $10 per 1000), not a bill; workers report
  only output tokens. Personal limits: turns (at most the hub's
  `TURN_LIMIT`) and estimated dollars a day, checked when a turn starts,
  so a worker already on a ticket finishes it.
- **Search:** Board and Decisions each have a search box that filters as
  you type (every word must appear, any order, any case; Escape clears),
  with "N of M" counts. A search belongs to its project and is cleared on
  switching.

## Evidence

- `go test`: `TestUsageLimits` (turn and cost limits, kept across a
  restart, per owner), `TestUsageCost` (the price table, a dated model id,
  an unpriced one), `TestSettingsVoiceModelLimits`, `TestSettingsCheck` (defaults blanked, bad zone, theme and
  color refused), `TestWorkerPrompt` (a chat carries the chat prompt, a
  ticket the ticket prompt, another owner neither).
- `make smoke`: the name opens Settings; dark theme and blue apply and
  save; a prompt saves; voice and speed save to the account; model and
  effort save; Usage shows today's rows and 7 days; a turn limit gives a
  429; Memory is its own page, not a tab; board and decision
  search narrow as you type and Escape clears.

## Consequences

- A user's prompt replaces the whole built-in one, rules included: a
  Leader prompt that drops the tool rules makes a worse Leader. The page
  shows the built-in text to edit from, and Reset.
- Talk-over is still per browser (localStorage), on purpose.
- The price table must be updated by hand when list prices change.
