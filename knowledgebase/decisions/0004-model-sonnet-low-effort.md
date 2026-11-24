# 0004. Brain: Claude Sonnet 5.5 at low effort

- Status: Accepted
- Date: 2026-11-24
- Code: `config.go` (`MODEL`, `EFFORT`), `brain.go`

## Context

A voice turn waits on Claude's first sentence, so time to first text is
most of the latency. Answer quality and tool use (search, memory) matter
for judges.

## Decision

`claude-sonnet-5-5` with `effort: low`, streamed through the Anthropic Go
SDK. Sonnet runs at high effort when none is given, so `EFFORT=low` is set
explicitly.

## Alternatives measured on the Sprite

| Model | To first audio | Note |
|---|---|---|
| Haiku 5.5 | about 2.2 to 4.1 s | Fastest; `MODEL=claude-haiku-5-5`. |
| Sonnet 5.5, low | 2.6 to 4.7 s (5 turns); median 3.2 s over 10 | Chosen: better answers and tool judgment for about 1 s more. |
| Opus 5.5, low | 4.7 to 5 s | Too slow for voice. |

## Open

Low against medium effort was set up (`effort_ab.py`) but its result was
not recorded. It is in the [backlog](../backlog/backlog.md).
