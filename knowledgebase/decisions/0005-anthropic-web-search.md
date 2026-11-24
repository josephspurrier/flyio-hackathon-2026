# 0005. Web search: Anthropic's server tool, basic version, once per turn

- Status: Accepted
- Date: 2026-11-24
- Code: `brain.go`, `search_ab.py`

## Context

Current questions (weather, news, versions) need the web. Options were
Anthropic's built-in `web_search` (two versions) or a search connector
(Exa, Kagi, Tavily, Linkup) called as our own tool.

## Decision

`web_search_20250305` with `max_uses: 1`. Anthropic runs the search inside
the same request, so there is no tool loop or extra round trip here.

- Claude says "Let me check." first, and the server ends that text with a
  newline when the search starts, so the sentence cutter speaks it at once
  instead of holding it until the search is over.
- The page sends its time zone; it sets the search location and a dated
  line after the cached prompt.
- History keeps only the spoken text. Search results are about 14k tokens,
  and carrying them would slow every later turn.

## Evidence (on the Sprite)

- Sonnet, 10 questions (`search_ab.py`): `20250305` reached the answer in
  3.3 s at the median and got every one right; `20260209` (dynamic
  filtering) took 6.8 s and answered several from stale pages.
- Haiku, 3 questions: 2.7 to 3.7 s and 3 of 3 right, against 3.1 to 10.6 s
  and 1 of 3.
- A search connector was estimated at 3 to 4.5 s (a model round, the
  search, another round), cheaper per search ($5 against $10 per 1,000)
  but not measured.

## Consequences

A search turn has 2 to 4 s of silence after "Let me check." Each search
costs about $0.01 plus about 14k input tokens.
