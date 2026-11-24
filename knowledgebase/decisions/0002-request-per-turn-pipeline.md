# 0002. One HTTP request per turn: VAD in the page, WAV up, NDJSON down

- Status: Accepted
- Date: 2026-11-24
- Code: `web/app.js` (VAD), `server.go` (`/api/turn`), `speech.go`, `sentences.go`

## Context

Real-time voice agents usually stream audio both ways (WebSockets or
WebRTC). Through the Sprites gateway, Deepgram offers only `/v1/listen` for
a recorded clip and `/v1/speak` for HTTP synthesis, and a Sprite only takes
HTTPS on port 8080 (no UDP for WebRTC).

## Decision

- The page runs Silero VAD (`@ricky0123/vad-web` 0.0.31, pinned) to decide
  when the user has finished, and posts the utterance as a 16 kHz WAV.
  A pause of 800 ms ends the turn (vad-web's default 1400 ms felt slow).
- `/api/turn` transcribes it, streams Claude's reply, cuts it into
  sentences ([0003](0003-speak-sooner.md)), synthesizes each sentence in
  parallel, and streams NDJSON events back in order (`transcript`,
  `delta`, `searching`, `memory`, `audio`, `done`).
- Typed turns use the same route with a text body.
- Audio is MP3: every browser decodes it, Safari on iOS included, at a
  tenth the size of WAV.

## Consequences

- Nothing is heard until the first sentence is written and synthesized,
  so the first sentence's length is the latency.
- Interrupting is a page setting ("Let me talk over it"), off by default:
  on speakers the mic hears the reply.
- Measured on the Sprite with Haiku before the speak-sooner work: about
  2.2 s to first audio after it, 5.4 s before (5 turns per side).
