# Sprite Agent

A voice and chat agent on a Fly.io Sprite.

An assistant you talk to or type to, from a browser. Built for Fly.io's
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

Type a message, or tap Voice, allow the microphone, and talk: a pause ends
your turn. The reply streams in as text and is spoken sentence by sentence.
Beside Voice: mute your microphone, and mute the agent (replies are then text
only, and no speech is made for them). The send button turns into
a stop button while a reply is streaming or still being spoken (Esc does the
same). Settings holds "Let me talk over it", which lets you interrupt by
speaking (use headphones, or it hears itself), the voice (any of
Deepgram's 41 English Aura-2 voices, listed in `voices.go`; `TTS_VOICE` is the
default), the voice speed (0.7 to 1.5; `TTS_SPEED` is the default), both kept
per browser and previewed when changed, and per-reply timings. The speaker
button under each reply reads it aloud (`POST /api/speak`), even with the
agent muted.

Conversations are listed in the sidebar (a menu on phones), titled by their
first message, and kept per user as JSON files under
`data/conversations/`, so they survive restarts and deploys. Claude sees the
last 30 messages of the open one.

Memory: tell it something about yourself ("I live in Denver", "remember that
my sister is Ann") and it saves a short fact with its `remember` tool, shown
as a "Remembered" chip under the reply; ask it to forget and it uses `forget`.
Every fact goes into the system prompt of each turn (after the cache
breakpoint), so recalling costs nothing; only saving adds a short second
round, after the reply is already written and spoken. The Memory panel in the
sidebar lists the facts, adds one by hand, deletes one, or forgets everything
(`GET`, `POST`, `DELETE /api/memory`, `DELETE /api/memory/{id}`). Memory is
per user, at most 100 facts of 200 characters, in
`data/memory/<user hash>.json` (the same hash names the user's conversations
folder). Say "remember that ..." in fake mode to see it.
The chips are saved with the reply (`notes` in the conversation file) and
shown again when it is reopened. `memcheck.sh` runs on the Sprite and checks
when Claude saves: 8 things worth keeping and 12 that are not (questions,
moods, one-off plans), each in a new conversation with an empty memory. It
deletes what it made. Measured 2026-11-24 with Sonnet 5.5, `TRIES=2`: 40 of 40
right.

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
and times spoken turns end to end; `memcheck.sh` checks memory saving.

## Settings

Environment variables, read in `config.go`: `MODEL` (default
`claude-sonnet-5-5`), `EFFORT`, `TTS_VOICE`, `TTS_SPEED` (0.7 to 1.5),
`STT_MODEL`, `TURN_LIMIT` (turns per user per day), `USERS` or `USERS_FILE`,
`DEEPGRAM_BASE` and `ANTHROPIC_BASE` (gateway URLs on a Sprite), `DATA_DIR`
(session key, certificate, conversations, memory), `FAKE` (say "search" to see a fake
web search), `TLS=self`.
