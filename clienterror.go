package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// pageErrors takes what the page reports from window.onerror and
// unhandledrejection (web/errors.js) and logs it, so a page that breaks for
// a judge shows up in `make logs` instead of only in their browser's
// console. Each user gets at most pageErrorsPerHour lines an hour: the
// route is open to any logged-in user, and the log is not theirs to fill.
type pageErrors struct {
	mu   sync.Mutex
	seen map[string][]time.Time
	now  func() time.Time
}

const pageErrorsPerHour = 30

func newPageErrors() *pageErrors {
	return &pageErrors{seen: map[string][]time.Time{}, now: time.Now}
}

// allow reports whether user may log another line, and counts it.
func (p *pageErrors) allow(user string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	recent := p.seen[user][:0]
	for _, t := range p.seen[user] {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	if len(recent) >= pageErrorsPerHour {
		p.seen[user] = recent
		return false
	}
	p.seen[user] = append(recent, now)
	return true
}

type pageError struct {
	Message string `json:"message"`
	Source  string `json:"source"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Stack   string `json:"stack"`
	Page    string `json:"page"` // the hash route, such as #/p/<id>/board
}

// oneLine makes model- or browser-supplied text safe for one log line.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = s[:n] + "..."
	}
	return s
}

func (a *app) clientError(w http.ResponseWriter, r *http.Request, user string) {
	var e pageError
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&e); err != nil {
		http.Error(w, "bad report", http.StatusBadRequest)
		return
	}
	if a.pageErrs.allow(user) {
		// The stack's first frames say where; the rest is noise in a log.
		frames := strings.Split(e.Stack, "\n")
		if len(frames) > 4 {
			frames = frames[:4]
		}
		log.Printf("%s: page error: %s at %s:%d:%d on %q; stack: %s", user,
			oneLine(e.Message, 300), oneLine(e.Source, 120), e.Line, e.Column,
			oneLine(e.Page, 80), oneLine(strings.Join(frames, " | "), 600))
	}
	w.WriteHeader(http.StatusNoContent)
}
