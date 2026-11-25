package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/josephspurrier/flyio-hackathon-2026/worker"
)

// maxClip matches the gateway's 8 MB request limit for Deepgram: about four
// minutes of 16 kHz mono WAV, far longer than one spoken turn.
const maxClip = 8 << 20

type app struct {
	cfg   config
	auth  *auth
	stt   transcriber
	tts   synthesizer
	brain brain
	store *store
	mem   *memories
	// settings are each user's Settings page (settings.go).
	settings *settingsStore
	usage    *usageStore // turns and tokens per day (usage.go)

	projects *projectStore
	leader   leader
	workers  *drivers // nil when workers are not set up
	pageErrs *pageErrors
}

var loginTmpl = template.Must(template.ParseFS(webFS, "web/login.html"))

func (a *app) routes() http.Handler {
	static, _ := fs.Sub(webFS, "web")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", a.loginPage)
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("POST /logout", a.logout)
	// Icons are public: the sign-in page shows them too. The PNGs are
	// icon.svg rendered at 32 and 180 px (Safari and the iOS home screen
	// want bitmaps); redraw them if the SVG changes.
	mux.Handle("GET /icon.svg", http.FileServerFS(static))
	mux.Handle("GET /apple-touch-icon.png", http.FileServerFS(static))
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		http.ServeFileFS(w, r, static, "favicon.png")
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	mux.Handle("GET /{$}", a.page(static, "index.html"))
	mux.Handle("GET /app.js", a.page(static, "app.js"))
	mux.Handle("GET /projects.js", a.page(static, "projects.js"))
	mux.Handle("GET /errors.js", a.page(static, "errors.js"))
	mux.Handle("GET /workers.js", a.page(static, "workers.js"))
	mux.Handle("GET /slash.js", a.page(static, "slash.js"))
	mux.Handle("GET /settings.js", a.page(static, "settings.js"))
	// Public: the sign-in page applies the saved theme too.
	mux.Handle("GET /theme.js", http.FileServerFS(static))
	// no-store like the scripts beside it: a browser holding an old
	// stylesheet against new markup draws the new parts wrongly.
	mux.Handle("GET /style.css", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFileFS(w, r, static, "style.css")
	}))
	mux.Handle("GET /api/me", a.api(a.me))
	mux.Handle("GET /api/settings", a.api(a.getSettings))
	mux.Handle("POST /api/settings", a.api(a.saveSettings))
	mux.Handle("GET /api/usage", a.api(a.getUsage))
	mux.Handle("POST /api/clienterror", a.api(a.clientError))
	mux.Handle("GET /api/conversations", a.api(a.listConversations))
	mux.Handle("GET /api/conversations/{id}", a.api(a.getConversation))
	mux.Handle("DELETE /api/conversations/{id}", a.api(a.deleteConversation))
	mux.Handle("POST /api/conversations/{id}", a.api(a.pickConversation))
	mux.Handle("POST /api/turn", a.api(a.turn))
	mux.Handle("POST /api/speak", a.api(a.speak))
	mux.Handle("GET /api/memory", a.api(a.listMemory))
	mux.Handle("GET /api/mirror", a.api(a.mirrorStatus))
	mux.Handle("POST /api/memory", a.api(a.addMemory))
	mux.Handle("DELETE /api/memory", a.api(a.clearMemory))
	mux.Handle("DELETE /api/memory/{id}", a.api(a.deleteMemory))
	mux.Handle("GET /api/projects", a.api(a.listProjects))
	mux.Handle("POST /api/projects", a.api(a.createProject))
	mux.Handle("GET /api/projects/{id}", a.api(a.getProject))
	mux.Handle("DELETE /api/projects/{id}", a.api(a.deleteProject))
	mux.Handle("POST /api/projects/{id}", a.api(a.editProject))
	mux.Handle("POST /api/projects/{id}/leader", a.api(a.leaderChat))
	mux.Handle("POST /api/projects/{id}/leader/clear", a.api(a.clearLeader))
	mux.Handle("POST /api/projects/{id}/decisions/{did}", a.api(a.answerDecision))
	mux.Handle("POST /api/projects/{id}/tickets/{tid}", a.api(a.moveTicket))
	mux.Handle("GET /api/workers", a.api(a.listWorkers))
	mux.Handle("POST /api/workers", a.api(a.addWorker))
	mux.Handle("GET /api/workers/{name}", a.api(a.getWorker))
	mux.Handle("POST /api/workers/{name}/chat", a.api(a.chatWorker))
	mux.Handle("POST /api/workers/{name}/clear", a.api(a.clearWorker))
	mux.Handle("POST /api/workers/{name}/stop", a.api(a.stopWorker))
	mux.Handle("POST /api/workers/{name}", a.api(a.setWorker))
	mux.Handle("DELETE /api/workers/{name}", a.api(a.removeWorker))
	return securityHeaders(mux)
}

// page serves a file to a logged-in user and sends anyone else to /login.
func (a *app) page(static fs.FS, name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.auth.user(r) == "" {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFileFS(w, r, static, name)
	})
}

func (a *app) api(h func(w http.ResponseWriter, r *http.Request, user string)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := a.auth.user(r)
		if user == "" {
			http.Error(w, "not logged in", http.StatusUnauthorized)
			return
		}
		h(w, r, user)
	})
}

func (a *app) loginPage(w http.ResponseWriter, r *http.Request) {
	if a.auth.user(r) != "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	loginTmpl.Execute(w, map[string]string{})
}

func (a *app) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if a.auth.blocked(ip) {
		w.WriteHeader(http.StatusTooManyRequests)
		loginTmpl.Execute(w, map[string]string{"Error": "Too many tries. Wait fifteen minutes and try again."})
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if !a.auth.check(name, r.FormValue("password")) {
		a.auth.fail(ip)
		log.Printf("login failed for %q from %s", name, ip)
		w.WriteHeader(http.StatusUnauthorized)
		loginTmpl.Execute(w, map[string]string{"Error": "That name and password don't match.", "Name": name})
		return
	}
	log.Printf("login: %s from %s", name, ip)
	a.auth.issue(w, r, name)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *app) logout(w http.ResponseWriter, r *http.Request) {
	a.auth.clear(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func (a *app) me(w http.ResponseWriter, r *http.Request, user string) {
	writeJSON(w, map[string]any{"name": user, "fake": a.cfg.Fake,
		"speed": a.cfg.TTSSpeed, "voice": a.cfg.TTSVoice, "voices": voices})
}

// choice is the voice and speed to read in: what the page asked for (a
// voice's preview), else the user's Settings, else the hub's ("" here).
func (a *app) choice(r *http.Request, user string) voiceChoice {
	q := r.URL.Query()
	s := a.settings.get(userHash(user))
	return voiceChoice{Voice: ttsVoice(orDefault(q.Get("voice"), s.Voice)), Speed: ttsSpeed(orDefault(q.Get("speed"), s.Speed))}
}

// speak reads text aloud: the speaker button under a reply, and the voice
// preview in Settings. It streams the same audio events as a turn, one per
// sentence, in order, then done. Sentences are synthesized a few at a time,
// so the first is heard while later ones are made, without firing dozens of
// requests at Deepgram for a long reply.
func (a *app) speak(w http.ResponseWriter, r *http.Request, user string) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxTyped))
	if err != nil {
		http.Error(w, "text too long", http.StatusRequestEntityTooLarge)
		return
	}
	var cut sentences
	parts := cut.push(string(body))
	if s := cut.flush(); s != "" {
		parts = append(parts, s)
	}
	vc := a.choice(r, user)
	ctx := r.Context()
	results := make([]chan synthResult, len(parts))
	for i := range results {
		results[i] = make(chan synthResult, 1)
	}
	slots := make(chan struct{}, 4)
	go func() {
		for i, s := range parts {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			go func() {
				defer func() { <-slots }()
				b, mime, err := a.tts.Synthesize(ctx, s, vc)
				results[i] <- synthResult{b, mime, err}
			}()
		}
	}()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	for _, res := range results {
		var r synthResult
		select {
		case r = <-res:
		case <-ctx.Done():
			return
		}
		if r.err != nil {
			log.Printf("%s: read aloud: %v", user, r.err)
			enc.Encode(event{Type: "error", Text: "I couldn't read that aloud."})
			return
		}
		enc.Encode(event{Type: "audio", Audio: base64.StdEncoding.EncodeToString(r.audio), Mime: r.mime})
		if flusher != nil {
			flusher.Flush()
		}
	}
	enc.Encode(event{Type: "done"})
}

// ttsSpeed checks a speaking rate chosen in the page. Deepgram takes 0.7 to
// 1.5; anything else (or nothing) means the server's TTS_SPEED.
func ttsSpeed(s string) string {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || !(f >= 0.7 && f <= 1.5) { // also rejects NaN
		return ""
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func (a *app) listConversations(w http.ResponseWriter, r *http.Request, user string) {
	cs, err := a.store.list(user)
	if err != nil {
		http.Error(w, "could not list conversations", http.StatusInternalServerError)
		return
	}
	writeJSON(w, cs)
}

func (a *app) getConversation(w http.ResponseWriter, r *http.Request, user string) {
	c, err := a.store.get(user, r.PathValue("id"))
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeJSON(w, c)
}

// pickConversation sets a conversation's own model and effort:
// {"model", "effort"}, "" for the user's Settings.
func (a *app) pickConversation(w http.ResponseWriter, r *http.Request, user string) {
	var p modelPick
	if err := readJSON(r, &p); err != nil {
		httpErr(w, err)
		return
	}
	if err := p.check(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c, err := a.store.setPick(user, r.PathValue("id"), p)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	c.Messages = nil
	writeJSON(w, c)
}

func (a *app) deleteConversation(w http.ResponseWriter, r *http.Request, user string) {
	if err := a.store.delete(user, r.PathValue("id")); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) listMemory(w http.ResponseWriter, r *http.Request, user string) {
	ms, err := a.mem.list(user)
	if err != nil {
		http.Error(w, "could not read memory", http.StatusInternalServerError)
		return
	}
	writeJSON(w, ms)
}

// mirrorStatus says whether the Tigris backup is on and current, for
// Settings. It is the same for every user and names no file.
func (a *app) mirrorStatus(w http.ResponseWriter, r *http.Request, user string) {
	writeJSON(w, a.store.mirror.status())
}

// addMemory saves a fact typed in the Memory panel (a text/plain body).
func (a *app) addMemory(w http.ResponseWriter, r *http.Request, user string) {
	b, err := io.ReadAll(io.LimitReader(r.Body, 4*maxMemoLen))
	if err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	x, err := a.mem.add(user, string(b))
	if errors.Is(err, errDuplicate) {
		err = nil
	}
	switch {
	case errors.Is(err, errMemoryFull):
		http.Error(w, "Memory is full. Remove something first.", http.StatusConflict)
	case err != nil:
		http.Error(w, "Could not save that.", http.StatusBadRequest)
	default:
		writeJSON(w, x)
	}
}

func (a *app) deleteMemory(w http.ResponseWriter, r *http.Request, user string) {
	if _, err := a.mem.remove(user, r.PathValue("id")); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) clearMemory(w http.ResponseWriter, r *http.Request, user string) {
	if err := a.mem.clear(user); err != nil {
		http.Error(w, "could not clear memory", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// event is one line of the turn's NDJSON response.
type event struct {
	Type    string         `json:"type"`
	Text    string         `json:"text,omitempty"`
	ID      string         `json:"id,omitempty"`
	Audio   string         `json:"audio,omitempty"`
	Mime    string         `json:"mime,omitempty"`
	Timings map[string]int `json:"timings,omitempty"`
	Project *projectView   `json:"project,omitempty"` // the Leader's turn ends with the project as saved
}

// maxTyped caps a typed message; a spoken turn is capped by maxClip.
const maxTyped = 8000

// turn takes one message, spoken (an audio/wav body) or typed (text/plain),
// in conversation ?c=<id> (a new one when empty), and streams back NDJSON:
//
//	conversation {id}   when a new conversation was made for this turn
//	transcript {text}   what was heard, for a spoken turn
//	delta {text}        reply text as it is written
//	searching           a web search started
//	memory {text}       a fact was saved or forgotten ("Remembered: ...")
//	audio {audio,mime}  each sentence's speech, in order (unless ?speak=0)
//	done {timings}
//
// Sentences are synthesized in parallel as they are written but sent in
// order, so the first is heard while later ones are still being made.
//
// With ?transcribe=1 it only transcribes (see transcribeOnly).
func (a *app) turn(w http.ResponseWriter, r *http.Request, user string) {
	if r.URL.Query().Get("transcribe") == "1" {
		a.transcribeOnly(w, r, user)
		return
	}
	start := time.Now()
	speak := r.URL.Query().Get("speak") != "0"
	vc := a.choice(r, user)
	conv, err := a.store.get(user, r.URL.Query().Get("c"))
	newConv := false
	if errors.Is(err, errNotFound) && r.URL.Query().Get("c") == "" {
		conv, err = a.store.create(user)
		newConv = true
	}
	if err != nil {
		http.Error(w, "no such conversation", http.StatusNotFound)
		return
	}
	// A new chat's model and effort, picked before its first message,
	// come with that message.
	if q := r.URL.Query(); newConv && (q.Get("model") != "" || q.Get("effort") != "") {
		p := modelPick{q.Get("model"), q.Get("effort")}
		if err := p.check(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if c, err := a.store.setPick(user, conv.ID, p); err == nil {
			conv = c
		}
	}
	if !a.spend(w, user) {
		return
	}
	spoken := strings.HasPrefix(r.Header.Get("Content-Type"), "audio/")
	limit := int64(maxTyped)
	if spoken {
		limit = maxClip
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		http.Error(w, "message too large", http.StatusRequestEntityTooLarge)
		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	// Ask proxies not to buffer, or the first sentence waits for the last.
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	send := func(e event) {
		enc.Encode(e)
		if flusher != nil {
			flusher.Flush()
		}
	}
	ms := func(t time.Time) int { return int(t.Sub(start).Milliseconds()) }
	timings := map[string]int{}

	// The page aborts the request when the user talks over the reply; the
	// context then stops Claude and any synthesis still running.
	ctx := r.Context()

	if newConv {
		send(event{Type: "conversation", ID: conv.ID})
	}
	said := string(body)
	if spoken {
		said, err = a.stt.Transcribe(ctx, body)
		timings["stt"] = ms(time.Now())
		if err != nil {
			log.Printf("%s: transcribe: %v", user, err)
			send(event{Type: "error", Text: "I couldn't transcribe that."})
			return
		}
	}
	said = strings.TrimSpace(said)
	if said == "" {
		send(event{Type: "empty"})
		return
	}
	if spoken {
		send(event{Type: "transcript", Text: said})
	}

	history := append(conv.history(), anthropicUser(said))
	deltas := make(chan piece)
	type replyResult struct {
		text string
		err  error
	}
	replied := make(chan replyResult, 1)
	go func() {
		set := a.settings.get(userHash(user))
		you := prefs{TZ: set.Timezone, Name: set.Name, Prompt: set.Prompts.Chat, Model: orDefault(conv.Model, set.Model), Effort: orDefault(conv.Effort, set.Effort),
			spent: func(m *anthropic.Message) { a.usage.addMessage(userHash(user), "chat", m) }}
		if you.TZ == "" {
			you.TZ = r.Header.Get("X-Timezone")
		}
		text, err := a.brain.Reply(ctx, history, you, memoryTools{user, a.mem}, deltas)
		replied <- replyResult{text, err}
	}()
	notes := a.pump(ctx, user, vc, speak, deltas, send, func(k string) { timings[k] = ms(time.Now()) })
	rr := <-replied
	reply, replyErr := rr.text, rr.err
	if replyErr != nil && ctx.Err() == nil {
		log.Printf("%s: reply: %v", user, replyErr)
		msg := "Something went wrong writing the reply."
		var no *worker.RefusalError
		if errors.As(replyErr, &no) {
			msg = "The model declined to answer this (" + orDefault(no.Category, "no reason given") + "). Nothing was saved: rephrase it, or start a new chat."
		}
		send(event{Type: "error", Text: msg})
	}
	if ctx.Err() != nil {
		log.Printf("%s: turn interrupted after %d ms", user, ms(time.Now()))
		return
	}
	if reply != "" {
		if _, err := a.store.add(user, conv.ID, said, reply, notes); err != nil {
			log.Printf("%s: save conversation: %v", user, err)
		}
	}
	timings["total"] = ms(time.Now())
	send(event{Type: "done", Timings: timings})
	log.Printf("%s: %q -> %q %v", user, said, reply, timings)
}

// pump streams a reply as it is written, for a conversation's turn and
// the Leader alike: each piece of text goes out at once as a delta event,
// and, when speak is set, each sentence is synthesized in parallel as it
// completes and its audio sent in order, so the first sentence is heard
// while later ones are still being written. A web search starting, a
// memory saved and a Leader's tool action go out as their own events.
// send is the only writer of the response. mark records the time of
// llm_first_text and first_audio. It returns when deltas is closed and
// every sentence's audio has been sent (or ctx ends), with the memory
// notes seen.
func (a *app) pump(ctx context.Context, user string, vc voiceChoice, speak bool, deltas <-chan piece, send func(event), mark func(string)) []string {
	shown := make(chan event, 64)
	type queued struct {
		text  string
		audio chan synthResult
	}
	queue := make(chan queued, 16)
	// notes is written by the goroutine below and read only after it has
	// closed shown, which the send loop waits for.
	var notes []string
	go func() {
		defer close(queue)
		defer close(shown)
		var cut sentences
		say := func(s string) {
			res := make(chan synthResult, 1)
			go func() {
				b, mime, err := a.tts.Synthesize(ctx, s, vc)
				res <- synthResult{b, mime, err}
			}()
			queue <- queued{s, res}
		}
		first := true
		for d := range deltas {
			if d.Searching {
				shown <- event{Type: "searching"}
				continue
			}
			if d.Memory != "" {
				notes = append(notes, d.Memory)
				shown <- event{Type: "memory", Text: d.Memory}
				continue
			}
			if d.Action != "" {
				shown <- event{Type: "action", Text: d.Action}
				continue
			}
			if first {
				mark("llm_first_text")
				first = false
			}
			shown <- event{Type: "delta", Text: d.Text}
			if !speak {
				continue
			}
			for _, s := range cut.push(d.Text) {
				say(s)
			}
		}
		if s := cut.flush(); s != "" && speak {
			say(s)
		}
	}()

	// Text goes out as soon as it is written; each sentence's audio goes out
	// in order once it is ready. Both share the one response, so this loop
	// is the only writer.
	firstAudio := true
	var pending []queued
	for shown != nil || queue != nil || len(pending) > 0 {
		var ready chan synthResult
		if len(pending) > 0 {
			ready = pending[0].audio
		}
		select {
		case e, ok := <-shown:
			if !ok {
				shown = nil
				continue
			}
			send(e)
		case s, ok := <-queue:
			if !ok {
				queue = nil
				continue
			}
			pending = append(pending, s)
		case res := <-ready:
			pending = pending[1:]
			if res.err != nil {
				if ctx.Err() == nil {
					log.Printf("%s: synthesize: %v", user, res.err)
				}
				continue
			}
			if firstAudio {
				mark("first_audio")
				firstAudio = false
			}
			send(event{Type: "audio", Audio: base64.StdEncoding.EncodeToString(res.audio), Mime: res.mime})
		}
	}
	return notes
}

// transcribeOnly is a turn with ?transcribe=1: it answers {"text": ...}
// with what was said and calls nothing else. The project page uses it to
// talk to the Leader, whose own route spends the daily allowance, so
// transcribing alone does not.
func (a *app) transcribeOnly(w http.ResponseWriter, r *http.Request, user string) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "audio/") {
		http.Error(w, "send audio", http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxClip))
	if err != nil {
		http.Error(w, "message too large", http.StatusRequestEntityTooLarge)
		return
	}
	said, err := a.stt.Transcribe(r.Context(), body)
	if err != nil {
		log.Printf("%s: transcribe: %v", user, err)
		http.Error(w, "I couldn't transcribe that.", http.StatusBadGateway)
		return
	}
	writeJSON(w, map[string]string{"text": strings.TrimSpace(said)})
}

type synthResult struct {
	audio []byte
	mime  string
	err   error
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		h.ServeHTTP(w, r)
	})
}

func anthropicUser(text string) anthropic.MessageParam {
	return anthropic.NewUserMessage(anthropic.NewTextBlock(text))
}
