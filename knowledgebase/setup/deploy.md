# Deploying to a Sprite

From an empty Fly.io account to a running agent. Every command runs on your
own computer unless it says otherwise. Settings are in
[configuration.md](configuration.md).

## 1. Prerequisites

- Go 1.26 and `make`.
- The Sprites CLI, logged in: `sprite login`. The steps below assume it is on
  your `PATH` (it installs to `~/.local/bin`).
- Node, only for the Tigris CLI in step 4 (`npx`).

## 2. Create the Sprite

```bash
sprite create hackathon --skip-console
```

Keep its URL private while testing (the default). Making it public is
`sprite url update -s hackathon --auth public`.

## 3. Connect the services

In the Sprites dashboard (your organization, Connectors), connect
**Anthropic** and **Deepgram**, and optionally **Tigris** for the backup.
The gateway attaches each service's key to requests from the Sprite, so the
server and this repo hold none.

List the connection IDs from inside the Sprite and copy them into
`sprite.mk`:

```bash
cp sprite.mk.example sprite.mk
sprite exec -s hackathon -- curl -s https://api.sprites.dev/v1/gateway/list
```

## 4. Optional: the backup bucket

```bash
npx -y @tigrisdata/cli login
npx -y @tigrisdata/cli buckets create <name> --access private --enable-snapshots --soft-delete --retention-days 7
```

Put the name in `sprite.mk` as `BUCKET`, with `TIGRIS_CONN`.

## 5. Logins

One `name:password` per line, kept out of the repo:

```bash
printf 'judge:%s\n' "$(openssl rand -base64 12)" > users.txt
sprite exec -s hackathon -- mkdir -p /home/sprite/voice
sprite file push -s hackathon users.txt /home/sprite/voice/users.txt
```

## 5b. Optional: workers

Projects can run worker Sprites ([ADR 0010](../decisions/0010-workers-leader-projects.md)).
Put two tokens on the Sprite, 0600, never in the repo:

- `~/voice/sprites.token`: a Sprites API token (sprites.dev, Tokens).
- `~/voice/github.token`: a fine-grained GitHub token with Contents read
  and write on the demo repo only.

`make deploy` also builds and pushes `~/voice/worker`, which the hub
uploads to each new worker. Without the Sprites token the board works and
the page says workers are not set up.

## 6. Deploy and start

```bash
make deploy     # cross-compile, push, restart (the first time it says to run make service)
make service    # create the service with its settings
make logs       # expect "listening on :8080"
```

With the backup on, the log also shows
`mirror: N in the bucket, M on disk; downloaded ..., uploading ...`.

## 7. Check it

Open the Sprite's URL (`sprite info -s hackathon`), sign in, and say
something. To time it end to end on the Sprite, see
[testing.md](testing.md).

## Updating

- Code change: `make deploy`.
- Setting or connection change: edit `sprite.mk` or `SERVICE_ENV`, then
  `make service`.
- Before anything that rewrites stored data, snapshot the bucket:
  `npx -y @tigrisdata/cli snapshots take <name>`.
