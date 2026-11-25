# 0007. Memory: every fact in the prompt, saved with remember and forget tools

- Status: Accepted
- Date: 2026-11-24
- Code: `memory.go`, `brain.go`, `memcheck.sh`

## Context

The agent should remember a judge across conversations ("I live in
Denver") without making every turn slower.

## Decision

- All of a user's facts go into the system prompt of each turn, after the
  cache breakpoint, so recalling costs no tool call and the cached prompt
  stays the same.
- Claude saves and forgets with two client tools, `remember` and `forget`.
- A tool call made after the reply is written ends the turn: a second
  round only added "Saved." or repeated the call, costing up to 3 s. Only
  a call made before any text gets a second round.
- At most 100 facts of 200 characters (about 5k tokens at most). Duplicates
  are kept once.
- The Memory page (`#/memory`, from the sidebar) lists, adds and deletes facts; replies show a
  "Remembered" chip, saved with the message and redrawn on reopen.

## Evidence

`memcheck.sh` on the Sprite, 2026-11-24, Sonnet 5.5, `TRIES=2`: 40 of 40
right (8 things worth keeping saved, 12 questions, moods and one-off plans
not saved).
