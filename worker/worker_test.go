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

	"github.com/anthropics/anthropic-sdk-go/v2"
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
				if e.Kind == "done" || e.Kind == "question" || e.Kind == "replied" || e.Kind == "error" || e.Kind == "stopped" {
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
	os.MkdirAll(filepath.Join(dir, "inbox"), 0o700) // Run may not have made it yet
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

// TestStop: a stop file naming the running message cancels it, killing the
// command and what it started in the background, and the message ends as
// stopped; one naming another message is dropped; one naming a message not
// started yet (a hung worker restarted) ends it without running it.
func TestStop(t *testing.T) {
	bare, dir := bareRepo(t), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		Run(ctx, Config{Dir: dir, RepoURL: bare, Fake: true, Out: io.Discard, Poll: 20 * time.Millisecond})
	}()
	stop := filepath.Join(dir, "inbox", "stop")
	put(t, dir, "1-c-1.json", Message{Kind: "chat", Chat: "c-1", Text: "please sleep"})
	// Wait until the command is running (the clone before it can be slow).
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if b, _ := os.ReadFile(filepath.Join(dir, "outbox", "events.jsonl")); strings.Contains(string(b), "sleep 59.71") {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("the command never started: %s", b)
		}
	}
	os.WriteFile(stop, []byte("c-9"), 0o600) // stale: another message
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(stop); err == nil {
		t.Fatal("a stale stop was not dropped")
	}
	start := time.Now()
	os.WriteFile(stop, []byte("c-1"), 0o600)
	ev := events(t, dir, 1)
	if len(ev) != 1 || ev[0].Kind != "stopped" || ev[0].Chat != "c-1" || time.Since(start) > 10*time.Second {
		t.Fatalf("got %+v after %v", ev, time.Since(start))
	}
	time.Sleep(300 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", "sleep 59.71").Output(); len(out) > 0 {
		t.Fatalf("the command's children survived the stop: %s", out)
	}
	os.WriteFile(stop, []byte("c-2"), 0o600)
	put(t, dir, "2-c-2.json", Message{Kind: "chat", Chat: "c-2", Text: "hello"})
	ev = events(t, dir, 2)
	if len(ev) != 2 || ev[1].Kind != "stopped" || ev[1].Chat != "c-2" {
		t.Fatalf("a stop before the start: %+v", ev)
	}
}

// A stopped ticket keeps its conversation and its changes: another ticket
// in between shelves the changes, and a resume carries on with both. Each
// run leaves a note in the chat's memory.
func TestStopResume(t *testing.T) {
	bare, dir := bareRepo(t), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		Run(ctx, Config{Dir: dir, RepoURL: bare, Fake: true, Out: io.Discard, Poll: 20 * time.Millisecond})
	}()
	put(t, dir, "1-T-3.json", Message{Kind: "ticket", Ticket: "T-3", Folder: "demo", Project: "Demo", Title: "Sleep, then write"})
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if b, _ := os.ReadFile(filepath.Join(dir, "outbox", "events.jsonl")); strings.Contains(string(b), "sleep 59.71") {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("the command never started: %s", b)
		}
	}
	os.WriteFile(filepath.Join(dir, "repo", "demo", "partial.txt"), []byte("half done\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "inbox", "stop"), []byte("T-3"), 0o600)
	if ev := events(t, dir, 1); ev[0].Kind != "stopped" {
		t.Fatalf("got %+v", ev)
	}
	var st state
	b, _ := os.ReadFile(filepath.Join(dir, "state", "T-3.json"))
	if json.Unmarshal(b, &st) != nil || !st.Stopped || len(st.Messages) != 2 || len(st.Results) != 1 {
		t.Fatalf("the stopped run was not kept: %s", b)
	}
	put(t, dir, "2-T-4.json", Message{Kind: "ticket", Ticket: "T-4", Folder: "demo", Project: "Demo", Title: "Write a note"})
	if ev := events(t, dir, 2); ev[1].Kind != "done" {
		t.Fatalf("got %+v", ev)
	}
	git := func(args ...string) string {
		out, _ := exec.Command("git", append([]string{"-C", filepath.Join(dir, "repo")}, args...)...).CombinedOutput()
		return string(out)
	}
	if !strings.Contains(git("stash", "list"), "wip-T-3") {
		t.Fatalf("T-3's changes were not shelved: %s", git("stash", "list"))
	}
	put(t, dir, "3-T-3.json", Message{Kind: "resume", Ticket: "T-3", Text: "continue"})
	ev := events(t, dir, 3)
	if ev[2].Kind != "done" || ev[2].Commit == "" {
		t.Fatalf("got %+v", ev)
	}
	if s := git("stash", "list"); s != "" {
		t.Fatalf("the stash is left: %s", s)
	}
	if files := git("show", "--name-only", "--format=", "HEAD"); !strings.Contains(files, "demo/partial.txt") || !strings.Contains(files, "demo/t-3.md") {
		t.Fatalf("the resumed commit lacks the work: %s", files)
	}
	if _, err := os.Stat(filepath.Join(dir, "state", "T-3.json")); err == nil {
		t.Fatal("the finished run's state is left")
	}
	var cs chatState
	b, _ = os.ReadFile(filepath.Join(dir, "state", "chat.json"))
	json.Unmarshal(b, &cs)
	if len(cs.Turns) != 3 {
		t.Fatalf("want a note per run, got %d: %s", len(cs.Turns), b)
	}
	for i, want := range []string{"stopped me", "Finished", "Finished"} {
		if !strings.Contains(string(mustJSON(cs.Turns[i])), want) {
			t.Errorf("note %d lacks %q: %s", i, want, mustJSON(cs.Turns[i]))
		}
	}
	if !strings.Contains(string(mustJSON(cs.Turns[2])), "continue") {
		t.Errorf("the resume note lacks what the user said: %s", mustJSON(cs.Turns[2]))
	}
	// The steps ride in the user turn; the assistant turn is the outcome
	// alone (see noteTicket for the refusal this avoids).
	for i, turn := range cs.Turns {
		u, a := string(mustJSON(turn[0])), string(mustJSON(turn[1]))
		if strings.Contains(a, "- tool:") || strings.Contains(a, "My notes") {
			t.Errorf("note %d: steps in the assistant turn: %s", i, a)
		}
		if !strings.Contains(u, stepsHeader) || !strings.Contains(u, "- tool:") {
			t.Errorf("note %d: no steps in the user turn: %s", i, u)
		}
	}
}

// A note saved in the old shape (steps in the assistant turn) is read in
// the new one, from chat.json as the worker reads it; other turns pass.
func TestRefold(t *testing.T) {
	raw := `[[{"role":"user","content":[{"type":"text","text":"Ticket T-9 \"Errors\""}]},` +
		`{"role":"assistant","content":[{"type":"text","text":"[My notes on the ticket run.]\n- tool: $ ls\n- text: Looks fine.\nFinished and pushed (commit abc): Done it.\nTwo lines."}]}],` +
		`[{"role":"user","content":[{"type":"text","text":"Continue"}]},` +
		`{"role":"assistant","content":[{"type":"text","text":"[My notes on the ticket run.]\nIt ended with an error: boom"}]}],` +
		`[{"role":"user","content":[{"type":"text","text":"Hello"}]},{"role":"assistant","content":[{"type":"text","text":"Hi."}]}]]`
	var turns [][]anthropic.MessageParam
	if err := json.Unmarshal([]byte(raw), &turns); err != nil {
		t.Fatal(err)
	}
	type want struct{ user, assistant string }
	for i, w := range []want{
		{"Ticket T-9 \"Errors\"\n\n" + stepsHeader + "\n- tool: $ ls\n- text: Looks fine.", "Finished and pushed (commit abc): Done it.\nTwo lines."},
		{"Continue", "It ended with an error: boom"},
		{"Hello", "Hi."},
	} {
		got := refold(turns[i])
		u, a := got[0].OfUser.Content[0].OfText.Text, got[1].OfAssistant.Content[0].OfText.Text
		if u != w.user || a != w.assistant {
			t.Errorf("turn %d:\nuser %q\nwant %q\nassistant %q\nwant %q", i, u, w.user, a, w.assistant)
		}
	}
}

// A declined chat reply is an error the page shows, and the turn is not
// saved: the next message is sent without it.
func TestChatRefusal(t *testing.T) {
	bare, dir := bareRepo(t), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		Run(ctx, Config{Dir: dir, RepoURL: bare, Fake: true, Out: io.Discard, Poll: 20 * time.Millisecond})
		close(done)
	}()
	defer func() { cancel(); <-done }()
	time.Sleep(50 * time.Millisecond)

	put(t, dir, "1-c.json", Message{Kind: "chat", Chat: "c-1", Text: "hello"})
	put(t, dir, "2-c.json", Message{Kind: "chat", Chat: "c-2", Text: "please refuse"})
	ev := events(t, dir, 2)
	if len(ev) != 2 || ev[0].Kind != "replied" || ev[1].Kind != "error" || ev[1].Chat != "c-2" ||
		!strings.Contains(ev[1].Text, "declined") || !strings.Contains(ev[1].Text, "reasoning_extraction") {
		t.Fatalf("got %+v", ev)
	}
	var cs chatState
	b, _ := os.ReadFile(filepath.Join(dir, "state", "chat.json"))
	json.Unmarshal(b, &cs)
	if len(cs.Turns) != 1 || strings.Contains(string(b), "refuse") {
		t.Fatalf("the declined turn was saved: %s", b)
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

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

// The hold is refreshed only while the run shows progress: a command or a
// model call in flight, or an event within quiet.
func TestWorking(t *testing.T) {
	lastProgress.Store(time.Now().Add(-2 * quiet).UnixNano())
	if Working() {
		t.Fatal("a quiet run counts as working")
	}
	done := Busy()
	if !Working() {
		t.Fatal("a running command does not count")
	}
	done()
	if !Working() {
		t.Fatal("a command just ended does not count as progress")
	}
	lastProgress.Store(time.Now().Add(-2 * quiet).UnixNano())
	Progress()
	if !Working() {
		t.Fatal("an event does not count")
	}
}
