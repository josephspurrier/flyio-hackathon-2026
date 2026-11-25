# Sprite Agent

A voice and chat agent for Fly.io's Hacksgiving 2026 hackathon (Nov 23-29,
2026; submissions close at midnight PST on Nov 29). Go server plus a plain
HTML/JS page in `web/` (embedded), running on the Sprite `hackathon`.
README.md is the public face (features, quick start); `knowledgebase/` holds
the detail; this file is how to work on it.

```
browser mic -> Silero VAD (page) -> WAV -> server -> Deepgram STT -> Claude (streamed,
web search, remember/forget tools) -> sentence cutter -> Deepgram TTS per sentence -> page
```

## Commands

```bash
make test        # go vet + go test -race
make smoke       # the page in headless Chrome, FAKE server; run after any web/ change
make fake        # no keys: fake STT, brain and audio (USERS=judge:test)
make deploy      # cross-compile, push to the Sprite, restart the service
make service     # (re)create the Sprite service with SERVICE_ENV (after env changes)
make logs        # tail the service log
```

The `sprite` CLI is at `~/.local/bin/sprite`; put it on PATH for make
(`PATH=$HOME/.local/bin:$PATH make deploy`). Run commands on the Sprite with
`sprite exec -s hackathon --no-stdin -- sh -c '...'`. With `--no-stdin`,
stdin is empty: copy a small file through a base64 argument, or use
`sprite file push`.

For a local test server, use a throwaway port and data folder:
`FAKE=1 USERS=judge:test ADDR=127.0.0.1:8091 DATA_DIR=$(mktemp -d) ./bin/voice`,
and stop it by its port (`kill $(lsof -ti tcp:8091 -sTCP:LISTEN)`), never by
pattern.

## Where things live

- `brain.go`: system prompt, Claude streaming, tool loop (web search is a
  server tool; `remember`/`forget` are client tools, at most 3 rounds).
- `server.go`: routes, the NDJSON turn stream (`conversation`, `transcript`,
  `delta`, `searching`, `memory`, `audio`, `error`, `empty`, `done`).
- `store.go`, `memory.go`: per-user JSON files under `DATA_DIR`
  (`conversations/<user hash>/<id>.json`, `memory/<user hash>.json`; user
  hash = first 8 bytes of sha256(name), hex). Atomic writes (tmp + rename),
  0600 files, 0700 folders.
- `mirror.go`: background copy of those files to a Tigris bucket
  (`MIRROR_URL`); the disk stays the source of truth, so turns never wait
  on the network. Its state is `GET /api/mirror` (Settings' Backup line);
  take a bucket snapshot before anything that rewrites stored data.
- `config.go`: every setting is an environment variable read here.
- `bench.sh` (latency), `memcheck.sh` (when Claude saves memories), `*_ab.py`
  (A/B timing scripts): run on the Sprite.

## Knowledgebase

`knowledgebase/` is where everything about the project is written down.
**Read the matching ADR before changing the code it names.**

- `setup/configuration.md`: every setting, `sprite.mk`, files on the
  Sprite. The only place settings are listed: README and this file link to
  it rather than repeat it.
- `setup/deploy.md`, `setup/testing.md`, `setup/api.md`: deploy steps,
  tests and benchmarks, routes and turn events.
- `decisions/`: one ADR per decision (`NNNN-title.md`, template in its
  README) and the table of completed features.
- `backlog/backlog.md`: follow-on work by feature, each with its first
  concrete step.

Every feature or change of approach, in the same commit:
1. Write a new ADR or update the existing one, with what was measured
   (result, date, n).
2. Add it to the completed table in `decisions/README.md`.
3. Delete the item from the backlog; add the follow-ups it revealed.
4. New settings in `setup/configuration.md`; new routes in `setup/api.md`;
   new steps in `setup/deploy.md` or `setup/testing.md`.
5. Touch README.md only when what a visitor sees changes (a feature line,
   a command).

Next steps proposed to the user go into the backlog too, so they outlive
the conversation.

## External services and secrets

Deepgram, Anthropic and Tigris are reached through the Sprites connector
gateway (`https://api.sprites.dev/v1/gateway/<provider>/<connection id>/...`):
the gateway attaches the keys, so the server and the repo hold none. List
connections from inside the Sprite with
`curl -s https://api.sprites.dev/v1/gateway/list`.

Never commit or print:
- `sprite.mk` (connection IDs, bucket name), `users.txt` (logins), `data/`,
  `.env*`. All are git-ignored; `sprite.mk.example` shows the shape.
- The judge password: read it into a variable and pass it as an argument
  (`sh -c '...' _ "$P"`), never echo it.
- The gateway URLs with connection IDs: mask them in any output you show.

Before every commit, scan the staged diff for connection IDs, passwords,
`PRIVATE KEY`, and em-dashes.

## Conventions

- No em-dashes anywhere (code, comments, docs, commit messages).
- Comments explain why, especially where code looks odd.
- Document every feature in the knowledgebase in the same change (see
  above); README.md stays short.
- Add a test with each change to stored data or the turn protocol.
- Commit and push straight to `main`; no branches, no attribution lines.
- No `rm` in commands: use fresh `mktemp -d` folders instead of cleaning up.
- Report failures and disproven ideas plainly, with the numbers.
- A Sprite pauses about 30 s after its last activity, and work running
  under a service (commands, model calls, git) does not count: anything
  long on a Sprite holds it with `worker.Hold` (the Sprites Tasks API).
  "warm" on the dashboard mid-run, with commands and TLS timing out, is
  this. See ADR 0010, Keeping Sprites awake.

## Measuring

Never claim a latency change without measuring it on the Sprite:
`bench.sh` times spoken turns end to end (`to first audio` is the number
that matters). Brain changes need about 20 turns per side; behaviour checks
(does it call the right tool?) are fine at 2-3 tries per case, as in
`memcheck.sh`.

## Sharing

The Sprite URL is not public yet; the owner decides when
(`sprite url update -s hackathon --auth public`). Do not change it.
