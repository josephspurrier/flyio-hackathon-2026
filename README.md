# Sprite Agent

**A personal voice assistant and autonomous multi-Sprite software team, built natively for Fly.io Sprites.**

[![Fly.io Hacksgiving 2026](https://img.shields.io/badge/Fly.io-Hacksgiving%202026-7c3aed?style=flat-square)](https://sprites.dev)
[![Go 1.26](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev)
[![Sprites Connectors](https://img.shields.io/badge/Sprites%20Connectors-Anthropic%20%7C%20Deepgram%20%7C%20Tigris-10b981?style=flat-square)](https://sprites.dev)
[![Live Demo](https://img.shields.io/badge/Live%20Demo-hackathon--4cw5.sprites.app-2563eb?style=flat-square)](https://hackathon-4cw5.sprites.app)

Talk or type to Sprite Agent from any desktop or phone browser. It answers out loud in ~3 seconds, searches the live web, remembers facts about you across conversations, and spins up dedicated **Worker Sprites** to plan, code, test, and push entire software projects to GitHub while you direct a **Leader** agent by voice.

> **Live Demo:** [https://hackathon-4cw5.sprites.app](https://hackathon-4cw5.sprites.app) (sign in with the judge credentials included in the submission, or run locally in seconds with zero API keys via `make fake`).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/board.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/board-light.png">
  <img alt="Sprite Agent Kanban board with Leader and Worker Sprites" src="docs/screenshots/board.png">
</picture>

---

## Hacksgiving 2026 Judging Criteria

| Criterion | How Sprite Agent Delivers |
|---|---|
| **Runs on a Fly.io Sprite** | Runs on a hub Sprite (`hackathon`) **and** dynamically provisions, updates, starts, stops, and destroys dedicated **Worker Sprites** per project via the Sprites API (`create`, `exec`, `fs/write`, `fs/read`, `services`). Uses the Sprites Tasks API (`/.sprite/api.sock`) with progress-gated leases so active work never freezes while idle Sprites sleep cleanly. |
| **Uses Sprites Connectors** | Integrates **3 Sprites Connectors** (**Anthropic**, **Deepgram**, and **Tigris**) through the Sprites connector gateway. **Zero API keys** live in the repository, environment, or Sprite disk; the gateway attaches credentials on every outbound call. |
| **Personal Agent Utility & Execution** | Combines a fast daily-driver voice/chat assistant (real-time VAD, web search, persistent memory, 41 voices, usage/cost guardrails) with a full multi-agent coding workflow (Leader + Kanban board + structured Decisions + live-streamed Worker Sprites pushing commits to GitHub). |
| **Measured Engineering & Polish** | Built from scratch during Hacksgiving week with **11 Architecture Decision Records** ([knowledgebase/decisions](knowledgebase/decisions/README.md)), live Sprite A/B benchmarks, `go test -race`, headless Chrome smoke tests (`make smoke`), zero-key demo mode (`make fake`), and strict security hardening. |

### Why Multi-Sprite + Connector Gateway Matters

```mermaid
flowchart LR
    User["Browser (Mic + Silero VAD + UI)"] -->|"NDJSON over HTTPS"| Hub["Hub Sprite (Go Server + Leader Agent)"]

    subgraph Connectors["Sprites Connector Gateway (Zero Keys on Sprite)"]
        DG["Deepgram Connector (Nova-3 STT + Aura-2 TTS)"]
        ANT["Anthropic Connector (Claude + Web Search)"]
        TIG["Tigris Connector (Private Backup Bucket)"]
    end

    Hub --> DG
    Hub --> ANT
    Hub -.->|"Async Mirror & Auto-Restore"| TIG
    Hub -->|"Sprites API (Inbox/Outbox + Lifecycle)"| W1["Worker Sprite 1 (Isolated Repo + Tools)"]
    Hub -->|"Sprites API (Inbox/Outbox + Lifecycle)"| W2["Worker Sprite 2 (Isolated Repo + Tools)"]
    W1 --> ANT
    W2 --> ANT
    W1 -->|"git push"| GH["Private Worker Repo (flyio-hackathon-worker-repo)"]
    W2 -->|"git push"| GH
```

- **Privilege isolation by Sprite boundary:** The Leader agent on the hub only has board/decision/worker-control tools (no shell, file, or network access), protecting the hub's tokens. Code execution happens exclusively inside disposable per-project Worker Sprites, scoped to a dedicated private hackathon repository ([josephspurrier/flyio-hackathon-worker-repo](https://github.com/josephspurrier/flyio-hackathon-worker-repo)) that only the worker agents have read and write access to.
- **Built for Sprite sleep semantics:** Sprites pause ~30 s after their last HTTP request, even while background processes run. Both workers and the hub acquire 1-minute Tasks API holds refreshed only while making forward progress (`worker.Hold`), and idle browser tabs stop polling after 20 s so the hub sleeps whenever you are not actively working.
- **Zero-latency persistence with Tigris backup:** Local JSON files keep turns off the network path (~3.2 s median to first audio on Sonnet, ~2 s on Haiku), while a concurrent background mirror syncs state to a private Tigris bucket and automatically restores it if the Sprite is rebuilt.

---

## Screenshots

| Voice Chat, Search & Memory | Project Leader & Action Chips |
|---|---|
| ![Voice chat with memory chips and web search](docs/screenshots/chat.png) | ![Project Leader chat with action chips and updates](docs/screenshots/leader.png) |

| Structured Decisions with Choices | Live Worker Sprite (Tools, Commits & Chat) |
|---|---|
| ![Decisions view with clickable choices](docs/screenshots/decisions.png) | ![Worker Sprite tool steps, commit card, and direct chat](docs/screenshots/worker.png) |

| Usage, Token Breakdown & Spend Limits | Light Theme (System / Light / Dark + Accent Color) |
|---|---|
| ![Settings Usage tab with turns, tokens, and spend](docs/screenshots/settings-usage.png) | ![Sprite Agent Kanban board in light mode](docs/screenshots/board-light.png) |

---

## Features

### Voice & Chat Assistant
- **Natural voice and text turns:** Browser-side Silero VAD (ONNX Runtime Web) detects speech pauses and uploads WAV audio over a single streaming NDJSON request per turn (`POST /api/turn`).
- **Low-latency speech pipeline:** A custom sentence, clause, and phrase cutter (`sentences.go`) speaks the opening phrase early and synthesizes remaining sentences in parallel while playing them in strict order.
- **Full audio controls:** Mute your mic or the agent, stop a reply (button or `Esc`), interrupt by speaking ("Let me talk over it" for headphones), read any message aloud on demand (`POST /api/speak`), and view per-reply latency timings (`stt`, `llm_first_text`, `first_audio`, `total`).
- **41 Deepgram Aura-2 voices + speed:** Choose from 41 English voices with accent/style descriptions, live audio previews, and speaking speeds from `0.7x` to `1.5x`.
- **Live web search without dead air:** Timezone-aware Anthropic web search answers current questions (weather, news, releases) and speaks a short filler ("Let me check.") immediately before searching, paired with a live searching indicator.
- **Persistent cross-conversation memory:** Claude saves and forgets facts via client tools (`remember` / `forget`), shown inline as chips and injected after the prompt cache breakpoint for zero recall latency. Manage all facts on the dedicated **Memory** page.
- **Saved chats, safe Markdown, and clear refusals:** Collapsible sidebar (drawer on mobile) with auto-titled conversations, DOM-built Markdown everywhere (never `innerHTML`), and clear refusal messaging (`stop_reason: refusal`) that avoids saving failed turns.

### Autonomous Multi-Sprite Software Projects
- **Voice-driven Project Leader:** Create a project from the sidebar, explain what you want built (spoken or typed), and the persistent **Leader** agent breaks it into small tickets, assigns and prioritizes them, offers to start idle workers, discusses decisions, and reviews finished commits (approving or sending them back with review notes).
- **Dedicated Worker Sprites:** Add up to 2 Worker Sprites per project (`+` in the sidebar). Each runs as its own Sprite service with an isolated git checkout, inbox/outbox JSONL protocol, and credential helper, writing code and pushing commits straight to the private agent-only hackathon repository ([https://github.com/josephspurrier/flyio-hackathon-worker-repo](https://github.com/josephspurrier/flyio-hackathon-worker-repo)). Switch workers between **Chat only**, **One ticket**, or **Keep taking tickets**.
- **Kanban Board with drag-and-drop priority:** Full-page Board beside the Leader's chat with live search, worker filters, ticket detail side panel, and drag-and-drop reordering/column moves (mouse, touch hold-and-drag, or keyboard `Alt+Up`/`Alt+Down`). Board order directly sets worker priority.
- **Decisions with one-click choices:** When the Leader or a worker needs a product decision, it opens a thread with clickable choice buttons (`A`, `B`, ...), a freeform "Other" option, unread badge counts, live search, and a **"Chat with the Leader about this"** button to talk it over before resolving.
- **Live worker inspection, Stop/Resume, and direct chat:** Watch each worker's Assigned ticket card stream tool calls (`Bash`, `Read`, `Write`, `Edit`, `Grep`, `Glob`, `Git push`), running state, elapsed time, and token spend. **Stop** kills the running command immediately (auto-restarting if stuck for >45 s) while preserving checkout changes and conversation state so you can resume from the exact step. Chat directly with a worker by voice or text about its live checkout.
- **Editable project brief & browser navigation:** Edit a project's name or description inline (updates propagate automatically to the Leader and workers), with browser Back/Forward history across Leader, Board, and Decisions views.

### Customization, Guardrails & Productivity
- **6-tab Settings page:**
  - **Profile:** Display name and IANA time zone.
  - **Appearance:** System, Light, or Dark theme plus custom hex accent color (persisted to the login screen too).
  - **Voice:** Default Aura-2 voice with preview and speaking rate.
  - **Model:** Default Claude model (Haiku 5.5, Sonnet 5.5, Opus 5.5) and effort (`low`, `medium`, `high`), plus per-chat, per-Leader, and per-worker override chips right under the composer.
  - **Prompts:** Inspect, edit, and reset all 4 system prompts (Chat, Leader, Worker Ticket, Worker Chat).
  - **Usage:** 7-day breakdown of turns, tokens (input, output, cache read/write, web searches) by source and model, estimated USD spend, daily turn and dollar limits, and live Tigris backup status.
- **Slash commands:** Type `/` in the message box for an autocomplete menu supporting `/help` and `/clear` (starts a fresh chat, Leader session, or worker context while keeping prior sessions on the server).
- **Multi-user security:** Constant-time login checks, HMAC-SHA256 `HttpOnly`/`SameSite=Strict` cookies, per-IP brute-force rate limiting, strict security headers, isolated `0600`/`0700` per-user storage, and client-side JS error reporting (`POST /api/clienterror`).

---

## Quick Start (Zero API Keys)

Requires Go 1.26. Fake mode swaps Deepgram, Anthropic, and Worker Sprites for local stand-ins so you can test the entire UI, voice flow, memory, web search, Leader, Kanban board, and workers offline:

```bash
git clone https://github.com/josephspurrier/flyio-hackathon-2026
cd flyio-hackathon-2026
make fake
```

Open [http://127.0.0.1:8080](http://127.0.0.1:8080) and sign in as `judge` / `test`. Try:
- Typing `"search"` to watch the web search filler and indicator.
- Typing `"remember that I like tea"` to see a memory chip saved and added to the Memory page.
- Creating a project, adding a local worker, and asking the Leader to plan tickets (include `"ask"` in a ticket to test the Decisions flow).

To test the microphone from another device on your LAN (browsers require HTTPS for mic access), run `make fake-lan` for self-signed HTTPS.

---

## Deploy to a Fly.io Sprite

1. `sprite login`, then `sprite create hackathon --skip-console`.
2. In the Sprites dashboard, connect **Anthropic**, **Deepgram**, and (optionally) **Tigris**.
3. `cp sprite.mk.example sprite.mk` and fill in connection IDs from:
   ```bash
   sprite exec -s hackathon -- curl -s https://api.sprites.dev/v1/gateway/list
   ```
4. Push a `users.txt` (`name:password` lines) to `~/voice/users.txt` on the Sprite (and optionally `~/voice/sprites.token` and `~/voice/github.token` at `0600` to enable Worker Sprites).
5. Run `make deploy`, then `make service`, then `make logs`.

Full deployment, backup bucket, and worker setup instructions are in [knowledgebase/setup/deploy.md](knowledgebase/setup/deploy.md). Every environment variable is documented in [knowledgebase/setup/configuration.md](knowledgebase/setup/configuration.md).

---

## Commands

| Command | What it does |
|---|---|
| `make test` | Runs `go vet ./...` and `go test -race ./...`. |
| `make smoke` | Drives the full web UI in headless Chrome against a `FAKE=1` server; fails on any console/page error. |
| `make fake` | Runs a local server with no keys on `0.0.0.0:8080` (`judge` / `test`). |
| `make fake-lan` | Same as `make fake`, served over self-signed HTTPS for LAN microphone testing. |
| `make run` | Runs locally against real APIs (`DEEPGRAM_API_KEY`, `ANTHROPIC_API_KEY`, `users.txt`). |
| `make deploy` | Cross-compiles `voice` and `worker` for `linux/amd64`, pushes to the Sprite, and restarts the service. |
| `make service` | Creates or updates the Sprite `web` service with gateway connector URLs and settings. |
| `make logs` | Tails the Sprite service log. |

---

## How It Was Built (ADRs & Benchmarks)

Every architectural decision is recorded alongside live measurements in [knowledgebase/decisions](knowledgebase/decisions/README.md):
- [0001](knowledgebase/decisions/0001-sprites-connector-gateway.md): Zero-key Sprites connector gateway
- [0002](knowledgebase/decisions/0002-request-per-turn-pipeline.md): Single streaming NDJSON HTTP request per voice turn
- [0003](knowledgebase/decisions/0003-speak-sooner.md): Early first-clause cutting and fast Aura-2 voice (~3.2 s median to first audio)
- [0004](knowledgebase/decisions/0004-model-sonnet-low-effort.md): Sonnet 5.5 at low effort vs. Opus/Haiku latency trade-offs
- [0005](knowledgebase/decisions/0005-anthropic-web-search.md): Web search version A/B comparison (3.3 s vs. 6.8 s)
- [0006](knowledgebase/decisions/0006-json-files-on-disk.md): Atomic per-user JSON files on Sprite disk
- [0007](knowledgebase/decisions/0007-memory-in-the-prompt.md): Zero-latency memory recall in the system prompt
- [0008](knowledgebase/decisions/0008-logins-and-limits.md): Multi-user logins, HMAC cookies, and daily limits
- [0009](knowledgebase/decisions/0009-tigris-background-mirror.md): Off-path Tigris background backup and restore
- [0010](knowledgebase/decisions/0010-workers-leader-projects.md): Projects, Leader isolation, Worker Sprites, and Tasks API wake holds
- [0011](knowledgebase/decisions/0011-settings-page.md): Settings, custom prompts, appearance, and search

Testing and benchmark scripts: [knowledgebase/setup/testing.md](knowledgebase/setup/testing.md). API reference: [knowledgebase/setup/api.md](knowledgebase/setup/api.md). Backlog: [knowledgebase/backlog/backlog.md](knowledgebase/backlog/backlog.md).

---

## Project Layout

| Path | What |
|---|---|
| `main.go`, `config.go` | Server startup, environment configuration, and debug switches. |
| `server.go` | HTTP routes, auth middleware, security headers, and NDJSON streaming turn pipeline. |
| `brain.go` | System prompt, Claude streaming, web search, and memory tool loop. |
| `speech.go`, `voices.go` | Deepgram Nova-3 STT, Aura-2 TTS, and 41-voice catalog. |
| `sentences.go` | Early clause/phrase/sentence splitter for low-latency speech playback. |
| `store.go`, `memory.go` | Atomic per-user JSON storage for conversations and memory. |
| `settings.go`, `usage.go` | User settings, custom prompts, daily turn/cost limits, and 7-day usage tracking. |
| `mirror.go` | Concurrent background backup and cold-start restore via Tigris connector. |
| `projects.go`, `projects_api.go` | Projects, tickets, priority ordering, decisions, and API routes. |
| `leader.go` | Persistent per-project Leader agent (board/decision tools only). |
| `workers.go`, `sprites.go`, `workerlog.go` | Multi-Sprite worker lifecycle, inbox/outbox dispatcher, and worker history. |
| `worker/`, `cmd/worker` | Standalone worker Sprite binary: tool loop, git push, stop/resume, and Tasks API wake holds. |
| `auth.go`, `tls.go`, `clienterror.go` | Constant-time auth, HMAC cookies, rate limiting, self-signed LAN TLS, and JS error logging. |
| `web/` | Plain HTML/CSS/JS frontend (embedded in the Go binary; zero build step). |
| `smoke/smoke.mjs`, `*.sh`, `*_ab.py` | Headless Chrome smoke test and live Sprite latency/behavior benchmarks. |
| `knowledgebase/` | Setup guides, API reference, ADRs, and backlog. |
