# HTTP routes

Everything under `/api/` needs a signed-in session cookie and returns 401
without one. The page is the only client.

| Route | What it does |
|---|---|
| `GET /login`, `POST /login`, `POST /logout` | Sign in and out (form post: `name`, `password`). |
| `GET /healthz` | `ok`, no login. |
| `GET /api/me` | The user's name, fake mode, the default voice and speed, and the voice list. |
| `POST /api/turn` | One turn. Body: a WAV (`audio/wav`) or typed text (`text/plain`). `?c=<id>` continues a conversation; `?speak=0` skips speech. Header `X-Timezone` sets the search location. Returns NDJSON events, below. |
| `POST /api/speak` | Speech for a reply's text (the read-aloud button, voice previews). `?voice=` and `?speed=` pick the voice; `/api/turn` takes them too. |
| `GET /api/conversations` | The user's conversations, newest first, without messages. |
| `GET /api/conversations/{id}`, `DELETE ...` | One conversation, or delete it. |
| `GET /api/memory`, `POST /api/memory` | List facts; add one (`text/plain`). |
| `DELETE /api/memory`, `DELETE /api/memory/{id}` | Forget everything; forget one. |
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
