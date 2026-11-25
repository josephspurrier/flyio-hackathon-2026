# Sprite Agent

A voice and chat assistant that runs on a [Fly.io Sprite](https://sprites.dev).
Talk to it or type to it from any browser: it answers out loud, searches the
web for anything current, and remembers you across conversations.

Built for Fly.io's Hacksgiving 2026 hackathon.

```
browser mic -> Silero VAD (in the page) -> WAV -> Go server on a Sprite
  -> Deepgram speech-to-text -> Claude Sonnet 5.5 (streamed, web search, memory tools)
  -> sentence cutter -> Deepgram text-to-speech per sentence, in parallel -> page plays in order
                                    |
                     conversations and memory on disk, mirrored to Tigris
```

## Features

- **Voice or text.** Tap the microphone and talk; a pause ends your turn. The reply
  streams in as text and is spoken sentence by sentence, starting about 2 to
  4 seconds after you stop.
- **Web search.** Current questions ("what's the weather in Denver?") are
  searched with Anthropic's web search; it says "Let me check." first so the
  wait is not silent.
- **Memory.** Tell it about yourself and it saves a short fact, shown as a
  "Remembered" chip. Every conversation after that knows it. The Memory
  page (in the sidebar) lists, adds and deletes facts.
- **Settings.** Click your name at the bottom of the sidebar: your display
  name and time zone, System, Light or Dark and an accent color, the voice
  and its speed, the model (Haiku, Sonnet or Opus) and effort for
  conversations, the four system prompts (conversations, the Leader, a
  worker on a ticket, a worker chat), each editable and resettable to the
  built-in one, and Usage: turns, tokens and estimated spend today and for
  the last 7 days, with your own daily turn and dollar limits.
- **A model per chat, Leader or worker.** The chip under the chat box
  picks the model and effort for just this conversation (its default is
  Settings, Model), this project's Leader or this worker (their default is
  the hub's `MODEL` and `EFFORT`). A new chat sends its pick with its
  first message.
- **Saved conversations** in a sidebar (a menu on phones), titled by their
  first message.
- **Backup.** Conversations and memory are copied to a private Tigris bucket
  in the background; a rebuilt Sprite restores them at start. Settings shows
  when the last copy finished.
- **Controls.** Mute your mic or the agent, stop a reply (or press Esc), have
  any reply read aloud, interrupt by speaking ("Let me talk over it", for
  headphones), and (in Settings) pick any of Deepgram's 41 English voices
  and a speed.
- **Projects that build software.** Start a project from the sidebar,
  tell its Leader (Claude) what you want, typed or spoken, and it splits
  the work into tickets and answers out loud, assigning each to a worker.
  The Board (filter by worker, open a ticket in a side panel to read it,
  assign or unassign it) and Decisions are full pages beside the Leader's
  chat, each with a search that filters as you type. Add up to two
  workers with the + on a project in the sidebar, each its own Sprite that
  stays on that project (deleting the project removes them), set them to take one ticket or keep going,
  and they write the code and push it to a GitHub repo. The sidebar has
  two levels: chats, and projects with their workers under them. Each worker's page is a chat: its tickets, what
  it said, the commands it ran, its questions and your answers, the
  commit, and anything you type or say to it, which it answers from its
  own checkout (after the ticket it is on) and reads aloud. It commits and
  pushes from a chat only when you ask. A worker that needs you asks
  a decision (the badge counts them); the Leader reviews finished work and
  approves it or sends it back. A project's views are Leader, Board and
  Decisions, and the browser's Back and Forward move between them.
- **Priority by drag and drop.** Drag a card on the board to reorder it or
  move it to another column (touch: hold, then drag; keyboard: Alt+Up and
  Alt+Down). The card lifts, its old place stays as a faded outline, a
  slot opens where it will land and the other cards slide aside. Columns
  it cannot go to dim. The order is the priority: a worker takes its
  ready tickets top first. The Leader reorders too (`prioritize`).
- **A worker you can watch and stop.** Its page shows each ticket as an
  "Assigned" card, each step with its tool (Bash, Read, Write, Edit,
  Grep, Glob, Git push), a step still going as "Running…", and under the
  work a Working line with the time and the tokens spent, the way Claude
  Code shows it. Stop ends the run at once, the running command included;
  a stopped ticket goes to blocked and the worker turns off. A worker that
  does not answer a Stop within 45 s is restarted. Done cards show the
  tokens the run spent.
- **One conversation per worker.** A stopped ticket keeps its whole run
  and its changes: say "continue" (or anything else) on the worker's page
  and it carries on from the step it was on, or set it ready on the board.
  Every ticket run also leaves a note in the worker's chat memory, so a
  chat afterwards knows what each ticket did.
- **A declined reply says so.** When the model declines to answer
  (`stop_reason: refusal`) in a chat, a Leader turn or a worker, the page
  shows the reason instead of an empty reply, and the turn is not saved,
  so the next message is not sent with whatever caused it.
- **Workers stay awake while they work.** A Sprite pauses about 30 s
  after its last activity, and running commands and model calls do not
  count. Each run holds its worker Sprite up with the Sprites Tasks API,
  and the hub holds its own Sprite up while any worker is busy. The hold
  is a 1 minute task refreshed only while the run makes progress, so an
  idle, crashed or hung worker goes back to sleep within minutes.
- **An open page lets the hub sleep.** Every request to the hub keeps it
  awake, so the page polls only while a worker is busy or setting up, or
  for 20 s after you do something. An idle tab sends nothing, and catches
  up when you show it again.
- **The Leader offers to start workers.** When tickets are ready and no
  worker is on, the Leader ends its reply with "Shall I start worker 1?"
  (or asks you to add one); say yes and it turns the worker on
  (`start_worker`). A worker added from an open project joins it, off,
  and the Leader is told when it is ready.
- **Decisions with choices.** A question from the Leader or a worker
  comes with its options as buttons (A, B, ...): one click answers. Other
  takes a written answer, and "Chat with the Leader about this" opens the
  project's chat with a message naming the decision, so you can talk it
  over; the Leader resolves it once you agree.
- **Editable project name and description.** The pencil beside a
  project's views edits both; a new name is an Update for the Leader. For a
  new description the Leader gets an Update in its chat and each worker on the
  project a line on its page, and both work from the new one (no reply
  is asked for).
- **Markdown everywhere.** Replies in conversations, from the Leader and
  workers, and in decisions show lists, bold, code blocks, headings,
  quotes and links (`richText` in `web/projects.js`, built as page
  elements, never as HTML from the model's text). A reply streams as
  plain text and becomes Markdown when it is whole.
- **Slash commands.** Type `/` in the message box for the list (the top
  match is highlighted; Enter or Tab fills it in, Enter again runs it).
  `/help` lists them.
  `/clear` empties the screen and starts a fresh context: a new
  conversation, a new session with a project's Leader, or a worker that
  forgets its chat. The old Leader and worker sessions are kept on the
  server.
- **No keys on the server.** Anthropic, Deepgram and Tigris are reached
  through the Sprites connector gateway, which attaches the keys.

## Quick start (no keys)

Requires Go 1.26.

```bash
git clone https://github.com/josephspurrier/flyio-hackathon-2026
cd flyio-hackathon-2026
make fake
```

Open http://127.0.0.1:8080 and sign in as `judge` / `test`. Fake mode stands
in for Deepgram and Claude: try typing "search" or "remember that I like
tea".

To use the microphone from another computer on your network, `make fake-lan`
serves HTTPS with a self-signed certificate (accept the browser's warning
once).

## Deploy to a Sprite

1. `sprite login`, then `sprite create hackathon --skip-console`.
2. In the Sprites dashboard, connect Anthropic, Deepgram and (optionally)
   Tigris.
3. `cp sprite.mk.example sprite.mk` and fill in the connection IDs from
   `sprite exec -s hackathon -- curl -s https://api.sprites.dev/v1/gateway/list`.
4. Push a `users.txt` of `name:password` lines to `~/voice/` on the Sprite.
5. `make deploy`, then `make service`, then `make logs`.

The full walkthrough, including the backup bucket, is in
[knowledgebase/setup/deploy.md](knowledgebase/setup/deploy.md).

## Commands

| Command | What it does |
|---|---|
| `make test` | `go vet` and unit tests with the race detector. |
| `make smoke` | The page in headless Chrome against a FAKE server: fails on any script error. |
| `make fake` | Local server with no keys, on port 8080. |
| `make fake-lan` | The same over self-signed HTTPS on 0.0.0.0:8080. |
| `make run` | Local server against the real APIs (`DEEPGRAM_API_KEY`, `ANTHROPIC_API_KEY`, `users.txt`). |
| `make deploy` | Cross-compile, push to the Sprite, restart. |
| `make service` | (Re)create the Sprite service with its settings. |
| `make logs` | Tail the service log. |

## Configuration

Every setting is an environment variable. The full list, with defaults, is in
[knowledgebase/setup/configuration.md](knowledgebase/setup/configuration.md).

## How it was built

Each design choice has a short decision record with what it was measured
against, in [knowledgebase/decisions](knowledgebase/decisions/README.md):
why one HTTP request per turn, how the first sentence is cut to speak
sooner, why Sonnet at low effort, which web search version and why, how
memory costs nothing to recall, and how the backup stays off the turn's
path. Measured on the Sprite, a turn gets to first audio in about 3.2 s at
the median with Sonnet (about 2 s with Haiku).

Testing and benchmarking: [knowledgebase/setup/testing.md](knowledgebase/setup/testing.md).
What is next: [knowledgebase/backlog](knowledgebase/backlog/backlog.md).

## Project layout

| Path | What |
|---|---|
| `main.go`, `config.go` | Start-up and settings. |
| `server.go` | Routes and the streamed turn. |
| `brain.go` | System prompt, Claude streaming, web search and memory tools. |
| `speech.go`, `voices.go` | Deepgram transcription and synthesis. |
| `sentences.go` | Cuts the streamed reply into speakable chunks. |
| `store.go`, `memory.go` | Conversations and memory as JSON files. |
| `settings.go`, `web/settings.js`, `web/theme.js` | The Settings page: name, time zone, theme, color, voice, model, prompts, limits. |
| `usage.go` | Turns and tokens per user and day, the daily limits, `GET /api/usage`. |
| `mirror.go` | Background backup to Tigris. |
| `projects.go`, `projects_api.go` | Projects, tickets and decisions, and their routes. |
| `leader.go` | The Leader: ticket and decision tools, no file or shell tools. |
| `workerlog.go` | Each worker's history, for its page (`GET /api/workers/{name}`). |
| `clienterror.go`, `web/errors.js` | Page errors sent to the server and logged as `page error`. |
| `smoke/smoke.mjs` | `make smoke`: the page in headless Chrome against a FAKE server. |
| `workers.go`, `sprites.go` | Creates and drives worker Sprites; the Sprites API and its local stand-in. |
| `worker/`, `cmd/worker` | The worker program: inbox, tool loop, git push. |
| `auth.go`, `tls.go` | Logins, limits, self-signed HTTPS. |
| `web/` | The page (embedded in the binary). |
| `*.sh`, `*_ab.py` | Benchmarks and checks that run on the Sprite. |
| `knowledgebase/` | Setup, decisions and backlog. |
