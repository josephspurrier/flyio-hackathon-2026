package main

import (
	"encoding/base64"
	"encoding/json"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// maxClip matches the gateway's 8 MB request limit for Deepgram: about four
// minutes of 16 kHz mono WAV, far longer than one spoken turn.
const maxClip = 8 << 20

type app struct {
	cfg    config
	auth   *auth
	stt    transcriber
	tts    synthesizer
	brain  brain
	convos *convos
}

var loginTmpl = template.Must(template.ParseFS(webFS, "web/login.html"))

func (a *app) routes() http.Handler {
	static, _ := fs.Sub(webFS, "web")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", a.loginPage)
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("POST /logout", a.logout)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	mux.Handle("GET /{$}", a.page(static, "index.html"))
	mux.Handle("GET /app.js", a.page(static, "app.js"))
	mux.Handle("GET /style.css", http.FileServerFS(static))
	mux.Handle("POST /api/turn", a.api(a.turn))
	mux.Handle("POST /api/reset", a.api(a.reset))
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

func (a *app) reset(w http.ResponseWriter, r *http.Request, user string) {
	a.convos.reset(user)
	w.WriteHeader(http.StatusNoContent)
}

// event is one line of the turn's NDJSON response.
type event struct {
	Type    string         `json:"type"`
	Text    string         `json:"text,omitempty"`
	Audio   string         `json:"audio,omitempty"`
	Mime    string         `json:"mime,omitempty"`
	Timings map[string]int `json:"timings,omitempty"`
}

// turn takes one utterance and streams back, as NDJSON: the transcript, then
// each reply sentence with its audio in order, then the timings. Sentences
// are synthesized in parallel as they are written but sent in order, so the
// first is heard while later ones are still being made.
func (a *app) turn(w http.ResponseWriter, r *http.Request, user string) {
	start := time.Now()
	if !a.auth.spend(user) {
		http.Error(w, "daily limit reached", http.StatusTooManyRequests)
		return
	}
	wav, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxClip))
	if err != nil {
		http.Error(w, "clip too large", http.StatusRequestEntityTooLarge)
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

	said, err := a.stt.Transcribe(ctx, wav)
	timings["stt"] = ms(time.Now())
	if err != nil {
		log.Printf("%s: transcribe: %v", user, err)
		send(event{Type: "error", Text: "I couldn't transcribe that."})
		return
	}
	said = strings.TrimSpace(said)
	if said == "" {
		send(event{Type: "empty"})
		return
	}
	send(event{Type: "transcript", Text: said})

	history := append(a.convos.get(user), anthropicUser(said))
	deltas := make(chan string)
	type spoken struct {
		text  string
		audio chan synthResult
	}
	queue := make(chan spoken, 16)

	type replyResult struct {
		text string
		err  error
	}
	replied := make(chan replyResult, 1)
	go func() {
		defer close(queue)
		var cut sentences
		speak := func(s string) {
			res := make(chan synthResult, 1)
			go func() {
				b, mime, err := a.tts.Synthesize(ctx, s)
				res <- synthResult{b, mime, err}
			}()
			queue <- spoken{s, res}
		}
		first := true
		for d := range deltas {
			if first {
				timings["llm_first_text"] = ms(time.Now())
				first = false
			}
			for _, s := range cut.push(d) {
				speak(s)
			}
		}
		if s := cut.flush(); s != "" {
			speak(s)
		}
	}()
	go func() {
		text, err := a.brain.Reply(ctx, history, r.Header.Get("X-Timezone"), deltas)
		replied <- replyResult{text, err}
	}()

	firstAudio := true
	for s := range queue {
		res := <-s.audio
		if res.err != nil {
			if ctx.Err() == nil {
				log.Printf("%s: synthesize: %v", user, res.err)
			}
			send(event{Type: "sentence", Text: s.text})
			continue
		}
		if firstAudio {
			timings["first_audio"] = ms(time.Now())
			firstAudio = false
		}
		send(event{Type: "sentence", Text: s.text, Audio: base64.StdEncoding.EncodeToString(res.audio), Mime: res.mime})
	}
	rr := <-replied
	reply, replyErr := rr.text, rr.err
	if replyErr != nil && ctx.Err() == nil {
		log.Printf("%s: reply: %v", user, replyErr)
		send(event{Type: "error", Text: "Something went wrong writing the reply."})
	}
	if ctx.Err() != nil {
		log.Printf("%s: turn interrupted after %d ms", user, ms(time.Now()))
		return
	}
	if reply != "" {
		a.convos.add(user, said, reply)
	}
	timings["total"] = ms(time.Now())
	send(event{Type: "done", Timings: timings})
	log.Printf("%s: %q -> %q %v", user, said, reply, timings)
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
