package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/josephspurrier/flyio-hackathon-2026/worker"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProjectStore(t *testing.T) {
	s := newProjectStore(t.TempDir())
	owner := userHash("judge")
	p, err := s.create(owner, "Tic Tac Toe!", "A game")
	if err != nil || p.Slug != "tic-tac-toe-"+p.ID[:4] {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := s.get(userHash("other"), p.ID); err != errNoProject {
		t.Fatal("another user read the project")
	}
	if _, err := s.get(owner, "../x"); err != errNoProject {
		t.Fatal("bad id accepted")
	}
	s.update(owner, p.ID, func(p *project) error {
		p.addTicket("one", "", stReady)
		p.addDecision("T-1", "Blue?", "worker", nil)
		return nil
	})
	l, _ := s.list(owner)
	if len(l) != 1 || l[0].Waiting != 1 || l[0].Counts[stReady] != 1 {
		t.Fatalf("%+v", l)
	}
	if err := s.delete(owner, p.ID); err != nil {
		t.Fatal(err)
	}
}

func TestLeaderHistoryAlternates(t *testing.T) {
	msgs := leaderHistory([]post{{From: "leader", Text: "a"}, {From: "user", Text: "b"}, {From: "event", Text: "c"},
		{From: "leader", Text: "d", Actions: []string{"created T-1"}}, {From: "user", Text: "e"}})
	if len(msgs) != 3 || msgs[0].OfUser == nil || len(msgs[0].OfUser.Content) != 2 || msgs[1].OfAssistant == nil {
		t.Fatalf("%d messages", len(msgs))
	}
}

// waitFor polls the project until ok, or fails after 20 s.
func waitFor(t *testing.T, s *projectStore, owner, id string, what string, ok func(*project) bool) *project {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if p, err := s.get(owner, id); err == nil && ok(p) {
			return p
		}
	}
	p, _ := s.get(owner, id)
	t.Fatalf("timed out waiting for %s: %+v", what, p)
	return nil
}

// TestWorkersEndToEnd runs the whole loop with FAKE=1: the Leader makes a
// ticket, a worker takes it, commits to the repo and reports, the Leader
// approves; then a ticket whose worker asks a question goes through a
// decision the user answers.
func TestWorkersEndToEnd(t *testing.T) {
	dir := t.TempDir()
	cfg := config{Fake: true, DataDir: dir}
	projects := newProjectStore(dir)
	ld := newLeader(cfg, projects)
	d := newDrivers(cfg, projects, ld)
	if d == nil {
		t.Fatal("no drivers")
	}
	d.poll = 50 * time.Millisecond
	ld.workers = d
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.run(ctx)
	defer func() {
		for _, x := range d.list(userHash("judge")) {
			d.api.stop(context.Background(), x.Name, "worker")
		}
	}()

	owner := userHash("judge")
	p, _ := projects.create(owner, "Demo", "")
	if _, err := d.add(owner, ""); err == nil {
		t.Fatal("a worker with no project was allowed")
	}
	w, err := d.add(owner, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.add(owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.add(owner, p.ID); err == nil {
		t.Fatal("a third worker was allowed")
	}
	for end := time.Now().Add(10 * time.Second); d.list(owner)[0].State != wReady && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	// The Leader's reply streams: its actions and its text in pieces, the
	// text adding up to the reply as saved.
	pieces := make(chan piece)
	got := make(chan []piece)
	go func() {
		var ps []piece
		for x := range pieces {
			ps = append(ps, x)
		}
		got <- ps
	}()
	if err := ld.chat(ctx, owner, p.ID, "Write a note", pieces); err != nil {
		t.Fatal(err)
	}
	close(pieces)
	var streamed strings.Builder
	texts, acts := 0, 0
	for _, x := range <-got {
		if x.Action != "" {
			acts++
		}
		if x.Text != "" {
			texts++
			streamed.WriteString(x.Text)
		}
	}
	saved, _ := projects.get(owner, p.ID)
	last := saved.Leader[len(saved.Leader)-1]
	if acts != len(last.Actions) || acts == 0 || texts < 2 || streamed.String() != last.Text {
		t.Fatalf("streamed %d actions, %d text pieces %q; saved %d actions %q", acts, texts, streamed.String(), len(last.Actions), last.Text)
	}
	if _, err := d.setMode(owner, w.Name, modeSingle, p.ID); err != nil {
		t.Fatal(err)
	}
	p = waitFor(t, projects, owner, p.ID, "T-1 done", func(p *project) bool { return p.ticket("T-1").Status == stDone })
	if c := p.ticket("T-1").Commit; len(c) != 40 {
		t.Fatalf("commit %q", c)
	}
	for end := time.Now().Add(5 * time.Second); d.list(owner)[0].Mode != modeOff && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if m := d.list(owner)[0].Mode; m != modeOff {
		t.Fatalf("single mode did not turn off: %s", m)
	}
	// The worker's own history, for its page.
	pg, err := d.page(owner, w.Name)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, l := range pg.Log {
		kinds[l.Kind] = true
		if l.Project != p.ID || l.Ticket != "T-1" {
			t.Fatalf("history line for another ticket: %+v", l)
		}
	}
	if !kinds["ticket"] || !kinds["started"] || !kinds["done"] || pg.Log[0].Kind != "ticket" || pg.Log[0].Title == "" {
		t.Fatalf("history %+v", pg.Log)
	}
	if _, err := d.page(owner, "worker-0000000000000000-1"); !errors.Is(err, errNoWorker) {
		t.Fatalf("another user's worker: %v", err)
	}

	// A chat with the worker while it is off: its service starts for the
	// reply, the reply lands in its history, and the service stops again.
	cid, err := d.chat(owner, w.Name, "what is in the repo")
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); d.list(owner)[0].Chat != "" && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	pg, _ = d.page(owner, w.Name)
	var chat []string
	for _, l := range pg.Log {
		if l.Chat == cid {
			chat = append(chat, l.Kind)
		}
	}
	if got := strings.Join(chat, " "); got != "say tool result text replied" {
		t.Fatalf("chat history: %q", got)
	}
	ls := d.api.(*localSprites)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		ls.mu.Lock()
		on := ls.run[w.Name] != nil
		ls.mu.Unlock()
		if !on {
			break
		}
	}
	ls.mu.Lock()
	if ls.run[w.Name] != nil {
		t.Fatal("the service stayed on after the chat")
	}
	ls.mu.Unlock()
	if _, err := d.chat(owner, w.Name, "  "); err == nil {
		t.Fatal("an empty chat was sent")
	}

	// The question path, on the second worker in continuous mode.
	ld.chat(ctx, owner, p.ID, "Please ask first", nil)
	w2 := d.list(owner)[1]
	for end := time.Now().Add(10 * time.Second); w2.State != wReady && time.Now().Before(end); w2 = d.list(owner)[1] {
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := d.setMode(owner, w2.Name, modeContinuous, p.ID); err != nil {
		t.Fatal(err)
	}
	// T-2 is worker 1's (the fake Leader assigns to 1), and worker 1 is
	// off: worker 2 must not take it until it is assigned to it.
	time.Sleep(300 * time.Millisecond)
	if p, _ = projects.get(owner, p.ID); p.ticket("T-2").Status != stReady {
		t.Fatalf("a worker took a ticket assigned to another: %+v", p.ticket("T-2"))
	}
	projects.update(owner, p.ID, func(p *project) error { p.ticket("T-2").Assignee = w2.Name; return nil })
	d.nudge()
	p = waitFor(t, projects, owner, p.ID, "a decision", func(p *project) bool { return p.waiting() == 1 })
	if tk := p.ticket("T-2"); tk.Status != stBlocked || tk.Decision != "D-1" {
		t.Fatalf("%+v", tk)
	}
	// The user answers, as the page does; the fake Leader resolves it.
	projects.update(owner, p.ID, func(p *project) error {
		dc := p.decision("D-1")
		dc.Thread = append(dc.Thread, post{From: "user", Text: "Blue"})
		dc.Status = dReview
		return nil
	})
	ld.event(owner, p.ID, "The user answered D-1. The thread:\nworker: Blue or green?\nuser: Blue")
	p = waitFor(t, projects, owner, p.ID, "T-2 done", func(p *project) bool { return p.ticket("T-2").Status == stDone })
	if p.decision("D-1").Status != dResolved {
		t.Fatal("decision not resolved")
	}
	out, _ := exec.Command("git", "--git-dir", d.cfg.RepoURL, "show", "main:"+p.Slug+"/t-2.md").CombinedOutput()
	if !strings.Contains(string(out), "(answered)") {
		t.Fatalf("t-2.md: %s", out)
	}
	if m := d.list(owner)[1].Mode; m != modeContinuous {
		t.Fatalf("continuous turned to %s", m)
	}
	pg2, _ := d.page(owner, w2.Name)
	var seq []string
	for _, l := range pg2.Log {
		if l.Kind == "ticket" || l.Kind == "question" || l.Kind == "answer" || l.Kind == "done" {
			seq = append(seq, l.Kind)
		}
	}
	if got := strings.Join(seq, " "); got != "ticket question answer done" {
		t.Fatalf("second worker's history: %s", got)
	}
	if err := d.remove(owner, w2.Name); err != nil {
		t.Fatal(err)
	}
	if h := d.history(owner, w2.Name); len(h) != 0 {
		t.Fatalf("history kept after remove: %d", len(h))
	}
}

// A worker made before a deploy gets the hub's current program before its
// next message, and an error about no ticket or chat (an old program
// rejecting a message) ends the chat waiting on it instead of leaving the
// page waiting forever.
func TestWorkerRefreshAndOrphanError(t *testing.T) {
	dir := t.TempDir()
	cfg := config{Fake: true, DataDir: dir}
	projects := newProjectStore(dir)
	d := newDrivers(cfg, projects, nil)
	ls := d.api.(*localSprites)
	owner := "0123456789abcdef"
	w := &workerRec{Name: "w1", Slot: 1, Mode: modeOff, State: wReady, Chat: "c-1", Bin: "old"}
	d.save(owner, []*workerRec{w})
	ctx := context.Background()
	ls.create(ctx, "w1")

	ls.write(ctx, "w1", wOutbox, []byte(`{"kind":"error","text":"bad inbox file x.json: not a ticket"}`+"\n"), "0600")
	if err := d.follow(ctx, owner, w); err != nil {
		t.Fatal(err)
	}
	if c := d.list(owner)[0].Chat; c != "" {
		t.Fatalf("the chat still waits: %q", c)
	}
	h := d.history(owner, "w1")
	if len(h) != 1 || h[0].Kind != "error" || h[0].Chat != "c-1" {
		t.Fatalf("history %+v", h)
	}

	bin := filepath.Join(dir, "worker-new")
	os.WriteFile(bin, []byte("program v2"), 0o755)
	d.cfg.BinFile = bin
	w = d.list(owner)[0]
	if err := d.refresh(ctx, owner, w); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(ls.file("w1", wBin)); string(b) != "program v2" {
		t.Fatalf("program not updated: %q", b)
	}
	if got := d.list(owner)[0].Bin; got != d.binVersion() || got == "" {
		t.Fatalf("bin %q, want %q", got, d.binVersion())
	}
	// A worker on a ticket keeps its program until the ticket is done.
	w = d.list(owner)[0]
	w.Bin, w.Ticket = "old", "T-1"
	os.WriteFile(bin, []byte("program v3"), 0o755)
	d.refresh(ctx, owner, w)
	if b, _ := os.ReadFile(ls.file("w1", wBin)); string(b) != "program v2" {
		t.Fatalf("updated mid-ticket: %q", b)
	}
}

// /clear: the Leader sees only the posts after the last clear, a worker's
// page only the lines after it, and the worker's saved chat is emptied.
func TestClear(t *testing.T) {
	posts := []post{{From: "user", Text: "old"}, {From: "leader", Text: "old reply"}, {From: "clear"}, {From: "user", Text: "new"}}
	msgs := leaderHistory(posts)
	js, _ := json.Marshal(msgs)
	if len(msgs) != 1 || !strings.Contains(string(js), "new") || strings.Contains(string(js), "old") {
		t.Fatalf("leader history after clear: %+v", msgs)
	}
	if got := currentSession(posts[:2]); len(got) != 2 {
		t.Fatalf("no clear keeps everything: %d", len(got))
	}

	dir := t.TempDir()
	d := newDrivers(config{Fake: true, DataDir: dir}, newProjectStore(dir), nil)
	ls := d.api.(*localSprites)
	owner := "0123456789abcdef"
	ctx := context.Background()
	ls.create(ctx, "w1")
	d.save(owner, []*workerRec{{Name: "w1", Slot: 1, Mode: modeOff, State: wReady}})
	ls.write(ctx, "w1", wChatState, []byte(`{"turns":[[{"role":"user"}]]}`), "0600")
	d.note(owner, "w1", wlogLine{Kind: "say", Text: "old"})
	if err := d.clear(owner, "w1"); err != nil {
		t.Fatal(err)
	}
	d.note(owner, "w1", wlogLine{Kind: "say", Text: "new"})
	if h := d.history(owner, "w1"); len(h) != 1 || h[0].Text != "new" {
		t.Fatalf("history after clear: %+v", h)
	}
	if b, _ := os.ReadFile(ls.file("w1", wChatState)); string(b) != `{"turns":[]}` {
		t.Fatalf("chat state not emptied: %s", b)
	}
	// Not while it answers: the answer would write the old chat back.
	d.save(owner, []*workerRec{{Name: "w1", Slot: 1, Mode: modeOff, State: wReady, Chat: "c-1"}})
	if err := d.clear(owner, "w1"); err == nil {
		t.Fatal("cleared while answering")
	}
}

// A changed description is a line on the page of each worker on that
// project, and none on the others.
func TestBriefChanged(t *testing.T) {
	dir := t.TempDir()
	d := newDrivers(config{Fake: true, DataDir: dir}, newProjectStore(dir), nil)
	owner := "0123456789abcdef"
	d.save(owner, []*workerRec{{Name: "w1", Slot: 1, Project: "p1"}, {Name: "w2", Slot: 2, Project: "p2"}})
	d.briefChanged(owner, "p1", "a game")
	if h := d.history(owner, "w1"); len(h) != 1 || h[0].Kind != "brief" || h[0].Text != "a game" {
		t.Fatalf("w1: %+v", h)
	}
	if h := d.history(owner, "w2"); len(h) != 0 {
		t.Fatalf("w2 told: %+v", h)
	}
}

func TestTicketOrder(t *testing.T) {
	p := &project{}
	for _, s := range []string{"a", "b", "c", "d"} {
		p.addTicket(s, "", stReady)
	}
	ids := func() string {
		var o []string
		for _, t := range p.Tickets {
			o = append(o, t.ID)
		}
		return strings.Join(o, " ")
	}
	steps := []struct {
		id, before, after, want string
	}{
		{"T-4", "T-1", "", "T-4 T-1 T-2 T-3"},
		{"T-4", "", "T-3", "T-1 T-2 T-3 T-4"},
		{"T-1", "", "T-2", "T-2 T-1 T-3 T-4"},
		{"T-3", "T-3", "", "T-2 T-1 T-3 T-4"},
		{"T-2", "", "", "T-1 T-3 T-4 T-2"},
	}
	for _, s := range steps {
		if err := p.place(s.id, s.before, s.after); err != nil || ids() != s.want {
			t.Fatalf("place %+v: %v, %s", s, err, ids())
		}
	}
	if err := p.place("T-1", "T-9", ""); err == nil || ids() != "T-1 T-3 T-4 T-2" {
		t.Fatalf("an unknown ticket moved it: %v %s", err, ids())
	}
	if err := p.prioritize([]string{"T-2", "T-4"}); err != nil || ids() != "T-2 T-4 T-1 T-3" {
		t.Fatalf("prioritize: %v %s", err, ids())
	}
	if err := p.prioritize([]string{"T-9"}); err == nil || ids() != "T-2 T-4 T-1 T-3" {
		t.Fatalf("prioritize unknown: %v %s", err, ids())
	}
}

// Stop: refused when the worker is idle; otherwise a stop file naming the
// run in hand. The stopped event blocks the ticket, turns the worker off,
// and logs the tokens the run spent.
func TestStopRun(t *testing.T) {
	dir := t.TempDir()
	projects := newProjectStore(dir)
	d := newDrivers(config{Fake: true, DataDir: dir}, projects, nil)
	ls := d.api.(*localSprites)
	owner := "0123456789abcdef"
	ls.create(context.Background(), "w1")
	p, _ := projects.create(owner, "Demo", "")
	projects.update(owner, p.ID, func(p *project) error {
		p.addTicket("Long job", "", stInProgress).Assignee = "w1"
		return nil
	})
	d.save(owner, []*workerRec{{Name: "w1", Slot: 1, Mode: modeOff, State: wReady}})
	if err := d.stopRun(owner, "w1"); err == nil {
		t.Fatal("stopped an idle worker")
	}
	w := &workerRec{Name: "w1", Slot: 1, Mode: modeSingle, State: wReady, Project: p.ID, Ticket: "T-1"}
	d.save(owner, []*workerRec{w})
	if err := d.stopRun(owner, "w1"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(ls.file("w1", wDir+"/inbox/stop")); string(b) != "T-1" {
		t.Fatalf("stop file %q", b)
	}
	d.apply(owner, w, worker.Event{Kind: "usage", Ticket: "T-1", Tokens: 3700})
	d.apply(owner, w, worker.Event{Kind: "stopped", Ticket: "T-1", Text: "Stopped by the user."})
	got, _ := projects.get(owner, p.ID)
	if tk := got.ticket("T-1"); tk.Status != stBlocked || w.Ticket != "" || w.Mode != modeOff || w.Tokens != 0 {
		t.Fatalf("after stopped: ticket %s, worker %+v", tk.Status, w)
	}
	h := d.history(owner, "w1")
	if last := h[len(h)-1]; last.Kind != "stopped" || last.Tokens != 3700 {
		t.Fatalf("log %+v", h)
	}
	// What the user says next goes back to the stopped ticket.
	if w.Stopped != "T-1" {
		t.Fatalf("Stopped %q", w.Stopped)
	}
	// Saved without it, as an older hub left a record: the log's last
	// ticket line (the stop) finds the ticket instead.
	w.Stopped = ""
	d.save(owner, []*workerRec{w})
	if got := d.lastStopped(owner, "w1"); got != "T-1" {
		t.Fatalf("lastStopped %q", got)
	}
	// Its service counts as running, so the inbox stays for the test to read.
	done := make(chan struct{})
	close(done)
	ls.mu.Lock()
	ls.svcs["w1"], ls.run["w1"], ls.done["w1"] = serviceSpec{Name: "worker"}, func() {}, done
	ls.mu.Unlock()
	id, err := d.chat(owner, "w1", "continue")
	if err != nil || id != "" {
		t.Fatalf("chat after a stop: %q, %v", id, err)
	}
	inbox, _ := filepath.Glob(ls.file("w1", wDir+"/inbox/*-T-1.json"))
	var m worker.Message
	if len(inbox) == 1 {
		b, _ := os.ReadFile(inbox[0])
		json.Unmarshal(b, &m)
	}
	if m.Kind != "resume" || m.Text != "continue" || m.Title != "Long job" {
		t.Fatalf("inbox %v: %+v", inbox, m)
	}
	got, _ = projects.get(owner, p.ID)
	ws := d.list(owner)
	if tk := got.ticket("T-1"); tk.Status != stInProgress || ws[0].Ticket != "T-1" || ws[0].Stopped != "" {
		t.Fatalf("after resume: ticket %s, worker %+v", tk.Status, ws[0])
	}
}

// countingSprites counts every call that reaches a worker's Sprite.
type countingSprites struct {
	spritesAPI
	calls []string
}

func (c *countingSprites) read(ctx context.Context, name, path string, off int64) ([]byte, error) {
	c.calls = append(c.calls, "read "+name)
	return c.spritesAPI.read(ctx, name, path, off)
}

func (c *countingSprites) upload(ctx context.Context, name, path string, b []byte, mode string) error {
	c.calls = append(c.calls, "upload "+name)
	return c.spritesAPI.upload(ctx, name, path, b, mode)
}

// TestIdleWorkersSleep: the dispatcher leaves an idle worker's Sprite alone,
// even after a deploy changed the worker program (any call wakes a cold
// Sprite, and each one awake is billed). It reads and updates it once it has
// a ticket.
func TestIdleWorkersSleep(t *testing.T) {
	dir := t.TempDir()
	projects := newProjectStore(dir)
	d := newDrivers(config{Fake: true, DataDir: dir}, projects, nil)
	cs := &countingSprites{spritesAPI: d.api}
	d.api = cs
	owner := userHash("ann")
	p, err := projects.create(owner, "Demo", "")
	if err != nil {
		t.Fatal(err)
	}
	d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		return append(ws, &workerRec{Name: "w1", Slot: 1, Mode: modeSingle, Project: p.ID, State: wReady, Bin: "old"}), nil
	})
	bin := filepath.Join(dir, "worker-new")
	os.WriteFile(bin, []byte("program v2"), 0o755)
	d.cfg.BinFile = bin
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		d.tick(ctx, owner)
	}
	if len(cs.calls) != 0 {
		t.Fatalf("an idle worker was touched: %v", cs.calls)
	}
	projects.update(owner, p.ID, func(p *project) error {
		p.Tickets = append(p.Tickets, &ticket{ID: "T-1", Title: "Do it", Status: stReady, Assignee: "w1"})
		return nil
	})
	d.tick(ctx, owner)
	if got := strings.Join(cs.calls, ","); !strings.Contains(got, "upload w1") {
		t.Fatalf("not updated when given a ticket: %v", cs.calls)
	}
	// This fake Sprite has no worker service to restart, so the update
	// fails: the ticket must go back to ready for the next tick.
	if q, _ := projects.get(owner, p.ID); q.ticket("T-1").Status != stReady {
		t.Fatalf("ticket left %s after a failed update", q.ticket("T-1").Status)
	}
}
