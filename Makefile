# Local runs. On the Sprite, the service runs bin/voice with gateway URLs.
.PHONY: build test smoke fake fake-lan run deploy logs service
build:
	go build -o bin/voice .
test:
	go vet ./... && go test -race ./...
# The page in headless Chrome against a FAKE server on a free port: fails on
# any script error or a part of the page that did not load (smoke/smoke.mjs).
smoke: build
	node smoke/smoke.mjs
# No keys needed: fake transcript, fake reply, tone audio.
fake: build
	FAKE=1 USERS=judge:test ADDR=0.0.0.0:8080 ./bin/voice
# From another computer on the network: https://<this Mac's IP>:8080. The
# mic needs HTTPS there, so this serves a self-signed certificate; accept the
# browser's warning once.
fake-lan: build
	FAKE=1 TLS=self USERS=judge:test ADDR=0.0.0.0:8080 ./bin/voice
# Real APIs from this Mac: needs DEEPGRAM_API_KEY and ANTHROPIC_API_KEY.
run: build
	USERS_FILE=users.txt ADDR=0.0.0.0:8080 ./bin/voice

# Ship to the Sprite: cross-compile, push, restart the service.
SPRITE ?= hackathon
deploy:
	sprite exec -s $(SPRITE) --no-stdin -- mkdir -p /home/sprite/voice
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o bin/voice-linux .
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o bin/worker-linux ./cmd/worker
	sprite file push -s $(SPRITE) bin/voice-linux /home/sprite/voice/voice.new
	# The worker binary, which the hub uploads to each worker Sprite it makes
	# (ADR 0010). A worker made earlier keeps its old copy until re-added.
	sprite file push -s $(SPRITE) bin/worker-linux /home/sprite/voice/worker.new
	sprite exec -s $(SPRITE) --no-stdin -- sh -c 'chmod 755 ~/voice/voice.new ~/voice/worker.new && mv ~/voice/worker.new ~/voice/worker && mv ~/voice/voice.new ~/voice/voice && { sprite-env services restart web || echo "no service yet: run make service"; }'
logs:
	sprite exec -s $(SPRITE) --no-stdin -- tail -n 40 /.sprite/logs/services/web.log

# (Re)create the Sprite's service with its settings. Gateway URLs carry the
# connection IDs, not keys: the gateway attaches the keys.
GATEWAY = https://api.sprites.dev/v1/gateway
# Connection IDs live in sprite.mk (git-ignored; copy sprite.mk.example). Find
# them with: sprite exec -- curl -s https://api.sprites.dev/v1/gateway/list
-include sprite.mk
SERVICE_ENV = USERS_FILE=users.txt,ADDR=:8080,MODEL=claude-sonnet-5-5,TTS_SPEED=1.35,DEEPGRAM_BASE=$(GATEWAY)/deepgram/$(DEEPGRAM_CONN),ANTHROPIC_BASE=$(GATEWAY)/anthropic/$(ANTHROPIC_CONN)
# Workers (ADR 0010): both token files sit next to the binary on the Sprite,
# 0600, and are never served. Without sprites.token the board works but no
# workers can be added.
SERVICE_ENV := $(SERVICE_ENV),SPRITES_TOKEN_FILE=/home/sprite/voice/sprites.token,GITHUB_TOKEN_FILE=/home/sprite/voice/github.token,WORKER_BIN=/home/sprite/voice/worker
# The backup bucket, when sprite.mk names one (see mirror.go).
ifneq ($(and $(TIGRIS_CONN),$(BUCKET)),)
SERVICE_ENV := $(SERVICE_ENV),MIRROR_URL=$(GATEWAY)/tigris/$(TIGRIS_CONN)/$(BUCKET)
endif
service:
	@test -n "$(DEEPGRAM_CONN)" -a -n "$(ANTHROPIC_CONN)" || { echo "set DEEPGRAM_CONN and ANTHROPIC_CONN in sprite.mk"; exit 1; }
	sprite exec -s $(SPRITE) --no-stdin -- sh -c 'sprite-env services delete web >/dev/null 2>&1; sprite-env services create web --cmd /home/sprite/voice/voice --dir /home/sprite/voice --env $(SERVICE_ENV) --http-port 8080 --no-stream'
