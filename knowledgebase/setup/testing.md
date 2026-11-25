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
