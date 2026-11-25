package main

import (
	"context"
	"os/exec"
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
		p.addDecision("T-1", "Blue?", "worker")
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
	w, err := d.add(owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.add(owner); err != nil {
		t.Fatal(err)
	}
	if _, err := d.add(owner); err == nil {
		t.Fatal("a third worker was allowed")
	}
	for end := time.Now().Add(10 * time.Second); d.list(owner)[0].State != wReady && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if err := ld.chat(ctx, owner, p.ID, "Write a note"); err != nil {
		t.Fatal(err)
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

	// The question path, on the second worker in continuous mode.
	ld.chat(ctx, owner, p.ID, "Please ask first")
	w2 := d.list(owner)[1]
	for end := time.Now().Add(10 * time.Second); w2.State != wReady && time.Now().Before(end); w2 = d.list(owner)[1] {
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := d.setMode(owner, w2.Name, modeContinuous, p.ID); err != nil {
		t.Fatal(err)
	}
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
}
