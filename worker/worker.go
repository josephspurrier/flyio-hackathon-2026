// Package worker is the program that runs on each worker Sprite (ADR 0010).
//
// It is a Sprites service, so it must never exit: the service manager
// restarts anything that does. It watches inbox/ for tickets, answers and
// chat messages the hub writes there, works one at a time with a Claude tool loop in a
// clone of the worker repo, and appends what it does as JSON lines to
// outbox/events.jsonl, which the hub reads by byte offset. Nothing here
// reaches the hub: the hub is private and the worker cannot call it.
package worker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// Message is one inbox file.
type Message struct {
	Kind    string `json:"kind"` // ticket, answer, resume (a stopped ticket, with Text) or chat
	Ticket  string `json:"ticket"`
	Chat    string `json:"chat,omitempty"` // for kind chat: its id, c-<digits>
	Text    string `json:"text,omitempty"` // for kind chat or resume: what the user said
	Folder  string `json:"folder"`         // the project's folder in the repo
	Project string `json:"project"`
	Title   string `json:"title,omitempty"`
	Body    string `json:"body,omitempty"`
	Notes   string `json:"notes,omitempty"`  // the Leader's review, when sent back
	Answer  string `json:"answer,omitempty"` // for kind answer
	// Brief is the project's description as it is now; the user can edit
	// it, so every ticket and chat carries the current one.
	Brief string `json:"brief,omitempty"`
	// System is the owner's own system prompt from the hub's Settings page
	// (TicketPrompt or ChatPrompt replaced); empty is the built-in one.
	// Every message carries it, so an edit reaches the next model call.
	System string `json:"system,omitempty"`
	// Model and Effort are the worker's own, picked on the hub's page;
	// empty is MODEL and EFFORT. Carried the same way, for the same reason.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// Event is one line of the outbox.
type Event struct {
	At     time.Time `json:"at"`
	Ticket string    `json:"ticket"`
	Chat   string    `json:"chat,omitempty"` // set on a chat's events instead of Ticket
	Kind   string    `json:"kind"`           // started, text, tool, result, usage, question, done, replied, stopped, error
	Text   string    `json:"text"`
	Commit string    `json:"commit,omitempty"`
	Failed bool      `json:"failed,omitempty"` // for result: the step failed
	// Tokens, on usage (sent after each model round), is the output tokens
	// this run has spent so far: the page shows it while the worker works.
	Tokens int64 `json:"tokens,omitempty"`
	// Options are a question's choices, shown to the user as buttons.
	Options []string `json:"options,omitempty"`
}

type Config struct {
	Dir     string // inbox, outbox, state and repo live here
	RepoURL string // https://github.com/owner/name.git, or a local path in tests
	// TokenFile holds the GitHub token, given to git through a credential
	// helper so it never appears in a URL, a remote or a log.
	TokenFile     string
	AnthropicBase string
	AnthropicKey  string // only off a Sprite; the gateway adds the key
	Model         string
	Effort        string
	Fake          bool      // a scripted model: no network but git
	Out           io.Writer // events are copied here too (the service log)
	Poll          time.Duration
}

// Run works until ctx ends. Errors are reported as events, never returned:
// returning would end the service, and the manager would only restart it.
func Run(ctx context.Context, cfg Config) {
	if cfg.Poll == 0 {
		cfg.Poll = time.Second
	}
	if cfg.Out == nil {
		cfg.Out = os.Stdout
	}
	w := &worker{cfg: cfg}
	if cfg.Fake {
		w.model = &fakeModel{}
	} else {
		w.model = newClaude(cfg)
	}
	for _, d := range []string{"inbox/done", "outbox", "state"} {
		os.MkdirAll(filepath.Join(cfg.Dir, d), 0o700)
	}
	w.emit(Event{Kind: "text", Text: "worker started"})
	t := time.NewTicker(cfg.Poll)
	defer t.Stop()
	for {
		w.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type worker struct {
	cfg   Config
	model model
	mu    sync.Mutex // the outbox, and trail
	// trail is what the ticket in hand has done so far (its steps and
	// what it said), for the note noteTicket leaves in the chat.
	trail []string
}

// drain handles inbox files oldest first. A file is moved to done/ only
// once handled, so a worker stopped mid-ticket starts that ticket again
// when it is turned back on.
func (w *worker) drain(ctx context.Context) {
	names, _ := filepath.Glob(filepath.Join(w.cfg.Dir, "inbox", "*.json"))
	sort.Strings(names)
	for _, n := range names {
		if ctx.Err() != nil {
			return
		}
		b, err := os.ReadFile(n)
		var m Message
		if err == nil {
			err = json.Unmarshal(b, &m)
		}
		var last Event
		id := m.Ticket
		if m.Kind == "chat" {
			id = m.Chat
		}
		valid := validTicket(m.Ticket)
		if m.Kind == "chat" {
			valid = validID("c-", m.Chat)
		}
		if err == nil && !valid {
			err = fmt.Errorf("not a ticket or a chat this worker knows (kind %q)", m.Kind)
		}
		if err != nil || !valid {
			last = Event{Kind: "error", Ticket: m.Ticket, Chat: m.Chat, Text: fmt.Sprintf("bad inbox file %s: %v", filepath.Base(n), err)}
		} else if w.stopAsked(id) {
			// Stopped before it began: after a restart of a hung worker.
			last = Event{Kind: "stopped", Ticket: m.Ticket, Chat: m.Chat, Text: "Stopped by the user."}
		} else {
			w.mu.Lock()
			w.trail = nil
			w.mu.Unlock()
			mctx, cancel := context.WithCancel(ctx)
			Progress()
			Hold(mctx, "worker-run", Working)
			stopped := w.watchStop(mctx, cancel, id)
			last, err = w.handle(mctx, m)
			cancel()
			switch {
			case ctx.Err() != nil:
				return // the service stopped: leave the file to start again
			case stopped():
				last = Event{Kind: "stopped", Ticket: m.Ticket, Chat: m.Chat, Text: "Stopped by the user."}
			case err != nil:
				last = Event{Kind: "error", Ticket: m.Ticket, Chat: m.Chat, Text: err.Error()}
			}
		}
		// Moved before the last event goes out: the hub may stop the
		// service the moment it reads that event, and a file still in
		// the inbox would run the ticket again at the next start.
		os.Rename(n, filepath.Join(w.cfg.Dir, "inbox", "done", filepath.Base(n)))
		if m.Kind != "chat" && valid {
			w.noteTicket(m, last)
		}
		w.emit(last)
	}
}

// The user stops a run from the app: the hub writes inbox/stop holding the
// ticket or chat to stop (a name drain does not take for a message, it
// ends in .json). While a message runs, watchStop looks for it every poll
// and cancels the run: the model call and any command in flight end, and
// the message ends as stopped. A stop naming another message is stale (it
// came as that one finished) and is dropped.

func (w *worker) stopPath() string { return filepath.Join(w.cfg.Dir, "inbox", "stop") }

// stopAsked reports whether a stop names id, and removes the file.
func (w *worker) stopAsked(id string) bool {
	b, err := os.ReadFile(w.stopPath())
	if err != nil {
		return false
	}
	os.Remove(w.stopPath())
	return strings.TrimSpace(string(b)) == id
}

func (w *worker) watchStop(ctx context.Context, cancel context.CancelFunc, id string) func() bool {
	var hit atomic.Bool
	go func() {
		t := time.NewTicker(w.cfg.Poll)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if w.stopAsked(id) {
					hit.Store(true)
					cancel()
					return
				}
			}
		}
	}()
	return hit.Load
}

func validTicket(s string) bool { return validID("T-", s) }

// validID is a prefix and up to 20 digits: a ticket (T-12) or a chat
// (c-1764000000000000000).
func validID(prefix, s string) bool {
	if !strings.HasPrefix(s, prefix) || len(s) > len(prefix)+20 || len(s) == len(prefix) {
		return false
	}
	for _, c := range s[len(prefix):] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func (w *worker) emit(e Event) {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	Progress()
	b, _ := json.Marshal(e)
	b = append(b, '\n')
	w.mu.Lock()
	defer w.mu.Unlock()
	if e.Ticket != "" && (e.Kind == "tool" || e.Kind == "text") {
		w.trail = append(w.trail, e.Kind+": "+clip(e.Text, trailLine))
	}
	f, err := os.OpenFile(filepath.Join(w.cfg.Dir, "outbox", "events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		f.Write(b)
		f.Close()
	}
	w.cfg.Out.Write(b)
}

// state is a ticket paused on a question: the conversation so far and the
// tool results of the round that asked, which go back with the answer.
// state is a ticket's conversation, saved when it pauses: on a question
// (AskID names the ask_user call the answer goes to) or on a stop (Stopped;
// Results then holds a result for every call of the last turn, the cut
// ones saying so). An answer or a resume carries on from it, with all the
// context the run had.
type state struct {
	Stopped  bool                               `json:"stopped,omitempty"`
	Msg      Message                            `json:"msg"`
	Messages []anthropic.MessageParam           `json:"messages"`
	Results  []anthropic.ContentBlockParamUnion `json:"results"`
	AskID    string                             `json:"ask_id"`
}

func (w *worker) statePath(ticket string) string {
	return filepath.Join(w.cfg.Dir, "state", ticket+".json")
}

// handle works one message and returns the event that ends it (done or
// question), which the caller sends.
func (w *worker) handle(ctx context.Context, m Message) (Event, error) {
	repo := filepath.Join(w.cfg.Dir, "repo")
	switch m.Kind {
	case "ticket":
		if st, err := w.loadState(m.Ticket); err == nil && st.Stopped {
			// Set ready again after a stop: carry on from where it was
			// rather than start over, with the ticket as it is now.
			st.Msg.Body, st.Msg.Notes = m.Body, m.Notes
			m.Kind, m.Text = "resume", "The ticket is yours again: carry on with it."
			return w.resume(ctx, m, repo, st)
		}
		w.emit(Event{Kind: "started", Ticket: m.Ticket, Text: m.Title})
		w.shelve(ctx, repo)
		if err := w.fresh(ctx, repo); err != nil {
			return Event{}, fmt.Errorf("git: %w", err)
		}
		os.MkdirAll(filepath.Join(repo, m.Folder), 0o755)
		msgs := []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(ticketPrompt(m)))}
		return w.loop(ctx, m, repo, msgs)
	case "answer", "resume":
		st, err := w.loadState(m.Ticket)
		if err != nil && m.Kind == "resume" && m.Body != "" {
			// Nothing saved (stopped before the run could keep it): start
			// the ticket again, with what the user said.
			m.Kind = "ticket"
			m.Notes = strings.TrimSpace(m.Notes + "\n\nThe user stopped an earlier try at this, then said: " + m.Text)
			return w.handle(ctx, m)
		}
		if err != nil {
			return Event{}, fmt.Errorf("no paused work for %s", m.Ticket)
		}
		return w.resume(ctx, m, repo, st)
	case "chat":
		return w.chat(ctx, m, repo)
	}
	return Event{}, fmt.Errorf("unknown message kind %q", m.Kind)
}

func (w *worker) loadState(ticket string) (state, error) {
	var st state
	b, err := os.ReadFile(w.statePath(ticket))
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	return st, err
}

// resume carries on a paused ticket: with the answer to its question, or
// after a stop with what the user said.
func (w *worker) resume(ctx context.Context, m Message, repo string, st state) (Event, error) {
	res := st.Results
	if m.Kind == "answer" && st.AskID != "" {
		w.emit(Event{Kind: "text", Ticket: m.Ticket, Text: "Got the answer, carrying on."})
		res = append(res, anthropic.NewToolResultBlock(st.AskID, "The answer: "+m.Answer, false))
	} else {
		w.emit(Event{Kind: "started", Ticket: m.Ticket, Text: st.Msg.Title})
		if err := w.unshelve(ctx, repo, m.Ticket); err != nil {
			return Event{}, fmt.Errorf("git: %w", err)
		}
		said := strings.TrimSpace(m.Text + m.Answer)
		if said == "" {
			said = "Carry on."
		}
		res = append(res, anthropic.NewTextBlock("The user stopped you here, then said: "+said))
	}
	if m.Brief != "" {
		st.Msg.Brief = m.Brief
	}
	// The prompt as it is now: it may have been edited since the stop.
	st.Msg.System = m.System
	st.Msg.Model, st.Msg.Effort = m.Model, m.Effort
	msgs := append(st.Messages, anthropic.NewUserMessage(res...))
	return w.loop(ctx, st.Msg, repo, msgs)
}

// A stopped ticket's changes stay in the checkout, so a resume (or a chat
// about it) finds them. A different ticket starting then shelves them in a
// stash named for the stopped one, and its resume takes them back.
func (w *worker) shelve(ctx context.Context, repo string) {
	b, err := os.ReadFile(filepath.Join(w.cfg.Dir, "state", "stopped"))
	if err != nil {
		return
	}
	if st, err := w.git(ctx, repo, "status", "--porcelain"); err == nil && st != "" {
		w.git(ctx, repo, "stash", "push", "-u", "-m", "wip-"+strings.TrimSpace(string(b)))
	}
	os.Remove(filepath.Join(w.cfg.Dir, "state", "stopped"))
}

func (w *worker) unshelve(ctx context.Context, repo, ticket string) error {
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		return w.fresh(ctx, repo)
	}
	list, _ := w.git(ctx, repo, "stash", "list", "--format=%gd %s")
	for _, l := range strings.Split(list, "\n") {
		ref, msg, _ := strings.Cut(strings.TrimSpace(l), " ")
		if strings.HasSuffix(msg, "wip-"+ticket) {
			if err := w.fresh(ctx, repo); err != nil {
				return err
			}
			_, err := w.git(ctx, repo, "stash", "pop", ref)
			return err
		}
	}
	return nil // as the stop left it, or nothing was changed
}

// briefNote tells the chat about the project description when it is new
// to the conversation or has changed since it was last told.
func briefNote(was, now string) string {
	switch {
	case now == was:
		return ""
	case now == "":
		return "(The project no longer has a description.)\n\n"
	case was == "":
		return "(The project is described as: " + now + ")\n\n"
	}
	return "(The user changed the project description. It is now: " + now + ")\n\n"
}

func ticketPrompt(m Message) string {
	var b strings.Builder
	if m.Brief != "" {
		fmt.Fprintf(&b, "The project %q is described as:\n%s\n\n", m.Project, m.Brief)
	}
	fmt.Fprintf(&b, "Ticket %s for the project %q: %s\n\n%s\n\n", m.Ticket, m.Project, m.Title, m.Body)
	if m.Notes != "" {
		fmt.Fprintf(&b, "This ticket was sent back after review. The reviewer's notes:\n%s\n\nThe earlier work is already in the repo.\n\n", m.Notes)
	}
	fmt.Fprintf(&b, "Work in the folder %s/ of the repository (the current directory is the repository root).", m.Folder)
	return b.String()
}

const TicketPrompt = `You are a software engineer working one ticket on a Linux machine of your own. You have a clone of a git repository and the tools to read, write and edit files and run commands.

Do the ticket completely, then call finish with a short summary of what you did and how to try it. Commit nothing yourself: finish commits and pushes your changes.

- Stay inside the project folder the ticket names. Other folders belong to other projects.
- Check your work: run the code or its tests before you finish.
- If something is genuinely unclear and a wrong guess would waste the work (a product choice, not a detail you can decide), call ask_user with one specific question, its choices in options, and stop. Otherwise make a reasonable choice and mention it in the summary.
- Keep the code small and plain. No secrets in files.`

var tools = []anthropic.ToolUnionParam{
	tool("bash", "Run a bash command in the repository root and return its output (stdout and stderr, cut to 30,000 characters). Times out after 120 seconds. For git status or diff, tests, building and running code. Do not commit or push: finish does that.",
		map[string]any{"command": str("The command.")}, "command"),
	tool("read_file", "Read a text file, with line numbers. Paths are relative to the repository root.",
		map[string]any{"path": str("The file."), "offset": num("First line, from 1."), "limit": num("Lines to read, 2000 at most.")}, "path"),
	tool("write_file", "Create or replace a file with the given content, making its folders.",
		map[string]any{"path": str("The file."), "content": str("The whole new content.")}, "path", "content"),
	tool("edit_file", "Replace old_string with new_string in a file. old_string must occur exactly once unless replace_all is true.",
		map[string]any{"path": str("The file."), "old_string": str("Exact text to replace."), "new_string": str("Its replacement."), "replace_all": map[string]any{"type": "boolean"}}, "path", "old_string", "new_string"),
	tool("glob", "List files matching a pattern such as \"src/**/*.go\", relative to the repository root.",
		map[string]any{"pattern": str("The pattern.")}, "pattern"),
	tool("grep", "Search file contents with a regular expression (grep -rnE), in a folder or file.",
		map[string]any{"pattern": str("The expression."), "path": str("Folder or file; the repository root if left out.")}, "pattern"),
	tool("ask_user", "Ask the person who owns the project one question and stop work until they answer. Only for a real decision you cannot make yourself.",
		map[string]any{"question": str("One specific question. The choices go in options, not here."),
			"options": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "The choices, 2 to 4, each a short complete answer. Leave out only for an open question."}}, "question"),
	tool("finish", "The ticket is done: commit and push the changes, and report.",
		map[string]any{"summary": str("What you did and how to try it, in a few sentences.")}, "summary"),
}

func tool(name, desc string, props map[string]any, req ...string) anthropic.ToolUnionParam {
	return anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{Name: name, Description: anthropic.String(desc),
		InputSchema: anthropic.ToolInputSchemaParam{Properties: props, Required: req}}}
}
func str(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
func num(d string) map[string]any { return map[string]any{"type": "integer", "description": d} }

// maxRounds caps one ticket's model calls, so a confused run cannot spend
// without end.
const maxRounds = 60

func (w *worker) loop(ctx context.Context, m Message, repo string, msgs []anthropic.MessageParam) (Event, error) {
	var spent int64
	for round := 0; round < maxRounds; round++ {
		msg, err := w.model.next(ctx, false, m, msgs)
		if err != nil {
			if ctx.Err() != nil {
				// Stopped while the model thought: msgs ends on the user's
				// turn, and the resume's note follows it as another (the API
				// joins consecutive user turns).
				return Event{}, w.saveStopped(m, msgs, nil, ctx.Err())
			}
			return Event{}, fmt.Errorf("model: %w", err)
		}
		spent += msg.Usage.OutputTokens
		w.emit(Event{Kind: "usage", Ticket: m.Ticket, Tokens: spent})
		if err := Refused(msg); err != nil {
			return Event{}, err
		}
		msgs = append(msgs, msg.ToParam())
		var results []anthropic.ContentBlockParamUnion
		askID, question, summary, finished := "", "", "", false
		var options []string
		for _, block := range msg.Content {
			switch b := block.AsAny().(type) {
			case anthropic.TextBlock:
				if t := strings.TrimSpace(b.Text); t != "" {
					w.emit(Event{Kind: "text", Ticket: m.Ticket, Text: clip(t, 2000)})
				}
			case anthropic.ToolUseBlock:
				var in map[string]any
				json.Unmarshal([]byte(b.JSON.Input.Raw()), &in)
				switch b.Name {
				case "ask_user":
					askID, question = b.ID, s(in, "question")
					options = nil
					if a, ok := in["options"].([]any); ok {
						for _, x := range a {
							if o, ok := x.(string); ok {
								options = append(options, o)
							}
						}
					}
					continue
				case "finish":
					finished, summary = true, s(in, "summary")
					results = append(results, anthropic.NewToolResultBlock(b.ID, "Finished.", false))
					continue
				}
				w.emit(Event{Kind: "tool", Ticket: m.Ticket, Text: clip(describe(b.Name, in), toolCmdMax)})
				if ctx.Err() != nil {
					continue // stopped: saveStopped answers the calls not run
				}
				out, err := runTool(ctx, repo, b.Name, in)
				if err != nil {
					out = "Error: " + err.Error()
				}
				if ctx.Err() != nil {
					out += "\n(The user stopped you while this ran.)"
				}
				w.result(Event{Ticket: m.Ticket}, out, err)
				results = append(results, anthropic.NewToolResultBlock(b.ID, out, err != nil))
			}
		}
		if ctx.Err() != nil {
			return Event{}, w.saveStopped(m, msgs, answerAll(msg, results), ctx.Err())
		}
		if finished || (msg.StopReason != anthropic.StopReasonToolUse && askID == "") {
			if summary == "" {
				summary = lastText(msg)
			}
			commit, err := w.push(ctx, repo, m.Ticket+": "+clip(m.Title, 70))
			if err != nil {
				return Event{}, fmt.Errorf("push: %w", err)
			}
			os.Remove(w.statePath(m.Ticket))
			return Event{Kind: "done", Ticket: m.Ticket, Text: clip(summary, 2000), Commit: commit}, nil
		}
		if askID != "" {
			st := state{Msg: m, Messages: msgs, Results: results, AskID: askID}
			b, _ := json.Marshal(st)
			if err := os.WriteFile(w.statePath(m.Ticket), b, 0o600); err != nil {
				return Event{}, err
			}
			return Event{Kind: "question", Ticket: m.Ticket, Text: clip(question, 2000), Options: options}, nil
		}
		msgs = append(msgs, anthropic.NewUserMessage(results...))
	}
	return Event{}, fmt.Errorf("gave up after %d rounds", maxRounds)
}

// saveStopped keeps a stopped ticket's conversation for a resume, and
// returns err (the stop) for the caller to report.
func (w *worker) saveStopped(m Message, msgs []anthropic.MessageParam, results []anthropic.ContentBlockParamUnion, err error) error {
	b, _ := json.Marshal(state{Stopped: true, Msg: m, Messages: msgs, Results: results})
	os.WriteFile(w.statePath(m.Ticket), b, 0o600)
	os.WriteFile(filepath.Join(w.cfg.Dir, "state", "stopped"), []byte(m.Ticket), 0o600)
	return err
}

// answerAll adds a result for each tool call of msg that has none (those
// the stop cut off, and an ask_user or finish in the same turn), since the
// API refuses a call without its result.
func answerAll(msg *anthropic.Message, results []anthropic.ContentBlockParamUnion) []anthropic.ContentBlockParamUnion {
	has := map[string]bool{}
	for _, r := range results {
		if r.OfToolResult != nil {
			has[r.OfToolResult.ToolUseID] = true
		}
	}
	for _, block := range msg.Content {
		if b, ok := block.AsAny().(anthropic.ToolUseBlock); ok && !has[b.ID] {
			results = append(results, anthropic.NewToolResultBlock(b.ID, "Not run: the user stopped you first.", true))
		}
	}
	return results
}

// RefusalError is a reply the API declined: a normal 200 with
// stop_reason "refusal", no content, and a category. Unchecked, one reads
// as an empty reply: a worker's chat once answered "Hello" with nothing at
// all, and saving that empty turn would have kept the cause in every later
// call of that chat.
type RefusalError struct{ Category string }

func (e *RefusalError) Error() string {
	if e.Category == "" {
		return "the model declined to answer"
	}
	return "the model declined to answer (" + e.Category + ")"
}

// Refused is the reply's refusal as an error, or nil. Callers check it
// before reading the content, and do not save the turn when it is set.
func Refused(msg *anthropic.Message) error {
	if msg == nil || msg.StopReason != anthropic.StopReasonRefusal {
		return nil
	}
	return &RefusalError{Category: string(msg.StopDetails.Category)}
}

func lastText(msg *anthropic.Message) string {
	for i := len(msg.Content) - 1; i >= 0; i-- {
		if t, ok := msg.Content[i].AsAny().(anthropic.TextBlock); ok && strings.TrimSpace(t.Text) != "" {
			return t.Text
		}
	}
	return "Done."
}

func s(in map[string]any, k string) string { v, _ := in[k].(string); return v }

// toolCmdMax and toolOutMax bound what a step's events carry: the page
// shows a command on one line and five lines of output, and the rest in a
// dialog, so the command is kept whole and the output's start is enough.
const (
	toolCmdMax = 2000
	toolOutMax = 3000
)

// failedRe matches what shell appends when a command did not succeed. The
// model sees the same text either way (a failing command is information,
// not a tool error); the flag is only for the page's red wrench.
var failedRe = regexp.MustCompile(`\n\((timed out|exit status \d+|signal: [^)]*)\)$`)

// result reports a step's output after it ran, for the step shown before.
func (w *worker) result(e Event, out string, err error) {
	e.Kind, e.Text = "result", clip(strings.TrimRight(out, "\n"), toolOutMax)
	e.Failed = err != nil || failedRe.MatchString(out)
	w.emit(e)
}

func describe(name string, in map[string]any) string {
	switch name {
	case "bash":
		return "$ " + s(in, "command")
	case "grep":
		return "grep " + s(in, "pattern") + " " + s(in, "path")
	case "glob":
		return "glob " + s(in, "pattern")
	}
	return name + " " + s(in, "path")
}

func clip(t string, n int) string {
	if r := []rune(t); len(r) > n {
		return string(r[:n]) + "..."
	}
	return t
}

// --- chat ---

// A chat is the owner talking to this worker directly, from its page in the
// app: the same machine, clone and tools as a ticket, without the board.
// The conversation is kept in state/chat.json, the newest chatTurns turns
// of it, so the worker remembers what was said across messages and
// restarts. A chat waits behind a ticket in the inbox: the worker works one
// message at a time, and cutting into a ticket's tool loop could leave its
// commit half made.

const ChatPrompt = `You are a coding worker on a Linux machine of your own, with a clone of a git repository and the tools to read, write and edit files and run commands. The person who owns you is talking to you directly, typed or spoken. A spoken message is a transcript and may have misheard words; your reply may be read aloud.

- Answer briefly and plainly: a few sentences, no tables or headings, lists only when asked. Lead with the answer.
- Look before you answer: read the files or run the command instead of guessing, and say what you checked.
- You also work tickets from a project board. Each ticket run shows up in this conversation as a note of what it was and what you did, so when the user asks about it or says "continue", that is what they mean. Otherwise you talk and do what you are asked.
- Commit and push only when asked, with the push tool. Changes you do not push are put aside when your next ticket starts, so say so if you leave any.
- When you change files, stay in the project's folder unless told otherwise. No secrets in files or replies.`

var chatTools = append(append([]anthropic.ToolUnionParam{}, tools[:6]...),
	tool("push", "Commit every change in the repository and push it to main. Only when the user asked for it.",
		map[string]any{"message": str("The commit message, one line.")}, "message"))

const (
	chatTurns  = 12
	chatRounds = 30
)

type chatState struct {
	Turns [][]anthropic.MessageParam `json:"turns"`
	// Brief is the project description the chat was last told, so a
	// changed one is passed on once, not with every message.
	Brief string `json:"brief,omitempty"`
}

// The page shows a worker's tickets and its chat as one conversation, so
// the chat model is given the tickets too: each ticket run (a start, an
// answer, a resume) ends with a note in chat.json, a turn of its own that
// says what the ticket was, the steps taken and how it ended. A stopped
// ticket keeps its full conversation besides (state/<ticket>.json), and
// the hub sends the next thing the user says to it as a resume, not here.
//
// The steps go in the user turn, as a record handed to the model, and the
// assistant turn holds only how the run ended. Measured 2026-11-25 on
// Sonnet 5.5: with the steps written as the assistant's own text, a chat
// that held two such notes was declined as "reasoning_extraction" on every
// try (a replayed trace of the model's own steps looks like a request to
// reproduce its reasoning), while the same history with the steps moved to
// the user turn, or left out, was answered every time (3 of 3 each).
const (
	trailLine  = 300 // a step's text in the note
	trailSteps = 40  // the newest steps kept
	noteBody   = 2000
)

func (w *worker) noteTicket(m Message, last Event) {
	w.mu.Lock()
	trail := w.trail
	w.trail = nil
	w.mu.Unlock()
	title, body, project := m.Title, m.Body, m.Project
	if st, err := w.loadState(m.Ticket); err == nil {
		title, body, project = st.Msg.Title, st.Msg.Body, st.Msg.Project
	}
	var ask strings.Builder
	switch m.Kind {
	case "ticket":
		fmt.Fprintf(&ask, "[Not typed by the user: a ticket from the board.] Ticket %s %q, project %q:\n%s", m.Ticket, title, project, clip(body, noteBody))
		if m.Notes != "" {
			fmt.Fprintf(&ask, "\n\nSent back after review: %s", clip(m.Notes, noteBody))
		}
	case "answer":
		fmt.Fprintf(&ask, "[Not typed here: the answer to your question on %s.] %s", m.Ticket, clip(m.Answer, noteBody))
	default:
		said := m.Text
		if said == "" {
			said = "Carry on."
		}
		fmt.Fprintf(&ask, "[About ticket %s %q, which you were stopped on.] %s", m.Ticket, title, clip(said, noteBody))
	}
	if len(trail) > 0 {
		ask.WriteString("\n\n" + stepsHeader + "\n")
		if len(trail) > trailSteps {
			fmt.Fprintf(&ask, "(%d earlier steps left out)\n", len(trail)-trailSteps)
			trail = trail[len(trail)-trailSteps:]
		}
		for _, t := range trail {
			ask.WriteString("- " + t + "\n")
		}
	}
	var did strings.Builder
	switch last.Kind {
	case "done":
		fmt.Fprintf(&did, "Finished and pushed (commit %s): %s", last.Commit, last.Text)
	case "question":
		fmt.Fprintf(&did, "Paused to ask the user: %s", last.Text)
	case "stopped":
		did.WriteString("The user stopped me here. My changes are still in the checkout, and the whole run is saved: what the user says next goes back to that run.")
	default:
		fmt.Fprintf(&did, "It ended with an error: %s", last.Text)
	}
	p := filepath.Join(w.cfg.Dir, "state", "chat.json")
	var st chatState
	if b, err := os.ReadFile(p); err == nil {
		json.Unmarshal(b, &st)
	}
	st.Turns = append(st.Turns, []anthropic.MessageParam{
		anthropic.NewUserMessage(anthropic.NewTextBlock(strings.TrimRight(ask.String(), "\n"))),
		anthropic.NewAssistantMessage(anthropic.NewTextBlock(did.String())),
	})
	st.Turns = st.Turns[max(0, len(st.Turns)-chatTurns):]
	b, _ := json.Marshal(st)
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, b, 0o600)
}

// stepsHeader opens the steps of a ticket run in its note's user turn.
const stepsHeader = "[The steps that run took, from the worker's log.]"

// oldNotes opened the assistant turn of a note written before the steps
// moved to the user turn (see noteTicket).
const oldNotes = "[My notes on the ticket run.]\n"

// refold rewrites a note in the old shape into the new one as the chat is
// read, so a worker whose chat.json already holds such notes is answered
// again without losing them. Any other turn comes back as it was.
func refold(turn []anthropic.MessageParam) []anthropic.MessageParam {
	if len(turn) != 2 || turn[0].OfUser == nil || turn[1].OfAssistant == nil ||
		len(turn[0].OfUser.Content) != 1 || len(turn[1].OfAssistant.Content) != 1 {
		return turn
	}
	u, a := turn[0].OfUser.Content[0].OfText, turn[1].OfAssistant.Content[0].OfText
	if u == nil || a == nil || !strings.HasPrefix(a.Text, oldNotes) {
		return turn
	}
	body := strings.TrimPrefix(a.Text, oldNotes)
	end := len(body)
	for _, p := range []string{"Finished and pushed", "Paused to ask the user", "The user stopped me", "It ended with an error"} {
		if k := strings.LastIndex(body, "\n"+p); k >= 0 && k < end {
			end = k
		} else if strings.HasPrefix(body, p) {
			end = 0
		}
	}
	steps, outcome := strings.TrimSpace(body[:end]), strings.TrimSpace(body[end:])
	ask := u.Text
	if steps != "" {
		ask += "\n\n" + stepsHeader + "\n" + steps
	}
	return []anthropic.MessageParam{
		anthropic.NewUserMessage(anthropic.NewTextBlock(ask)),
		anthropic.NewAssistantMessage(anthropic.NewTextBlock(outcome)),
	}
}

func (w *worker) chat(ctx context.Context, m Message, repo string) (Event, error) {
	if err := w.ready(ctx, repo); err != nil {
		return Event{}, fmt.Errorf("git: %w", err)
	}
	p := filepath.Join(w.cfg.Dir, "state", "chat.json")
	var st chatState
	if b, err := os.ReadFile(p); err == nil {
		json.Unmarshal(b, &st)
	}
	var msgs []anthropic.MessageParam
	for _, t := range st.Turns {
		msgs = append(msgs, refold(t)...)
	}
	start := len(msgs)
	text := m.Text
	if m.Project != "" {
		text = fmt.Sprintf("(Your project is %q, in the folder %s/.)\n\n%s", m.Project, m.Folder, text)
	}
	text = briefNote(st.Brief, m.Brief) + text
	st.Brief = m.Brief
	msgs = append(msgs, anthropic.NewUserMessage(anthropic.NewTextBlock(text)))
	var spent int64
	for round := 0; round < chatRounds; round++ {
		msg, err := w.model.next(ctx, true, m, msgs)
		if err != nil {
			return Event{}, fmt.Errorf("model: %w", err)
		}
		spent += msg.Usage.OutputTokens
		w.emit(Event{Kind: "usage", Chat: m.Chat, Tokens: spent})
		if err := Refused(msg); err != nil {
			// Not saved: the turn is dropped, so the next message is sent
			// without it.
			return Event{}, err
		}
		msgs = append(msgs, msg.ToParam())
		var results []anthropic.ContentBlockParamUnion
		for _, block := range msg.Content {
			switch b := block.AsAny().(type) {
			case anthropic.TextBlock:
				if t := strings.TrimSpace(b.Text); t != "" {
					w.emit(Event{Kind: "text", Chat: m.Chat, Text: clip(t, 4000)})
				}
			case anthropic.ToolUseBlock:
				var in map[string]any
				json.Unmarshal([]byte(b.JSON.Input.Raw()), &in)
				var out string
				var err error
				if b.Name == "push" {
					w.emit(Event{Kind: "tool", Chat: m.Chat, Text: clip("git push: "+s(in, "message"), toolCmdMax)})
					var c string
					if c, err = w.push(ctx, repo, clip(s(in, "message"), 100)); err == nil {
						out = "Pushed commit " + c + "."
						if c == "" {
							out = "Nothing to commit."
						}
					}
				} else {
					w.emit(Event{Kind: "tool", Chat: m.Chat, Text: clip(describe(b.Name, in), toolCmdMax)})
					out, err = runTool(ctx, repo, b.Name, in)
				}
				if err != nil {
					out = "Error: " + err.Error()
				}
				w.result(Event{Chat: m.Chat}, out, err)
				results = append(results, anthropic.NewToolResultBlock(b.ID, out, err != nil))
			}
		}
		if msg.StopReason != anthropic.StopReasonToolUse || len(results) == 0 {
			st.Turns = append(st.Turns, msgs[start:])
			st.Turns = st.Turns[max(0, len(st.Turns)-chatTurns):]
			b, _ := json.Marshal(st)
			os.WriteFile(p, b, 0o600)
			return Event{Kind: "replied", Chat: m.Chat}, nil
		}
		msgs = append(msgs, anthropic.NewUserMessage(results...))
	}
	return Event{}, fmt.Errorf("gave up after %d rounds", chatRounds)
}

// ready makes sure there is a clone. A clean one is brought up to date
// with main; one with changes (from an earlier chat) is left as it is.
func (w *worker) ready(ctx context.Context, repo string) error {
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		return w.fresh(ctx, repo)
	}
	if st, err := w.git(ctx, repo, "status", "--porcelain"); err == nil && st == "" {
		return w.fresh(ctx, repo)
	}
	return nil
}

// --- the model ---

// next is one model call; chat picks the chat prompt and tools over the
// ticket ones.
type model interface {
	// m carries the owner's prompt, model and effort (each empty for the default).
	next(ctx context.Context, chat bool, m Message, msgs []anthropic.MessageParam) (*anthropic.Message, error)
}

type claude struct {
	cfg    Config
	client anthropic.Client
}

func newClaude(cfg Config) *claude {
	opts := []option.RequestOption{option.WithBaseURL(cfg.AnthropicBase)}
	if cfg.AnthropicKey != "" {
		opts = append(opts, option.WithAPIKey(cfg.AnthropicKey))
	} else {
		// The Sprites gateway attaches the key; the SDK needs a placeholder.
		opts = append(opts, option.WithAPIKey("sprites-gateway"), option.WithHeaderDel("x-api-key"))
	}
	return &claude{cfg: cfg, client: anthropic.NewClient(opts...)}
}

func (c *claude) next(ctx context.Context, chat bool, m Message, msgs []anthropic.MessageParam) (*anthropic.Message, error) {
	system, model, effort := m.System, c.cfg.Model, c.cfg.Effort
	if m.Model != "" {
		model = m.Model
	}
	if m.Effort != "" {
		effort = m.Effort
	}
	// The conversation grows by a round each call: a cache breakpoint on
	// the newest message makes each call pay only for what is new.
	last := msgs[len(msgs)-1]
	if u := last.OfUser; u != nil && len(u.Content) > 0 {
		if cc := u.Content[len(u.Content)-1].GetCacheControl(); cc != nil {
			*cc = anthropic.NewCacheControlEphemeralParam()
		}
	}
	p := anthropic.MessageNewParams{
		Model:     anthropic.Model(model),
		MaxTokens: 16000,
		System:    []anthropic.TextBlockParam{{Text: TicketPrompt}},
		Tools:     tools,
		Messages:  msgs,
	}
	if chat {
		p.System, p.Tools = []anthropic.TextBlockParam{{Text: ChatPrompt}}, chatTools
	}
	if system != "" {
		p.System = []anthropic.TextBlockParam{{Text: system}}
	}
	if effort != "" {
		p.OutputConfig = anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(effort)}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	defer Busy()() // bounded by the timeout above, so a hang holds the Sprite at most that long
	msg, err := c.client.Messages.New(ctx, p)
	// Drop the breakpoint again: only the newest message may carry one, or
	// the request soon has more than the four allowed.
	if u := last.OfUser; u != nil && len(u.Content) > 0 {
		if cc := u.Content[len(u.Content)-1].GetCacheControl(); cc != nil {
			*cc = anthropic.CacheControlEphemeralParam{}
		}
	}
	return msg, err
}

// fakeModel writes a file named after the ticket, asks a question first
// when the ticket says "ask", and finishes: the whole path with no key.
type fakeModel struct{ n int }

func (f *fakeModel) next(_ context.Context, chat bool, _ Message, msgs []anthropic.MessageParam) (*anthropic.Message, error) {
	f.n++
	if chat {
		return f.chat(msgs)
	}
	first := ""
	if u := msgs[0].OfUser; u != nil && len(u.Content) > 0 && u.Content[0].OfText != nil {
		first = u.Content[0].OfText.Text
	}
	ticket, folder := "T-0", "project"
	fmt.Sscanf(first, "Ticket %s", &ticket)
	if i := strings.LastIndex(first, "folder "); i >= 0 {
		folder = strings.TrimSuffix(strings.Fields(first[i+7:])[0], "/")
	}
	asked := false
	for _, m := range msgs {
		if b, _ := json.Marshal(m); strings.Contains(string(b), "The answer: ") {
			asked = true
		}
	}
	var content string
	switch {
	case len(msgs) == 1 && strings.Contains(strings.ToLower(first), "ask"):
		content = fmt.Sprintf(`[{"type":"text","text":"One question first."},{"type":"tool_use","id":"ask%d","name":"ask_user","input":{"question":"Blue or green?","options":["Blue","Green"]}}]`, f.n)
	case len(msgs) == 1 && strings.Contains(strings.ToLower(first), "sleep"):
		// A long command, for testing Stop and resume.
		content = fmt.Sprintf(`[{"type":"tool_use","id":"s%d","name":"bash","input":{"command":"sleep 59.71 & sleep 59.71"}}]`, f.n)
	case !hasWrite(msgs):
		body := "Work for " + ticket
		if asked {
			body += " (answered)"
		}
		in, _ := json.Marshal(map[string]string{"path": folder + "/" + strings.ToLower(ticket) + ".md", "content": body + "\n"})
		content = fmt.Sprintf(`[{"type":"tool_use","id":"w%d","name":"write_file","input":%s}]`, f.n, in)
	default:
		content = fmt.Sprintf(`[{"type":"tool_use","id":"f%d","name":"finish","input":{"summary":"Wrote %s/%s.md."}}]`, f.n, folder, strings.ToLower(ticket))
	}
	raw := fmt.Sprintf(`{"id":"msg_fake","type":"message","role":"assistant","model":"fake","content":%s,"stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1}}`, content)
	var m anthropic.Message
	return &m, json.Unmarshal([]byte(raw), &m)
}

// chat answers a chat: it lists the repository, then says what it heard.
func (f *fakeModel) chat(msgs []anthropic.MessageParam) (*anthropic.Message, error) {
	said := ""
	for i := len(msgs) - 1; i >= 0 && said == ""; i-- {
		if u := msgs[i].OfUser; u != nil && len(u.Content) > 0 && u.Content[0].OfText != nil {
			said = u.Content[0].OfText.Text
		}
	}
	if i := strings.LastIndex(said, "\n\n"); i >= 0 {
		said = said[i+2:]
	}
	if strings.Contains(said, "refuse") {
		var m anthropic.Message
		return &m, json.Unmarshal([]byte(`{"id":"msg_fake","type":"message","role":"assistant","model":"fake","content":[],"stop_reason":"refusal","stop_details":{"type":"refusal","category":"reasoning_extraction"},"usage":{"input_tokens":1,"output_tokens":0}}`), &m)
	}
	last := msgs[len(msgs)-1].OfUser
	var content, stop string
	if last != nil && len(last.Content) > 0 && last.Content[0].OfToolResult != nil {
		in, _ := json.Marshal([]map[string]string{{"type": "text", "text": "You said: " + said + ". The repository is listed above."}})
		content, stop = string(in), "end_turn"
	} else {
		// "sleep" runs a long command, for testing Stop.
		cmd := "ls"
		if strings.Contains(said, "sleep") {
			cmd = "sleep 59.71 & sleep 59.71"
		}
		content, stop = fmt.Sprintf(`[{"type":"tool_use","id":"c%d","name":"bash","input":{"command":%q}}]`, f.n, cmd), "tool_use"
	}
	raw := fmt.Sprintf(`{"id":"msg_fake","type":"message","role":"assistant","model":"fake","content":%s,"stop_reason":%q,"usage":{"input_tokens":1,"output_tokens":1}}`, content, stop)
	var m anthropic.Message
	return &m, json.Unmarshal([]byte(raw), &m)
}

func hasWrite(msgs []anthropic.MessageParam) bool {
	for _, m := range msgs {
		if b, _ := json.Marshal(m); strings.Contains(string(b), `"write_file"`) {
			return true
		}
	}
	return false
}

// --- tools ---

const maxOut = 30000

func runTool(ctx context.Context, repo, name string, in map[string]any) (string, error) {
	path := func() (string, error) {
		p := s(in, "path")
		if p == "" {
			return repo, nil
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(repo, p)
		}
		return filepath.Clean(p), nil
	}
	switch name {
	case "bash":
		return shell(ctx, repo, s(in, "command"), 120*time.Second)
	case "read_file":
		p, _ := path()
		f, err := os.Open(p)
		if err != nil {
			return "", err
		}
		defer f.Close()
		off, lim := 1, 2000
		if v, ok := in["offset"].(float64); ok && v >= 1 {
			off = int(v)
		}
		if v, ok := in["limit"].(float64); ok && v >= 1 && v < 2000 {
			lim = int(v)
		}
		var b strings.Builder
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for n := 1; sc.Scan(); n++ {
			if n >= off && n < off+lim {
				fmt.Fprintf(&b, "%6d\t%s\n", n, clip(sc.Text(), 2000))
			}
		}
		if b.Len() == 0 {
			return "(empty, or no lines in that range)", nil
		}
		return clip(b.String(), maxOut), nil
	case "write_file":
		p, _ := path()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", err
		}
		c := s(in, "content")
		return fmt.Sprintf("Wrote %d bytes to %s.", len(c), s(in, "path")), os.WriteFile(p, []byte(c), 0o644)
	case "edit_file":
		p, _ := path()
		b, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		old, nw := s(in, "old_string"), s(in, "new_string")
		n := strings.Count(string(b), old)
		all, _ := in["replace_all"].(bool)
		switch {
		case old == "":
			return "", errors.New("old_string is empty")
		case n == 0:
			return "", errors.New("old_string was not found")
		case n > 1 && !all:
			return "", fmt.Errorf("old_string occurs %d times: give more context or set replace_all", n)
		}
		return fmt.Sprintf("Replaced %d occurrence(s).", n), os.WriteFile(p, []byte(strings.ReplaceAll(string(b), old, nw)), 0o644)
	case "glob":
		return shell(ctx, repo, "shopt -s globstar nullglob; for f in "+s(in, "pattern")+"; do echo \"$f\"; done | head -500", 30*time.Second)
	case "grep":
		p, _ := path()
		cmd := exec.CommandContext(ctx, "grep", "-rnE", "--exclude-dir=.git", "-e", s(in, "pattern"), p)
		cmd.Dir = repo
		out, _ := cmd.CombinedOutput()
		if len(out) == 0 {
			return "No matches.", nil
		}
		return clip(string(out), maxOut), nil
	}
	return "", fmt.Errorf("no tool named %s", name)
}

func shell(ctx context.Context, dir, command string, limit time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	defer Busy()()
	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	cmd.Dir = dir
	// Its own process group, killed whole: a stop or a timeout also ends
	// what the command started in the background (go get ... &).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	res := clip(string(out), maxOut)
	if ctx.Err() == context.DeadlineExceeded {
		return res + "\n(timed out)", nil
	}
	if err != nil {
		return res + "\n(" + err.Error() + ")", nil
	}
	if res == "" {
		res = "(no output)"
	}
	return res, nil
}

// --- git ---

func (w *worker) git(ctx context.Context, dir string, args ...string) (string, error) {
	pre := []string{"-c", "user.name=Sprite Agent worker", "-c", "user.email=worker@sprites.invalid"}
	if w.cfg.TokenFile != "" {
		// The helper reads the token from its file each time git asks.
		h := fmt.Sprintf(`!f() { echo username=x-access-token; printf "password="; tr -d "\n\r " < %s; echo; }; f`, w.cfg.TokenFile)
		pre = append(pre, "-c", "credential.helper=", "-c", "credential.helper="+h)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	defer Busy()()
	cmd := exec.CommandContext(ctx, "git", append(pre, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", args[0], err, clip(strings.TrimSpace(string(out)), 500))
	}
	return strings.TrimSpace(string(out)), nil
}

// fresh makes the clone match origin/main exactly, so each ticket starts
// from what is pushed and nothing a stopped run left behind.
func (w *worker) fresh(ctx context.Context, repo string) error {
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		if _, err := w.git(ctx, w.cfg.Dir, "clone", w.cfg.RepoURL, "repo"); err != nil {
			return err
		}
	}
	for _, a := range [][]string{{"fetch", "origin"}, {"checkout", "-B", "main", "origin/main"}, {"reset", "--hard", "origin/main"}, {"clean", "-fdx"}} {
		if _, err := w.git(ctx, repo, a...); err != nil {
			return err
		}
	}
	return nil
}

// push commits everything and pushes to main, rebasing on whatever the
// other worker pushed meanwhile. It returns the commit, or "" when there
// was nothing to commit.
func (w *worker) push(ctx context.Context, repo, message string) (string, error) {
	if _, err := w.git(ctx, repo, "add", "-A"); err != nil {
		return "", err
	}
	if st, _ := w.git(ctx, repo, "status", "--porcelain"); st == "" {
		return "", nil
	}
	if _, err := w.git(ctx, repo, "commit", "-q", "-m", message); err != nil {
		return "", err
	}
	var err error
	for try := 0; try < 3; try++ {
		if _, err = w.git(ctx, repo, "pull", "-q", "--rebase", "origin", "main"); err != nil {
			continue
		}
		if _, err = w.git(ctx, repo, "push", "-q", "origin", "HEAD:main"); err == nil {
			return w.git(ctx, repo, "rev-parse", "HEAD")
		}
	}
	return "", err
}
