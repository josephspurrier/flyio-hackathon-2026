# Configuration

Every setting is an environment variable, read in `config.go` (and
`MIRROR_URL` in `main.go`). On a Sprite they are set once on the service by
`make service`, from the Makefile's `SERVICE_ENV` and your `sprite.mk`.

## Server settings

| Variable | Default | What it does |
|---|---|---|
| `ADDR` | `:8080` | Listen address. A Sprite only takes HTTP on 8080. |
| `USERS` | | Logins, `name:password` pairs separated by commas or newlines. |
| `USERS_FILE` | | A file of the same, one per line. Takes the place of `USERS`. One of the two is required. |
| `DATA_DIR` | `data` | Session key, self-signed certificate, conversations and memory. Created 0700. |
| `SESSION_KEY` | generated | Signs login cookies. Generated once into `DATA_DIR/session.key` so restarts keep people logged in. |
| `TURN_LIMIT` | `200` | Turns per user per day. Every turn spends Deepgram and Anthropic credit. |
| `MODEL` | `claude-sonnet-5-5` | The brain. `claude-haiku-5-5` is about 1 s faster to first audio; see [ADR 0004](../decisions/0004-model-sonnet-low-effort.md). |
| `EFFORT` | `low` | Claude's effort. Sonnet runs at high without it. |
| `ANTHROPIC_BASE` | `https://api.anthropic.com` | The gateway URL on a Sprite. |
| `ANTHROPIC_API_KEY` | | Only for running off a Sprite: the gateway adds the key itself. |
| `DEEPGRAM_BASE` | `https://api.deepgram.com` | The gateway URL on a Sprite. |
| `DEEPGRAM_API_KEY` | | Only for running off a Sprite. |
| `STT_MODEL` | `nova-3` | Deepgram transcription model. |
| `TTS_VOICE` | `aura-2-thalia-en` | Default voice; any of the 41 in `voices.go`. Each browser can pick its own in Settings. |
| `TTS_SPEED` | `1.35` | Default speaking rate, 0.7 to 1.5. Each browser can pick its own. |
| `MIRROR_URL` | empty (off) | Bucket to back conversations and memory up to: a gateway Tigris URL, or `file://<dir>` for a folder. See [ADR 0009](../decisions/0009-tigris-background-mirror.md). |
| `SPRITES_TOKEN_FILE` | empty (no workers) | Sprites API token, for creating and driving worker Sprites ([ADR 0010](../decisions/0010-workers-leader-projects.md)). Without it the Projects board works but workers cannot be added. |
| `GITHUB_TOKEN_FILE` | | GitHub token copied to each worker, for pushing to `WORKER_REPO`. |
| `WORKER_REPO` | `josephspurrier/flyio-hackathon-worker-repo` | The repository workers push to; each project is a folder in it. |
| `WORKER_BIN` | `worker` | The worker binary (linux/amd64) the hub uploads to each new worker. `make deploy` puts it at `~/voice/worker`. |
| `WORKER_MODEL` | `claude-sonnet-5-5` | The workers' model. The Leader uses `MODEL`. |
| `WORKER_EFFORT` | `medium` | The workers' effort: unattended code, where being right matters more than seconds. |
| `FAKE` | | `1` swaps Deepgram and Claude for local stand-ins: no keys, no network. Say "search" or "remember that ..." to see those paths. Projects get a scripted Leader and local workers (goroutines, a local bare repo); tell the Leader "ask me ..." for a decision, or put "ask" in a ticket for a worker question. |
| `TLS` | | `self` serves HTTPS with a self-signed certificate, so the mic works from another computer on the network. Not needed on a Sprite. |

## `sprite.mk`

Git-ignored; copy `sprite.mk.example`. It holds connection IDs, which are
not keys but do address your account's connectors, so they stay out of the
repo and out of any output you share.

| Variable | What it is |
|---|---|
| `SPRITE` | The Sprite's name (`hackathon`). |
| `DEEPGRAM_CONN` | Deepgram connection ID. Required. |
| `ANTHROPIC_CONN` | Anthropic connection ID. Required. |
| `TIGRIS_CONN` | Tigris connection ID. Optional: with `BUCKET`, turns the backup on. |
| `BUCKET` | Tigris bucket name. |

The Makefile builds the gateway URLs from these:
`https://api.sprites.dev/v1/gateway/<provider>/<connection id>`. List the
connections from inside the Sprite:

```bash
sprite exec -s hackathon -- curl -s https://api.sprites.dev/v1/gateway/list
```

Changing anything in `SERVICE_ENV` or `sprite.mk` needs `make service`
(it recreates the service); a code change needs only `make deploy`.

## Files on the Sprite

| Path | What |
|---|---|
| `~/voice/voice` | The server binary (`make deploy`). |
| `~/voice/worker` | The worker binary, uploaded to each new worker Sprite (`make deploy`). |
| `~/voice/users.txt` | Logins. Never committed. |
| `~/voice/sprites.token` | Sprites API token for creating workers ([ADR 0010](../decisions/0010-workers-leader-projects.md)). 0600, never committed or mirrored. |
| `~/voice/github.token` | GitHub token for the demo repo only, expires 2026-12-24. 0600, never committed or mirrored. |
| `~/voice/data/` | Session key, conversations, memory, projects and the worker list. Backed up to Tigris when the mirror is on. |
| `/.sprite/logs/services/web.log` | The service log (`make logs`). |
