# Testing and measuring

## Unit tests

```bash
make test    # go vet and go test -race
```

Every change to stored data or the turn protocol comes with a test.

`TestWorkersEndToEnd` (`projects_test.go`) runs the whole projects loop
in FAKE mode with real git: the Leader makes tickets, two local workers
take them, a worker asks a question, the user answers, the Leader resolves
it, and both commits land in a local bare repo. It needs `git` on the
path.

`TestIdleWorkersSleep` (`projects_test.go`) counts every call that reaches
a worker's Sprite: three dispatcher ticks over an idle worker, with a new
worker program waiting, make none (each would wake a cold Sprite); a ready
ticket for it makes the program update happen then. `TestWorkerPick`
(`settings_test.go`) checks a worker's model and effort ride on its
messages.

Stop is covered on both sides. `TestStop` (`worker/worker_test.go`) runs a
fake chat whose command is `sleep 59.71 & sleep 59.71` (the fake model
runs it when the message says "sleep") and checks that a stop file naming
another message is dropped, that one naming the run ends it as `stopped`
within a poll with no `sleep 59.71` left running (the process group is
killed, background children included), and that a stop written before a
message starts (a hung worker restarted) ends it without running it.

Declined replies: `TestChatRefusal` (`worker/worker_test.go`) sends a
chat the fake model refuses ("refuse" in the message) and checks it ends
as an `error` naming the category with nothing saved to `chat.json`.
`TestRefold` reads ticket notes saved in the old shape (steps in the
assistant turn) and checks they come back with the steps in the user
turn; the resume test checks new notes are written that way.
`TestStopResume` (`worker/worker_test.go`) stops a ticket mid-command
(a title with "sleep") with a file left half written, checks the run is
saved, runs another ticket in between (the half-done file goes into a
`wip-T-3` stash), resumes with "continue" and checks the commit has both
the half-done file and the finished work, the stash is gone, and the
chat's memory holds a note per run. `TestStopRun` (`projects_test.go`)
checks the hub refuses an idle worker, writes the stop file with the
ticket's id, on `stopped` blocks the ticket, turns the worker off and logs
the run's tokens, that the log alone finds the stopped ticket when the
record has lost it, and then that a chat message becomes a `resume` of that
ticket. `TestTicketOrder`
covers `place` and `prioritize`. `TestWorking` checks the hold's progress
test: a quiet run is not working, a command in flight or an event is.

## The page (`make smoke`)

```bash
make smoke   # headless Chrome against a FAKE server; needs Chrome and node
```

`smoke/smoke.mjs` starts its own FAKE server (fresh data folder, free
port) and headless Chrome (fresh profile), opens home, a conversation
link, and a project's Leader, Board, Decisions and New project at desktop
and phone widths, adds a worker that finishes a ticket and opens its
page (nested under its project in the sidebar, the composer addressed to
it), sends it a message and waits for its answer and the read-aloud
button, opens its gear, checks the Leader is told of a new worker and starts it on "start worker 1", answers a decision by its option button (after "Chat with the Leader about this" opens the chat), renders a Markdown sample (and checks raw HTML stays text), checks the board (a worker pill on each assigned card, the filter, a ticket in the right-hand panel, unassign and assign there, a stranger's worker refused, Escape, the panel full screen on a phone; a click on the dimmed board closing the drawer at 1000px; `SHOTS` saves `board-panel-1400.png`, `-1000.png` and `-390.png`), edits the
project's description (the Leader's Update and the worker's
line), runs `/help` (the `/` menu, its highlight, Enter filling then running)
and `/clear` there and on the Leader (the
emptied log, the kept posts), types a message in a new conversation and to a project's Leader and
checks each reply fades in as it streams (the Leader's in pieces, with its chips) (and that the Voice button is an icon
only), leaves a project and a worker page from the sidebar, changes the
hash in place, drags a card within a column and to another and checks a
held one cannot leave its column, renames the project through its sheet,
checks the first project tab says Leader, that Back and Forward move
between a project's views, and that worker steps name their tool (and
the ticket shows as an Assigned card), checks a reply's read-aloud button clears the composer in a 330 px tall
window, checks that a worker needs a project and cannot move, that there is no
Workers section and each project has a +, that Board and Decisions search
narrow as you type (Escape clears), that the name opens Settings, dark
and blue apply and save, a prompt saves, the voice and speed save to the
account from the Voice tab (and are gone from the composer's menu, which
links there), changing the voice plays nothing while Play and Stop control
a sample, the status pill sits left of the tabs, a
model and effort save, the composer's model chip saves a chat's, a
Leader's and a worker's own (an unknown model is a 400), Usage shows today's turns and a row per source and
7 days, a daily turn limit makes the next turn a 429, and Memory is its own
page with no tabs (`SHOTS` saves `settings-appearance-1400.png` and
`settings-usage-1400.png`), checks an idle page (grace ended, no worker busy) sends no request for
11 s and that showing the tab again refreshes it, and fails on any script error or a part that did not load. It
also throws an error in the page on purpose and expects the server to log
it (see Page errors). It exists because a start-up error (127d1c3) left
the conversation list empty and the Go tests never run the page; with
that bug put back it fails 64 checks. `CHROME=` overrides the browser's
path; `SHOTS=<folder>` saves a screenshot of each page. Run it with every change under `web/`.

## Page errors in the log

`web/errors.js` loads first and sends the page's uncaught errors and
unhandled rejections to `POST /api/clienterror`, which logs one line each
(`<user>: page error: <message> at <file>:<line> on "<hash>"; stack: ...`),
at most 30 a user an hour. `make logs | grep "page error"` shows what
broke in a judge's browser.

## Locally, with no keys

```bash
make fake    # http://127.0.0.1:8080, login judge / test
```

For a throwaway server that does not touch `data/`:

```bash
FAKE=1 USERS=judge:test ADDR=127.0.0.1:8091 DATA_DIR=$(mktemp -d) ./bin/voice
kill $(lsof -ti tcp:8091 -sTCP:LISTEN)    # stop it by its port
```

Add `MIRROR_URL=file://$(mktemp -d)` to try the backup against a folder.

Projects work in FAKE mode too: workers run as goroutines under
`DATA_DIR/fake-sprites` and push to `DATA_DIR/fake-repo.git`. Tell the
Leader "ask me ..." to open a decision, or put "ask" in a ticket's text to
make the worker ask a question.

## On the Sprite

These scripts run on the Sprite, against the live server, and spend real
Deepgram and Anthropic credit. Copy them over first
(`sprite file push -s hackathon bench.sh /home/sprite/voice/bench.sh`).

| Script | What it measures |
|---|---|
| `bench.sh` | Speaks each question with Deepgram, sends it as a judge would, prints the first chunk and the timings. `to first audio` is the number that matters. |
| `memcheck.sh` | Whether Claude saves a memory when it should: 8 cases that should, 12 that should not. Cleans up after itself. |
| `stt_ab.py`, `tts_ab.py` | Deepgram settings, interleaved A/B. |
| `effort_ab.py`, `search_ab.py` | Claude effort level and web search version, A/B. |
| `leader_bench.py` | `python3 leader_bench.py <label> <stream 0\|1>` on the Sprite: 6 messages to the Leader of a new throwaway project, ms to first text and first audio. Reads the judge password from `~/voice/users.txt` itself. Delete the project after. |

Pass the password as an argument rather than echoing it:

```bash
sprite exec -s hackathon -- sh -c 'cd ~/voice && PASSWORD="$1" DEEPGRAM_BASE="$2" ./bench.sh' _ "$P" "$D"
```

## Rules

- Never claim a latency change without measuring it on the Sprite.
- Changes to the brain need about 20 turns per side: Sonnet's spread (2 to
  5 s to first audio) hides smaller differences in 5 or 10 turns.
- Behaviour checks (does it call the right tool?) are fine at 2 to 3 tries
  per case.
- Write the result, the date and n into the feature's ADR.
