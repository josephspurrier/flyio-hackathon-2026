# 0003. Speak sooner: cut the first chunk early, fast voice, no smart_format

- Status: Accepted
- Date: 2026-11-24
- Code: `sentences.go`, `speech.go`, `systemPrompt` in `brain.go`

## Context

With one synthesis per sentence ([0002](0002-request-per-turn-pipeline.md)),
a long opening sentence is silence until its last word.

## Decision

- The first chunk is cut at its first comma, semicolon or colon once 4
  words are in; with no comma, before a joining word ("with", "and",
  "because") once 5 words are in, or after 10. Later chunks are whole
  sentences. "3.5", "U.S.A" and initials ("Ursula K. Le Guin") are not
  sentence ends.
- The prompt asks for an opening that already answers, never filler such
  as "Good question."
- Transcription without `smart_format`: its punctuation only helps a human
  reader.
- Speaking rate 1.35 by default (each browser can change it).

## Evidence (on the Sprite, through the gateway)

- `smart_format` off: p50 343 ms against 454 ms, p90 835 against 1033 (40
  calls per arm, interleaved, `stt_ab.py`).
- Speed 1.35 or 1.5 does not slow synthesis (`tts_ab.py`).
- First chunks after the change: "Mount Elbrus, in Russia.", "Try a simple
  garlic chicken stir-fry", "Keep your bedroom cool,".
