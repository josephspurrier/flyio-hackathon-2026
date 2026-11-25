package worker

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// bareRepo makes a bare repository with one commit on main, as GitHub has.
func bareRepo(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	bare, seed := filepath.Join(d, "r.git"), filepath.Join(d, "seed")
	for _, c := range [][]string{
		{"git", "init", "-q", "--bare", "-b", "main", bare},
		{"git", "clone", "-q", bare, seed},
	} {
		if out, err := exec.Command(c[0], c[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	os.WriteFile(filepath.Join(seed, "README.md"), []byte("demo\n"), 0o644)
	for _, c := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "seed"}, {"push", "-q", "origin", "HEAD:main"}} {
		cmd := exec.Command("git", c...)
		cmd.Dir = seed
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	return bare
}

func events(t *testing.T, dir string, want int) []Event {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var out []Event
		if f, err := os.Open(filepath.Join(dir, "outbox", "events.jsonl")); err == nil {
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				var e Event
				json.Unmarshal(sc.Bytes(), &e)
				if e.Kind == "done" || e.Kind == "question" || e.Kind == "replied" || e.Kind == "error" {
					out = append(out, e)
				}
			}
			f.Close()
		}
		if len(out) >= want || time.Now().After(deadline) {
			return out
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func put(t *testing.T, dir, name string, m Message) {
	b, _ := json.Marshal(m)
	os.WriteFile(filepath.Join(dir, "inbox", name+".tmp"), b, 0o600)
	os.Rename(filepath.Join(dir, "inbox", name+".tmp"), filepath.Join(dir, "inbox", name))
}

func TestWorkerTicketQuestionAnswer(t *testing.T) {
	bare, dir := bareRepo(t), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		Run(ctx, Config{Dir: dir, RepoURL: bare, Fake: true, Out: io.Discard, Poll: 20 * time.Millisecond})
		close(done)
	}()
	defer func() { cancel(); <-done }()
	time.Sleep(50 * time.Millisecond)

	put(t, dir, "1-T-1.json", Message{Kind: "ticket", Ticket: "T-1", Folder: "demo", Project: "Demo", Title: "Write a note"})
	ev := events(t, dir, 1)
	if len(ev) != 1 || ev[0].Kind != "done" || len(ev[0].Commit) != 40 {
		t.Fatalf("first ticket: %+v", ev)
	}
	put(t, dir, "2-T-2.json", Message{Kind: "ticket", Ticket: "T-2", Folder: "demo", Project: "Demo", Title: "Please ask first"})
	ev = events(t, dir, 2)
	if len(ev) != 2 || ev[1].Kind != "question" || ev[1].Ticket != "T-2" {
		t.Fatalf("question: %+v", ev)
	}
	put(t, dir, "3-T-2.json", Message{Kind: "answer", Ticket: "T-2", Answer: "Blue"})
	ev = events(t, dir, 3)
	if len(ev) != 3 || ev[2].Kind != "done" {
		t.Fatalf("after answer: %+v", ev)
	}
	// Both commits are on main in the bare repo, each in the project folder.
	out, err := exec.Command("git", "--git-dir", bare, "log", "--format=%s", "main").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "T-1: Write a note") || !strings.Contains(string(out), "T-2: Please ask first") {
		t.Fatalf("log: %s %v", out, err)
	}
	show, _ := exec.Command("git", "--git-dir", bare, "show", "main:demo/t-2.md").CombinedOutput()
	if !strings.Contains(string(show), "(answered)") {
		t.Fatalf("t-2.md: %s", show)
	}
	if _, err := os.Stat(filepath.Join(dir, "state", "T-2.json")); !os.IsNotExist(err) {
		t.Fatal("paused state left behind")
	}
}

// A chat runs tools in the clone, answers with its own id on every event,
// and is remembered for the next one.
func TestWorkerChat(t *testing.T) {
	bare, dir := bareRepo(t), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		Run(ctx, Config{Dir: dir, RepoURL: bare, Fake: true, Out: io.Discard, Poll: 20 * time.Millisecond})
		close(done)
	}()
	defer func() { cancel(); <-done }()
	time.Sleep(50 * time.Millisecond) // the inbox is made at start

	put(t, dir, "1-c.json", Message{Kind: "chat", Chat: "c-1", Text: "what is in the repo", Project: "Demo", Folder: "demo"})
	if ev := events(t, dir, 1); len(ev) != 1 || ev[0].Kind != "replied" || ev[0].Chat != "c-1" {
		t.Fatalf("first chat: %+v", ev)
	}
	put(t, dir, "2-c.json", Message{Kind: "chat", Chat: "c-2", Text: "thanks"})
	put(t, dir, "3-c.json", Message{Kind: "chat", Chat: "nope", Text: "bad id"})
	if ev := events(t, dir, 3); len(ev) != 3 || ev[1].Chat != "c-2" || ev[2].Kind != "error" {
		t.Fatalf("second chat: %+v", ev)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "outbox", "events.jsonl"))
	var tool, reply bool
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e Event
		json.Unmarshal([]byte(l), &e)
		if e.Chat == "c-1" && e.Kind == "tool" && e.Text == "$ ls" {
			tool = true
		}
		if e.Chat == "c-1" && e.Kind == "text" && strings.Contains(e.Text, "You said: what is in the repo.") {
			reply = true
		}
	}
	if !tool || !reply {
		t.Fatalf("events: %s", b)
	}
	var st chatState
	sb, _ := os.ReadFile(filepath.Join(dir, "state", "chat.json"))
	if json.Unmarshal(sb, &st); len(st.Turns) != 2 {
		t.Fatalf("remembered %d turns", len(st.Turns))
	}
}

func TestEditFile(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "a.txt"), []byte("x y x"), 0o644)
	if _, err := runTool(context.Background(), d, "edit_file", map[string]any{"path": "a.txt", "old_string": "x", "new_string": "z"}); err == nil {
		t.Fatal("two matches should need replace_all")
	}
	if _, err := runTool(context.Background(), d, "edit_file", map[string]any{"path": "a.txt", "old_string": "x", "new_string": "z", "replace_all": true}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(d, "a.txt")); string(b) != "z y z" {
		t.Fatalf("%q", b)
	}
}

// A step's result is red only when the command did not succeed: shell's
// own suffixes, not words in the output.
func TestFailedSuffix(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for cmd, want := range map[string]bool{"echo exit status 1": false, "false": true, "echo ok": false, "kill -9 $$": true} {
		out, _ := shell(ctx, dir, cmd, 5*time.Second)
		if got := failedRe.MatchString(out); got != want {
			t.Errorf("%s: failed %v, want %v (%q)", cmd, got, want, out)
		}
	}
}

func TestBriefNote(t *testing.T) {
	for _, c := range []struct{ was, now, want string }{
		{"a", "a", ""},
		{"", "a", "described as: a"},
		{"a", "b", "changed the project description. It is now: b"},
		{"a", "", "no longer has a description"},
	} {
		if got := briefNote(c.was, c.now); (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("briefNote(%q, %q) = %q", c.was, c.now, got)
		}
	}
	if p := ticketPrompt(Message{Ticket: "T-1", Project: "X", Brief: "a game"}); !strings.Contains(p, "described as:\na game") {
		t.Errorf("ticket prompt has no brief: %q", p)
	}
}
