# HTTP routes

Everything under `/api/` needs a signed-in session cookie and returns 401
without one. The page is the only client.

| Route | What it does |
|---|---|
| `GET /login`, `POST /login`, `POST /logout` | Sign in and out (form post: `name`, `password`). |
| `GET /healthz` | `ok`, no login. |
| `GET /api/me` | The user's name, fake mode, the default voice and speed, and the voice list. |
| `POST /api/turn` | One turn. Body: a WAV (`audio/wav`) or typed text (`text/plain`). `?c=<id>` continues a conversation; `?speak=0` skips speech. `?transcribe=1` (audio only) answers `{"text"}` with what was said and does nothing else, without counting against `TURN_LIMIT`: a project's spoken messages to its Leader go this way. Header `X-Timezone` sets the search location. Returns NDJSON events, below. |
| `POST /api/speak` | Speech for a reply's text (the read-aloud button, voice previews). `?voice=` and `?speed=` pick the voice; `/api/turn` takes them too. |
| `POST /api/clienterror` | `{"message","source","line","column","stack","page"}` from `web/errors.js`: logged as one `page error` line, at most 30 a user an hour. 204. |
| `GET /api/conversations` | The user's conversations, newest first, without messages. |
| `GET /api/conversations/{id}`, `DELETE ...` | One conversation, or delete it. |
| `GET /api/settings`, `POST /api/settings` | `{"settings", "login", "defaults"}`: the user's `name`, `timezone`, `theme` ("" system, light, dark), `accent` (`#rrggbb`, "" purple) and `prompts` (`chat`, `leader`, `ticket`, `worker_chat`; "" is the built-in one, in `defaults`). POST the whole `settings` object back; 400 on a bad zone, theme, color, a name over 60 or a prompt over 20000 characters. A prompt equal to its default is stored as "". The saved time zone wins over `X-Timezone`. |
| `GET /settings.js`, `GET /theme.js` | The Settings page's script; the theme applied before paint (public, as the login page uses it). |
| `GET /api/memory`, `POST /api/memory` | List facts; add one (`text/plain`). |
| `DELETE /api/memory`, `DELETE /api/memory/{id}` | Forget everything; forget one. |
| `GET /api/projects`, `POST /api/projects` | The user's projects (with `waiting`, decisions waiting on them, and ticket counts); create one (`{"name","brief"}`, at most 10). |
| `GET /api/projects/{id}`, `DELETE ...` | A project with its tickets, decisions, Leader chat and the user's workers; delete it (refused while a worker is on one of its tickets); its workers and their Sprites are removed too. |
| `POST /api/projects/{id}/leader` | `{"text"}` to the Leader; answers with the project once it has replied. With `?stream=1` it streams NDJSON instead, like `/api/turn`: `delta {text}`, `action {text}` per tool run, `audio {audio,mime}` per sentence (unless `?speak=0`; `voice`, `speed` as for a turn), `error {text}`, `project {project}` as saved, `done {timings}`. The turn finishes and is saved even if the client disconnects. Counts against `TURN_LIMIT`. |
| `POST /api/projects/{id}/decisions/{did}` | `{"text"}`: the user's answer in a decision's thread (a chosen option's text, or their own; a decision's `options` are its choices); the Leader then resolves it or asks a follow-up. |
| `POST /api/projects/{id}/tickets/{tid}` | `{"status", "assignee", "before", "after"}`, any of them: `before` or `after` (a ticket ID) moves it to just before or after that ticket in the priority order (the order of `tickets`; a worker takes its ready tickets top first, and the board shows each column in it), as a drag on the board does; move a ticket no worker is on (not to `in_progress` or `review`); assign it to one of the user's workers by name, or `""` for nobody (refused while the worker holds it: in progress, review, or blocked on its question). A worker takes only ready tickets assigned to it. Returns the project. |
| `GET /api/workers`, `POST /api/workers` | The user's workers; add one (at most 2), which creates its Sprite in the background. `{"project"}` is required: the worker belongs to that project for good, off until started. When it is set up, the project's Leader gets an Update and offers to start it. Removed before it is set up, its Sprite is deleted once setup ends. 503 when workers are not set up. |
| `GET /api/workers/{name}` | `{"worker", "log"}`: the worker and its newest 400 history entries (`kind` ticket, answer, say (your chat message), started, text, tool, result, question, done, replied, stopping, stopped, error, clear, brief; `project`, `ticket` or `chat` (a chat's lines carry its id), `title`, `text`, `commit` as a link when the repo's web address is known, and `tokens` on the line that ends a run: the output tokens it spent). The worker has `chat` set while a message waits for its answer and `tokens`, the output tokens spent so far by the run in hand (the worker sends a `usage` event after each model round; it is kept on the record, not logged). 404 for a worker that is not the user's. |
| `POST /api/projects/{id}` | `{"name", "brief"}`, either or both. A new name (trimmed, 80 characters at most, not empty) gives the Leader an `event` post saying so. `brief` is a new description (trimmed, 4000 characters at most). When it changed, the Leader's conversation gets an `event` post with it (no Leader turn runs) and each worker on the project a `brief` line in its log. Returns the project. Ticket and chat messages to a worker carry the current description (`brief`). |
| `POST /api/projects/{id}/leader/clear` | `/clear`: a new Leader session. Appends a `{"from":"clear"}` post (not twice in a row) and returns the project; the Leader is sent only the posts after the last one, and the page shows only those. Older posts stay in `leader`. |
| `POST /api/workers/{name}/stop` | Stop what the worker is doing: the ticket it holds, else the message it is answering. The hub writes `inbox/stop` with that id; the worker checks for it every poll, cancels the run, kills the running command with its whole process group, and sends `stopped`. A stopped ticket goes to blocked and the worker is turned off (its record's `stopped` names the ticket); the Leader is told and leaves it for the user. The worker keeps the run's conversation (`state/<ticket>.json`) and its changes, so the next chat message, or the ticket set ready again, resumes it. If the worker has not answered within 45 s it is taken as hung and its program restarted; it finds the stop file on start and ends that message as stopped without running it. A `stopping` line goes into the log at once. 400 when it is working on nothing, 404 for a worker that is not the user's. Returns `{"ok": true}`. |
| `POST /api/workers/{name}/clear` | `/clear`: the worker forgets its chat (its `state/chat.json` on the Sprite is emptied) and a `clear` line goes into its log; `GET /api/workers/{name}` returns only the lines after the last one. 400 while it answers a message (the answer would write the old chat back), 404 for a worker that is not the user's. Returns `{"ok": true}`. |
| `POST /api/workers/{name}/chat` | `{"text"}`: a message to the worker, answered on its Sprite from its checkout (after the ticket it is on, if any). Returns `{"chat": id}` at once; the answer arrives in the worker's log as `text`/`tool` lines and a `replied` line with that id. 400 when empty or the worker is still starting, 404 for a worker that is not the user's, 429 past the daily limit. A second message while one waits is queued behind it. After a Stop (the worker's `stopped` is set and the ticket is still blocked on it), the text goes to that ticket instead, as a `resume` message: the ticket goes back to in progress, the worker's service starts, the log gets a `say` line with the ticket's id, and `{"chat": ""}` is returned, since the answer is the ticket's own run. |
| `POST /api/workers/{name}`, `DELETE ...` | `{"mode":"off"\|"single"\|"continuous"}` (a `project` other than the worker's own is refused: workers do not move); remove a worker and its Sprite (its tickets become unassigned; the one it holds goes back to ready). |
| `GET /api/mirror` | Backup state: `on`, `synced` (last time nothing was waiting), `pending`, `failing`. |

## Turn events (`POST /api/turn`)

One JSON object per line, in order:

| Event | Meaning |
|---|---|
| `conversation` | The conversation's ID (new on a first turn). |
| `transcript` | What the user said. |
| `delta` | Reply text as it streams. |
| `searching` | A web search started. |
| `memory` | A fact was saved or forgotten (the chip under the reply). |
| `audio` | One sentence's speech, in order. |
| `error`, `empty` | The turn failed, or nothing was heard. |
| `done` | The end, with the turn's timings. |
