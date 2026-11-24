# Voice agent on a Fly.io Sprite

A hands-free voice assistant you use from a browser. Built for Fly.io's
Hacksgiving 2026 hackathon.

```
browser mic -> Silero VAD (in the page) -> WAV -> this server on a Sprite
  -> Deepgram speech-to-text -> Claude (streamed, with web search) -> sentence cutter
  -> Deepgram text-to-speech, per sentence, in parallel -> page plays in order
```

Claude searches the web with Anthropic's own search tool when a question needs
something current, and says "Let me check." first so the wait is not silent.

Deepgram and Anthropic are reached through the Sprites connector gateway, so
the server holds no API keys: the gateway identifies the Sprite and attaches
them.

## Using it

Tap Start, allow the microphone, and talk. A pause ends your turn. The reply
is shown as text and spoken sentence by sentence. "Let me talk over it" lets
you interrupt (use headphones, or it hears itself).

## Running it

```bash
make test        # vet and unit tests
make fake        # no keys: fake transcript, fake reply, tone audio, on 127.0.0.1:8080
make fake-lan    # the same over self-signed HTTPS on 0.0.0.0:8080 (the mic needs HTTPS off localhost)
make run         # real APIs from your machine: DEEPGRAM_API_KEY, ANTHROPIC_API_KEY, users.txt
```

On a Sprite: put logins in `~/voice/users.txt` there (`name:password` per
line), copy `sprite.mk.example` to `sprite.mk` with your connection IDs, then
`make deploy` (build, push, restart) and `make service` (create the service
with its settings). `make logs` tails the log. `bench.sh` runs on the Sprite
and times spoken turns end to end.

## Settings

Environment variables, read in `config.go`: `MODEL` (default
`claude-sonnet-5-5`), `EFFORT`, `TTS_VOICE`, `TTS_SPEED` (0.7 to 1.5),
`STT_MODEL`, `TURN_LIMIT` (turns per user per day), `USERS` or `USERS_FILE`,
`DEEPGRAM_BASE` and `ANTHROPIC_BASE` (gateway URLs on a Sprite), `FAKE`, `TLS=self`.
