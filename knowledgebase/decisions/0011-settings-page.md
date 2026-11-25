# 0011. Settings: one JSON file per user, prompts that follow the built-in ones

- Status: Accepted
- Date: 2026-11-25
- Code: `settings.go`, `web/settings.js`, `web/theme.js`, `brain.go`, `leader.go`, `workers.go`, `worker/worker.go`

## Context

The user wanted to change their display name, time zone, theme (system,
light or dark), the accent color (purple until now) and each of the four
system prompts, from a page opened by their name at the bottom of the
sidebar. Memory was a dialog; it became a tab of the same page.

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
- **Search:** Board and Decisions each have a search box that filters as
  you type (every word must appear, any order, any case; Escape clears),
  with "N of M" counts. A search belongs to its project and is cleared on
  switching.

## Evidence

- `go test`: `TestSettingsCheck` (defaults blanked, bad zone, theme and
  color refused), `TestWorkerPrompt` (a chat carries the chat prompt, a
  ticket the ticket prompt, another owner neither).
- `make smoke`: the name opens Settings; dark theme and blue apply and
  save; a prompt saves; Memory is a tab, not a dialog; board and decision
  search narrow as you type and Escape clears.

## Consequences

- A user's prompt replaces the whole built-in one, rules included: a
  Leader prompt that drops the tool rules makes a worse Leader. The page
  shows the built-in text to edit from, and Reset.
- Voice, speed and talk-over are still per browser (localStorage), not in
  Settings.
