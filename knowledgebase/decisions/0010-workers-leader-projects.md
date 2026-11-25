# 0010. Projects, a Leader and Sprite workers that build software

- Status: Accepted
- Date: 2026-11-24
- Code: `projects.go` (store), `leader.go`, `workers.go` (driver and
  dispatcher), `sprites.go` (Sprites API and the local stand-in),
  `projects_api.go` (routes), `worker/` and `cmd/worker` (the worker
  program), `web/projects.js`

## Context

The agent should build software, not only talk: a user describes work, it
is split into tickets, and workers write the code. The Anthropic SDK has no
bus between agents (the Messages API keeps no state between calls), and no
SDK models projects, tickets or decisions, so that is our own state.

## Decision

- **Projects** hold tickets and decisions. A ticket is `backlog`, `ready`,
  `in progress`, `blocked`, `review` or `done`, with an assignee.
- **Assignment is strict.** A worker takes only ready tickets assigned to
  it; an unassigned ticket waits. The Leader assigns as it plans
  (`create_ticket`'s `worker`, or `assign_ticket`; 0 unassigns) and
  spreads work over the workers there are; the user assigns or unassigns
  in the board's ticket panel. The assignee survives moves to ready or
  backlog, `send_back` (back to the same worker) and a failed send; only
  removing the worker clears it (its tickets become unassigned, the one
  it was on goes back to ready). It cannot change while the worker holds
  the ticket (in progress, review, or blocked on its question). Before
  this, an idle worker took any unassigned ticket, so the user could not
  say who did what, and a ticket sent back went to whichever worker was
  free.
- **Workers** are Sprites, one per worker, created on demand by the hub,
  at most **2 per user** (hard-coded). Each is off, or on in **single**
  (one ticket, then off) or **continuous** mode (keeps taking tickets
  assigned to it).
- **Worker brain (option A):** our own tool loop with the Go SDK
  (Messages API through the Anthropic gateway), with tools for bash, read,
  write, edit, glob and grep in the worker's folder. Chosen over Managed
  Agents with a self-hosted sandbox (needs an environment key per worker,
  gateway support unverified) and Claude Code on the Sprite (not the SDK,
  harder to show in the UI).
- **The Leader** is a persistent Claude conversation per project, on the
  hub. Every event (a decision answered, a ticket finished, a question
  from a worker) starts one Leader turn; its tools create tickets, assign
  them, set status and ask questions.
- **Decisions** are threads under a project, shown with a count badge of
  those waiting on the user. A worker that is stuck asks one, and its
  ticket is blocked. The user answers; the Leader reviews, either asks a
  follow-up in the same thread or resolves it, and unblocks or reassigns.
- **Review:** a finished ticket goes to the Leader for review (`review`),
  which moves it to `done` or back to the worker with notes.
- **Code goes to GitHub**, to one demo repo,
  `josephspurrier/flyio-hackathon-worker-repo`, with a fine-grained
  personal access token limited to it (Contents and Pull requests read and
  write). Workers may push to `main` or open a pull request per ticket.
- **The hub is the bus, and it drives the workers** through the Sprites
  API with its own Sprites token, through files and a service on each
  worker:
  - The worker program runs as a Sprites **service** (`worker`) while the
    worker is on; stopping the service is off. It keeps running whether or
    not the hub is connected.
  - The hub hands over a ticket by writing
    `inbox/<unixnano>-<ticket>.json` with `fs/write` and `fs/rename`. The
    worker takes inbox files in name order, and moves each to
    `inbox/done/` before it reports the result, so a worker stopped
    between the two never runs a ticket twice.
  - Each inbox message carries `system`, the owner's prompt from Settings
    for that kind of run (the worker-chat prompt on a chat, the ticket
    prompt otherwise), empty for the built-in one; see
    [0011](0011-settings-page.md).
  - The worker appends its events (started, text, tool, question, done,
    error) as JSON lines to one file, `outbox/events.jsonl`, and to stdout.
  - **As built, the hub polls instead of following the log:** every 2 s
    it reads the outbox with `fs/read` and `Range: bytes=<offset>-`,
    applies whole lines, and stores the new offset in the worker's record.
    One path for live updates and catch-up, and nothing is lost when the
    hub restarts or redeploys. The log follow stays an option if 2 s
    feels slow.
  - A question is a `question` event; the ticket is blocked and the worker
    waits (single) or moves on (continuous). The answer is another inbox
    file.
  - Workers never call the hub and hold no hub credential.
  (Chosen over workers polling a public hub, and over one exec per ticket:
  see the spikes below.)

- **As built, the Leader's tools** are `create_ticket`, `update_ticket`,
  `assign_ticket`, `ask_user`, `reply_decision`, `resolve_decision`,
  `start_worker`, `approve_ticket` and `send_back`, and nothing else. Its instructions carry
  the board (tickets, open decisions, workers), rebuilt every round. A
  ticket sent back goes to any free worker, with the review notes: each
  ticket starts from a fresh clone, so no worker has an advantage.
- **Workers start only on the user's word.** A worker is made off, so
  nothing spends usage until the user wants it to. The Leader's
  instructions say to end a reply with an offer to start a named worker
  whenever tickets are ready and none is on (or to ask for one to be
  added), and to call `start_worker` (continuous by default, single on
  request) only after a yes. It runs outside the project's update because
  `setMode` reads the project itself. When a worker's setup finishes
  (`drivers.added`), its project's Leader gets an Update, or each project
  with ready tickets for a worker on none; a failed setup is reported the
  same way.
- **Both `ask_user` tools take `options`** (2 to 4 short, complete
  answers; up to 6 kept, deduplicated), stored on the decision and shown
  as buttons beside an Other box and a "Chat with the Leader about this"
  button. A button posts the option's text as the answer, through the same
  route as a typed one, so the Leader's side did not change. Talking it
  over is a plain Leader chat message naming the decision; the Leader's
  instructions say to resolve it there once settled. The question no
  longer repeats the options, so they are not shown twice.
- **The worker's tools** are bash (120 s), read_file, write_file,
  edit_file, glob, grep, ask_user and finish, run by Sonnet 5.5 at medium
  effort (`WORKER_MODEL`, `WORKER_EFFORT`), up to 60 rounds a ticket. Each
  ticket starts from `origin/main`, reset and cleaned; `finish` commits
  `T-n: title`, rebases on main and pushes, up to 3 tries. A question
  saves the conversation to `state/<ticket>.json`, so the answer picks it
  up where it stopped.
- The worker binary is uploaded to each new worker through `exec` with the
  file on stdin, not `fs/write` (see Evidence).
- **The page:** projects sit in the sidebar above conversations and open
  in the main view at `#/p/<id>/chat|board|decisions`. Chat is the
  Leader's conversation in the same log and composer as a normal chat
  (its tool actions as chips, a worker's news as an "Update" card); Board
  and Decisions are full pages, and the topbar has the project's name, a
  dot per worker (a link to its page) and the switch.
- **The board's layout** follows Linear and Jira: a toolbar with a filter
  (All tickets, each worker, Unassigned; remembered in `localStorage`)
  and a count; six columns that each scroll; cards with the title, the
  ID, a flag (waits on a decision, sent back) and a worker pill (its dot
  shows what it is doing). A card opens the ticket in a panel on the
  right, a raised card with its own border and shadow: 440px and docked
  beside the columns on a wide screen (the columns scroll sideways); below
  1180px a floating drawer over the columns, which are dimmed (a click
  there closes it); the whole screen on a phone. The first version shared
  the page's background with only a hairline on its left, and over the
  columns it was hard to tell where it ended. The panel holds the properties (status and
  assignee as menus while no worker holds the ticket, a note when its
  worker is off, the decision, the commit), then the description, review
  notes and summary as Markdown, then the activity. Escape or × closes
  it. Expanding cards in place, the first design, made the columns jump
  and left no room for the log; a modal hid the board.
- **The sidebar's levels:** New chat and Memory; then Chats (grouped by
  day); then Projects, each with its workers nested under it and a + that
  adds one. There is no Workers section (2026-11-25): a worker is added
  from its project and never moves to another (`POST /api/workers`
  without a project, or a mode change naming another project, is
  refused), and deleting a project removes its workers and their
  Sprites. A worker left without a project (made before this) shows
  after the projects so it can be removed. Every heading, day group and
  project folds, remembered per browser (`fold:` keys in localStorage).
  The first sidebar was one flat list of conversations with projects and
  workers dropped in the middle, which read as conversations with extras.
- **Worker pages:** each opens at `#/w/<name>` and reads like a chat: the
  ticket as the user's message, its text as replies, its commands folded
  as "Ran N steps" (each a wrench and the command on one line, grey while
  it runs, green or red after, with the first five lines of its output;
  a click shows the whole step in a dialog: the worker sends a `result`
  event with the output, up to 3000 characters, and `failed` after each
  step), a question card linking to Decisions, your answer, a
  Done card with the commit, and your own messages to it. The ticket is
  an "Assigned" card on the left, not a user bubble: it is the hub
  handing work to the worker, not a tool call. Each step names its tool
  (Bash, Read, Write, Edit, Grep, Glob, Git push) from the command text.
  While a run is in hand the last step says "Running…" and a Working line
  under the log counts the time since the run began and the output
  tokens so far (the worker sends `usage` after each model round; the hub
  keeps it on the worker record and moves it onto the line that ends the
  run, so a Done card shows what the run spent), with a Stop button.
- **Stop:** `POST /api/workers/{name}/stop` writes `inbox/stop` with the
  run's id. The worker watches for it every poll, cancels the run's
  context, and `shell()` kills the command's whole process group
  (`Setpgid`, then SIGKILL to `-pid`), so a `go test` that started
  servers does not outlive it. A stopped ticket goes to blocked and the
  worker off, so it does not take the next ticket straight away; the
  Leader is told to leave it for the user. Blocked rather than ready
  because a run the user stopped usually needs a different instruction,
  not a second try. A worker that has not answered within 45 s (a hung
  model call, a frozen Sprite) has its service restarted, with the hub's
  current program if it had an older one (a program from before Stop
  would ignore the file and run the ticket again); `drain` finds
  the stop file still there and ends that message as stopped without
  running it.
- **A worker is one conversation.** The page shows a worker's tickets and
  its chat as one thread, and the user reads it that way: after stopping
  T-9 they typed "Continue" and the chat, a separate model conversation
  that never saw T-9, asked what to continue. Three changes make the
  model's context match the page:
  - A stop keeps the run. `loop` saves its messages to
    `state/<ticket>.json` (`Stopped`), with a result for every tool call
    of the last turn (the cut command's output marked as stopped, calls
    not run saying so), since the API refuses a call without a result.
  - The hub routes the next message to it. `apply` records the ticket on
    the worker (`Stopped`; a record without it, from a stop before the
    field existed, falls back to the worker's log when its last ticket
    line is a stop: T-9 on 2026-11-25 turned "Continue" into two plain
    chats that saw nothing); `chat` sends what the user says as a `resume`
    while that ticket is still blocked on the worker, and the run carries
    on with "The user stopped you here, then said: ...". A ticket set
    ready again on the board resumes the same way. Taking another ticket
    or `/clear` drops the routing; the saved run stays for the board.
  - Every ticket run leaves a note in `state/chat.json`: a turn with the
    ticket, its steps (the newest 40, each clipped) and how it ended, so
    a chat about it later knows what was done. The chat prompt says these
    notes are its own ticket work. The steps go in the note's user turn,
    under "[The steps that run took, from the worker's log.]", and the
    assistant turn holds only how the run ended: written as the
    assistant's own text, the steps got every later chat declined (see
    Evidence). Notes saved in the old shape are rewritten as the chat is
    read (`refold`), so an affected worker answers again with its memory
    intact.
  - A reply the API declines (`stop_reason: refusal`, no content) is an
    error everywhere a model is called: the worker's chat and ticket
    loops, the Leader and the hub's chat (`worker.Refused`). The page
    shows the category, and the turn is not saved, so the next message
    goes without it. Unchecked, it read as an empty reply and was saved.
  - The stopped ticket's changes stay in the checkout. A different ticket
    starting first stashes them as `wip-<ticket>` (the plain reset would
    lose them), and the resume pops that stash on a fresh main.
- **Keeping Sprites awake:** a Sprite pauses about 30 s after its last
  activity, and only exec sessions, open connections to its URL and
  services handling traffic count. A worker running a 90 s command under
  its service, talking to Anthropic and GitHub, is not activity: T-4 froze
  mid-run ("warm" on the dashboard, a `go get` failing with TLS handshake
  timeouts) until a `sprite exec` woke it. The Sprites Tasks API is the
  documented hold (docs.fly.io/sprites/keeping-sprites-running): while a
  named task is live the Sprite runs. `worker.Hold` POSTs a task with a
  1 minute expiry to `/.sprite/api.sock`, refreshes it every 20 s (two
  refreshes may fail before a working run's task lapses) and deletes it
  when the run ends; stopping the service ends the run, so the hub's stop
  in `follow` removes it too. A refresh also asks whether the run is
  working (`worker.Working`): a command, git call or model call in flight
  (each under its own time limit: the command's, 2 min, 5 min), or an
  event within the last 3 minutes. A process that is alive but stuck
  stops refreshing and the task lapses, so a hang costs at most its own
  timeout plus a minute, and a crash at most a minute. Measured
  2026-11-25 on the worker: a 1 minute task kept the Sprite "running"
  until its `expires_at` and it was "warm" (paused) one second later;
  polling its status through the API (`GET /v1/sprites/<name>`) did not
  wake it. No hub-side delete is needed for that reason. Each worker run holds its Sprite
  (`worker-run`), and the hub's dispatcher holds its own (`hub-workers`)
  while any worker has a ticket or a chat, since a paused hub reads no
  outbox and assigns nothing. The hub's file reads of a paused ("warm")
  worker do not wake it (three full reads, measured 2026-11-25, left it
  "warm"), but a read of a cold one does: with the page closed both went
  cold, and opening it woke the hub and, 5 s later, the worker, which had
  been sent nothing. So the dispatcher touches a worker's Sprite only for
  work: it reads the outbox only while the worker has a ticket or a chat
  (a stop always waits on one of those), and a deploy's new worker
  program goes on only when a ticket is given to it or a message sent
  (`refresh`), not to every idle worker on the next tick. What an idle
  worker wrote meanwhile is read from the saved offset on its next one.
  Checking a cold Sprite's status (`sprite info`) does not wake it.
- **The page lets the hub sleep:** each request to the hub's URL is
  activity, and the page used to poll every 1 to 3 s on a worker page or
  board and every 10 s otherwise, so an open tab kept the hub up (and
  billed) for as long as it was open. Now every poll asks `busyNow`
  (`web/app.js`): a worker holding a ticket or a chat or setting up, or a
  20 s grace after any POST, a finished Leader reply or the tab being
  shown (`markActive`), long enough for the hub to hand out a ticket a
  change readied. The board also keeps polling while a ticket is in
  progress. When nothing is busy the polls stop, and `markActive` starts
  them again. The trade: a change made from elsewhere (another device, a
  worker added by the Leader on another tab) shows only when the tab is
  shown again or something is done here.
- **An orphaned exec session keeps a Sprite up for good.** With every
  tab closed the hub still never paused: it logged no request in 6
  minutes, and with the dispatcher off it still ran. The cause was a
  `zsh --login` exec session opened 2026-11-24 19:52 UTC that no client
  was attached to; the API still listed it `is_active` (9 hours later).
  Ending it (and a stray FAKE test server on 127.0.0.1:8092, which got no
  traffic and so was not the cause) let the hub pause 46 s after its last
  activity (measured 2026-11-25). Check first when a Sprite will not
  sleep: `sprite api /v1/sprites/<name>/exec` (the sessions; `"count":0`
  is what you want) and `ps` on the Sprite. Single status readings are
  not to be trusted: "cold" shows for one sample in the middle of a run
  of "running" or "warm". Two switches help, read at start from files in
  `DATA_DIR/debug` (touch one and restart `web`): `access-log` logs each
  request's method, path and user agent, `no-dispatch` leaves the
  dispatcher off.
- **Priority:** the order of a project's `tickets` is the priority. A
  worker takes its ready tickets top first and the board shows each
  column in that order. The board reorders by drag and drop (pointer
  events, not HTML5 `draggable`, for the ghost, the slot that opens where
  the card will land, and touch: hold 220 ms then drag), posting
  `before`/`after` and the new status. A ticket a worker holds (in
  progress, review, or blocked on its question) reorders only within its
  column. The Leader has `prioritize` (the listed IDs to the top, in
  order). A project's name is editable beside its description; a rename
  is an `event` post for the Leader.
- **Back and Forward:** each view change pushes a history entry (`go()` in
  `web/app.js`; a redirect or a refresh replaces instead), so the
  browser's Back and Forward move between a project's Leader, Board and
  Decisions, worker pages and conversations. The project's first view is
  labelled Leader, not Chat: it is the conversation with the Leader, and
  "Chat" read like the plain chats in the sidebar. Its project,
  mode and Remove sit behind a gear in the header, with its state beside
  it, so the conversation is the page.
- **Chatting with a worker** (`POST /api/workers/{name}/chat`, `{text}`),
  typed or spoken (speech to `/api/turn?transcribe=1`, then sent as
  text). The hub writes a `chat` message (id `c-<digits>`) to the worker's
  inbox and sets `chat` on its record until a `replied` or `error` event
  with that id comes back. The worker handles its inbox in order, so a
  chat sent during a ticket waits for it; the page shows "Queued: it will
  answer after T-n". A worker that is off has its service started for the
  chat and stopped again after the reply. On the worker, a chat uses its
  own prompt (brief, read aloud, look before answering) and tools: the
  ticket tools minus `finish`/`ask`, plus `push`, which commits and pushes
  only when the user asks; uncommitted changes are stashed at the next
  ticket. The last 12 exchanges are kept in `state/chat.json`, so it
  remembers the conversation. The checkout is cloned or refreshed first
  unless it has uncommitted work from an earlier chat. The reply is not
  streamed: the worker may be minutes away behind a ticket, so the page
  polls every second while a chat waits and reads the reply aloud when it
  lands, unless the agent is muted. A chat spends one of the user's daily
  turns.
  The hub keeps that history per worker in
  `DATA_DIR/workers/log/<owner>/<name>.jsonl` (`workerlog.go`), written as
  it sends tickets and answers and reads events, cut to the newest 400
  lines past 1 MB, deleted with the worker, and not mirrored: the tickets
  and commits are the record, this is the scrollback. The controls moved
  here from a strip of pills on the Board, which mixed one worker's
  settings into every project's page.
  Speech goes to `/api/turn?transcribe=1` for the text alone, then to the
  Leader. This replaced a dialog with tabs, which was too cramped for a
  board of six columns.
- **A worker made before a deploy is brought up to date.** The record
  keeps the start of the SHA-256 of the program it runs (`bin`); before a
  chat or a ticket, `refresh` in `workers.go` uploads the hub's program
  when it differs and restarts the service. Found 2026-11-24: a worker
  made before chat existed rejected every chat ("bad inbox file") with an
  error naming no ticket or chat, which the hub skipped, so the page
  showed the thinking dots forever. Both are fixed: an error about
  nothing while a chat waits now answers that chat. A worker on a ticket
  keeps its program until the ticket is done.
- **A worker's state reads as what it does.** Beside its dot: "chat
  only" (it answers messages, takes no tickets; was "off", which read as
  the worker being off), "waiting for tickets", "working on T-3" or
  "answering you". The dot is hollow for chat only, green while waiting,
  purple and blinking while it works on a ticket or a message, amber
  while starting, red on an error; hovering it says what that means,
  and the gear menu shows the same words under Tickets (a phone has no
  hover). Waiting shows how many of the project's tickets are ready
  ("waiting · 0 ready"), so a green dot with nothing happening explains
  itself; the worker page polls the project list with the workers for it.
- **The description can change, and everyone is told without a reply.**
  `POST /api/projects/{id}` saves it. The Leader already sees the
  description on its board every round; the change also goes into its
  conversation as an `event` post so it knows the description moved and
  from what. No Leader turn runs, so nothing is spent and nothing waits.
  Workers have no standing context to update: each ticket and chat
  message now carries the current description (`worker.Message.Brief`,
  in the ticket prompt), and a chat says it only when it is new or
  changed since the chat last heard it (`chatState.Brief`, `briefNote`).
  The worker's page shows a "Project description changed" line. A ticket
  already running keeps the old description until its next one.
- **`/clear` starts a new session without deleting the old one.** The
  composer runs a message that is exactly a known command (`web/slash.js`;
  typing `/` lists them with the top match highlighted; Enter or Tab
  fills it in and Enter on a whole command runs it, so a command is
  never run by a half-typed prefix; `/help` lists them in the log). On a project it appends a `clear` post to the
  Leader's conversation, and `currentSession` (the Leader's history) and
  `leaderPosts` (the page) read only what follows the last one. On a
  worker it empties the Sprite's `state/chat.json` (the worker's chat
  memory) and logs a `clear` line, after which `history` starts. Kept
  rather than deleted so a later view can list past sessions (backlog).
  A worker is not cleared while it answers: the answer would save the old
  conversation back over the empty one. A plain conversation's `/clear`
  is New chat: each conversation is already its own context.
- **A worker page redraws without flashing.** The log is rebuilt on
  every change; the lines already on screen are marked `still` so they
  do not replay their entrance, and only new ones fade in. Sending a
  message used to clear the page's "shown" key, which made the redraw a
  first draw and animated every line.
- **The Leader streams like a conversation.** `POST
  /api/projects/{id}/leader?stream=1` answers NDJSON through the same
  pump as `/api/turn` (`app.pump` in `server.go`): text deltas as the
  model writes them (`Messages.NewStreaming`), an `action` event as each
  tool runs (shown as a chip at once), each sentence's speech in order
  unless the agent is muted, then the saved project and `done`. It used to
  answer with the project once the whole turn was over, and the page then
  asked for the speech separately, so nothing showed until every tool
  round had finished. Measured 2026-11-24 on the Sprite (Sonnet 5.5, 6
  messages a side, a fresh throwaway project each): first text p50 2.8 s
  before (the whole turn) and 1.2 s streamed; the streamed first audio
  p50 was 3.5 s, where before it came only after the turn plus a separate
  speech request. A turn that runs tools first still shows nothing until
  its first text (7.4 s for the first message, which planned tickets),
  but its chips appear as the tools run. The turn runs to the end even if
  the page stops listening (`context.WithoutCancel`): its tools change the
  board, and a turn cut between them would leave half a plan and no reply
  saved; the poll shows the reply when it lands. Without `stream=1` the
  route still answers JSON once done, for scripts.
- `FAKE=1` runs all of it locally: workers are goroutines over folders
  (`localSprites`), the repository is a local bare one, and a scripted
  Leader and worker model stand in for Claude.
- Each project's Leader and each worker can have its own model and
  effort (the composer's model chip; ADR 0011). The worker's rides on
  every inbox message, beside the owner's prompt, rather than its
  service's `MODEL`/`EFFORT` env, so changing it needs no restart and
  reaches a worker that is busy at its next message.

## Evidence

- **Live on `hackathon`, 2026-11-24, n=1** (real Leader, a real worker
  Sprite, the demo repo): the Leader made a ready ticket in 4 s; the new
  worker Sprite was set up (create, 10 MB binary upload, token, service)
  in 4 s; the ticket was picked up 6 s after turning the worker on, done
  and pushed at 11 s, and approved by the Leader. The commit
  (`T-1: Add hello.txt with greeting line`) is on GitHub with the one file.
- The same run showed the Leader reading its own new ticket on the
  refreshed board as an existing duplicate; the board's label now says it
  includes this turn's changes.
- `fs/write` limits, 2026-11-24: with `Content-Type:
  application/octet-stream` up to 1.5 MB is accepted, 2 MB and up get 413;
  with no content type, 1 MB got 400. `exec` with `stdin=true` took 9 MB
  intact in 0.11 s. Exec answers 200 whatever the command's exit code, so
  the upload is checked by reading the file's last byte back.
- A new worker Sprite reaches the Anthropic gateway (200): the connector
  works org-wide, so workers need no key.
- Removing a worker while it was still setting up, 2026-11-25, left its
  Sprite running with no worker (seen live: `-2` stayed after a delete
  clicked right after +). `remove` ran before `setup` had created the
  Sprite; `setup` now deletes the Sprite when the worker is gone by the
  time it finishes (`TestRemoveWhileSettingUp`).
- **The empty reply, 2026-11-25, Sonnet 5.5:** a worker answered
  "Hello" with nothing: `stop_reason: refusal`, category
  `reasoning_extraction`, 0 output tokens. Replaying its `chat.json` on
  the worker gave the same refusal at every effort, with and without
  tools, and with the one replayed thinking block stripped. "Hello" alone
  was answered. Any one note was fine; two notes with their steps written
  as the assistant's text (a "Continue" run and a ticket run) were
  declined. With only the outcome in the assistant turn, or the steps
  moved to the user turn, the full history was answered, 3 of 3 each,
  against 3 of 3 refusals as it was. A replayed trace of the model's own
  steps reads like a request to reproduce its reasoning.
- `TestWorkersEndToEnd` (`go test -race`) runs the whole loop in FAKE mode
  with real git: two workers, the third refused, single mode turning off,
  a question, the user's answer, the Leader resolving it, the worker
  carrying on, both commits in the repo.

## Exceptions to [0001](0001-sprites-connector-gateway.md)

- Creating Sprites needs a **Sprites API token** on the hub (there is no
  Sprites connector, and Sprites has no secrets store: a service's
  environment is part of its definition). It lives in
  `~/voice/sprites.token` on the hub Sprite, mode 0600, named by
  `SPRITES_TOKEN_FILE`, and is used only to create and destroy Sprites
  named `worker-<user hash>-<n>`. It is outside `data/`, so it is never
  mirrored, and never in the repo, `sprite.mk` or the service definition.
- Nothing on the hub can read it out: the page is served from the binary,
  disk reads are limited to fixed files and pattern-checked IDs, and the
  hub's Claude (chat and Leader) has **no file or shell tools**. Those
  tools exist only on worker Sprites, which never hold the token. Keep it
  that way: a Leader with bash could read the token.
- **A GitHub token** instead of the GitHub connector, whose default scopes
  (`repo`, `read:org`) reach every repo the account can see. The token is
  in `~/voice/github.token` on the hub (0600, `GITHUB_TOKEN_FILE`), copied
  to each worker when it is created, and used only through a git
  credential helper and the API's `Authorization` header, never in a URL.
  A worker runs bash, so it can read the token; accepted because it reaches
  one repo and expires 2026-12-24.

## Verified before building

- ~~GitHub access~~ Verified 2026-11-24 from `hackathon`: the token reads
  the demo repo and gets 404 on any other; `git push` to `main` (1.2 s),
  a branch push, opening and closing a pull request through the API, and
  deleting the branch all worked.
- ~~That a Sprites token can create and destroy a Sprite from inside
  `hackathon`~~ Verified 2026-11-24: with `Authorization: Bearer <token>`,
  `POST /v1/sprites {"name":"worker-test"}` returned 201 in 0.2-0.3 s, the
  first `POST /v1/sprites/worker-test/exec` (cold start included) 200 in
  0.1 s, `DELETE /v1/sprites/worker-test` 204 in 0.2-0.3 s. A new Sprite has
  8 CPUs, 16 GB, 99 GB disk, and `claude`, `go`, `git`, `python3`, `node`
  already installed. The token sees the whole org (it listed `hackathon`),
  so the `worker-` name check in our code is the only fence.
- ~~How a worker reaches the hub~~ Spiked 2026-11-24 from a fresh
  `worker-test`: the hub's private URL answers 302 to the Sprites sign-in
  page, and there is no private network between Sprites (`hackathon` and
  `hackathon.internal` do not resolve). A Sprites token as `Bearer` does
  get through to the app, but that token is org-wide (it can delete
  `hackathon`), so it never goes on a worker. Exec, by contrast, streams
  output live (three 1 s ticks arrived over 3.06 s) and the API also has
  `fs/read`, `fs/write`, services and a per-Sprite network policy, so the
  hub drives the workers instead. A public hub URL would also work (the
  app has its own logins) but the URL stays private for now.
- ~~If the hub restarts mid-ticket~~ Spiked 2026-11-24 on `worker-test`:
  - **One exec per ticket fails.** A 30 s exec whose client was killed
    after 5 s stopped about 4 s later (9 ticks of 30), and the exec list
    was empty, so there was nothing to re-attach to. A `setsid nohup`
    child of an exec was killed when the exec returned.
  - **A service survives.** A service started with `PUT
    services/ticket` kept writing with no connection open (13, 25, then 47
    lines at 8, 20 and 45 s), its log was readable afterwards with `logs?lines=`,
    and `GET services/ticket` showed it running. A service is restarted
    when it exits (`restart_count` 1, so the 40-line loop wrote 47), so the
    worker program is a long-running daemon, not a per-ticket script.
  - A public hub with workers polling it would also survive restarts; it
    was not chosen because the API path needs no new public routes and no
    credential on the worker.
- ~~The inbox and outbox~~ Spiked 2026-11-24 on `worker-test` with a
  shell stand-in for the worker service:
  - `PUT fs/write?path=...&mkdir=true` (raw bytes) then `POST fs/rename`
    (`{"source","dest"}`) hands over a ticket atomically; the worker never
    sees a half-written file.
  - Ticket written to its `done` event read back with `fs/read`: 1076 ms,
    of which 900 ms was the stand-in's own sleeps (about 200 ms of API and
    polling).
  - `fs/read` honours `Range: bytes=<n>-` (206), so the hub catches up from
    the byte offset it last stored, not the whole file.
  - Live follow works with a Go-style duration: `services/worker/logs?
    lines=1&duration=4s` stayed open 4.07 s and streamed each tick as it
    was written. A bare number (`4`, `4000`) returns at once. The hub
    re-opens the follow in a loop and uses the outbox for anything missed.
- The network policy: limiting each worker's outbound traffic to GitHub
  and the gateway.
