package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// A worker's own history, for its page in the app (#/w/<name>): each
// ticket and answer sent to it and each event it sent back, across every
// project it has worked on. The tickets keep their own logs too; this one
// reads as the worker's side of the conversation.
//
// One JSON line per entry in DATA_DIR/workers/log/<owner>/<name>.jsonl. It
// is not mirrored to the bucket: it is a view of work whose results (the
// tickets and the commits) are kept elsewhere, and losing it loses only
// the page's scrollback.

type wlogLine struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"` // ticket, answer, say (the user's chat), started, text, tool, result (a step's output), question, done, replied, stopping (the user pressed Stop), stopped, error, clear, brief (the project's description changed)
	Project string    `json:"project,omitempty"`
	Ticket  string    `json:"ticket,omitempty"`
	Chat    string    `json:"chat,omitempty"`  // a chat's lines carry its id instead of a ticket
	Title   string    `json:"title,omitempty"` // for ticket
	Text    string    `json:"text"`
	Commit  string    `json:"commit,omitempty"`
	Failed  bool      `json:"failed,omitempty"` // for result: the step failed
	Tokens  int64     `json:"tokens,omitempty"` // for the end of a run (question, done, replied, error): output tokens it spent
}

// wlogShown is how many entries the page gets; wlogMax is the size at
// which the file is cut back to its newest wlogShown lines.
const (
	wlogShown = 400
	wlogMax   = 1 << 20
)

func (d *drivers) logPath(owner, name string) string {
	return filepath.Join(d.dir, "log", owner, name+".jsonl")
}

// note appends one entry. A failure is not worth failing the work for: the
// tickets still record what happened.
func (d *drivers) note(owner, name string, l wlogLine) {
	if l.At.IsZero() {
		l.At = time.Now().UTC()
	}
	l.Text = clip(l.Text, 4000)
	b, _ := json.Marshal(l)
	p := d.logPath(owner, name)
	d.logMu.Lock()
	defer d.logMu.Unlock()
	os.MkdirAll(filepath.Dir(p), 0o700)
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	f.Write(append(b, '\n'))
	st, _ := f.Stat()
	f.Close()
	if st != nil && st.Size() > wlogMax {
		lines := readLines(p)
		var out bytes.Buffer
		for _, x := range lines[max(0, len(lines)-wlogShown):] {
			out.Write(x)
			out.WriteByte('\n')
		}
		if os.WriteFile(p+".tmp", out.Bytes(), 0o600) == nil {
			os.Rename(p+".tmp", p)
		}
	}
}

// history is a worker's newest entries since the last /clear, oldest
// first. Older ones stay in the file for a later view of past sessions.
func (d *drivers) history(owner, name string) []wlogLine {
	d.logMu.Lock()
	lines := readLines(d.logPath(owner, name))
	d.logMu.Unlock()
	out := []wlogLine{}
	for _, x := range lines[max(0, len(lines)-wlogShown):] {
		var l wlogLine
		if json.Unmarshal(x, &l) == nil {
			if l.Kind == "clear" {
				out = out[:0]
				continue
			}
			out = append(out, l)
		}
	}
	return out
}

func readLines(p string) [][]byte {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines [][]byte
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		lines = append(lines, append([]byte(nil), sc.Bytes()...))
	}
	return lines
}

// workerPage is GET /api/workers/{name}: the worker and its history. Only
// the owner's own workers are found, so the name cannot reach another
// user's file or leave the folder.
type workerPage struct {
	Worker *workerRec `json:"worker"`
	Log    []wlogLine `json:"log"`
}

func (d *drivers) page(owner, name string) (*workerPage, error) {
	for _, w := range d.list(owner) {
		if w.Name == name {
			l := d.history(owner, name)
			for i := range l {
				if l[i].Commit != "" {
					l[i].Commit = d.commitLink(l[i].Commit)
				}
			}
			return &workerPage{Worker: w, Log: l}, nil
		}
	}
	return nil, errNoWorker
}
