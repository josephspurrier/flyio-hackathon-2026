# Decisions

Architecture decision records: one file per decision, numbered in order,
never renumbered. Each says what was decided, why, what it was measured
against, and what it costs. A decision that is replaced stays, with
`Status: Superseded by NNNN`.

## Completed features

| Feature | Shipped | Decision |
|---|---|---|
| Keys held by the Sprites gateway | 2026-11-24 | [0001](0001-sprites-connector-gateway.md) |
| Voice turn: browser VAD, WAV up, NDJSON down | 2026-11-24 | [0002](0002-request-per-turn-pipeline.md) |
| Speak sooner: early first chunk, fast voice | 2026-11-24 | [0003](0003-speak-sooner.md) |
| Sonnet 5.5 at low effort | 2026-11-24 | [0004](0004-model-sonnet-low-effort.md) |
| Web search | 2026-11-24 | [0005](0005-anthropic-web-search.md) |
| Saved conversations (chat UI, sidebar) | 2026-11-24 | [0006](0006-json-files-on-disk.md) |
| Memory and the Memory panel | 2026-11-24 | [0007](0007-memory-in-the-prompt.md) |
| Judge logins and limits | 2026-11-24 | [0008](0008-logins-and-limits.md) |
| Tigris backup and the Backup status | 2026-11-24 | [0009](0009-tigris-background-mirror.md) |
| Projects, the Leader and Sprite workers | 2026-11-24 | [0010](0010-workers-leader-projects.md) |
| Settings (name, time zone, theme, color, prompts, memory) and search | 2026-11-25 | [0011](0011-settings-page.md) |

Smaller features without a decision of their own: mute mic and agent, stop
button, read-aloud button, voice picker (41 Aura-2 voices) and speed, per
reply timings.

## Template

```markdown
# NNNN. Title in the imperative

- Status: Proposed | Accepted | Superseded by NNNN
- Date: YYYY-MM-DD
- Code: the files it lives in

## Context
What forced a choice.

## Decision
What we do, specifically enough to check the code against.

## Evidence
What was measured, where, when, with n.

## Consequences
What it costs, what it rules out, what to watch.
```
