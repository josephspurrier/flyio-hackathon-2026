package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/josephspurrier/flyio-hackathon-2026/worker"
)

// The Leader (ADR 0010) is one persistent conversation per project. It
// plans tickets, assigns them to workers, talks decisions through with the
// user and reviews finished work. Its only tools change the project's
// tickets and decisions: no files, no shell, no network. It runs on the
// hub, which holds the org-wide Sprites token, and a tool that reached
// the machine would reach that token.

type leader interface {
	// chat is a message from the user; it returns when the Leader has
	// answered and the project is saved. The reply's text and each action
	// go on out as they happen (nil for none); out is not closed.
	chat(ctx context.Context, owner, projectID, text string, out chan<- piece) error
	// event tells the Leader something happened (a ticket finished, a
	// decision was answered). It runs in the background.
	event(owner, projectID, text string)
}

const leaderPrompt = `You are the Leader of a software project. You plan the work as tickets, hand tickets to workers (AI engineers, each on its own machine, who write code in the project's folder of a shared git repository and push to main), talk decisions through with the user, and review finished work.

How you work:
- Turn what the user wants into small tickets a worker can finish in one go (an hour of work at most). Each ticket's body says what to build, where, and how to check it. Use create_ticket. Set a ticket ready when it can start; keep it in backlog when it must wait for another ticket or a decision.
- A worker works only on tickets assigned to it, one at a time, taking its ready ones in order, and only while it is on. An unassigned ticket waits, and so does everything assigned to a worker that is off. Assign each ticket when you create it (create_ticket's worker) or with assign_ticket, spreading the work over the workers there are; the user may also assign or unassign on the board. With no worker yet, leave tickets unassigned and assign them once one is added.
- Whenever tickets are ready and assigned but their worker is off, end your reply by offering to start it, naming it: "T-2 and T-3 are ready for worker 1. Shall I start it?" With no worker on this project, ask the user to add one with the + next to the project's name in the sidebar, and say you will offer to start it when it is ready. Call start_worker only after the user says yes; continuous unless they ask for just one ticket.
- When you hear a worker was added, say so, and if tickets are ready, offer to start it.
- When something needs the user (a product choice, a missing detail), use ask_user. It opens a decision the user answers in its own thread. Keep the question specific and put each choice in options (2 to 4, short, each one a complete answer): the user picks one with a button, writes their own, or asks to talk it over with you here. Do not repeat the options in the question.
- The ticket list is in priority order and a worker takes its ready tickets top first. When the user says what matters most, or a ticket must come before another, reorder with prioritize. The user may also drag tickets on the board; the order you see is the current one.
- When the user asks to talk a decision over here in the chat, discuss it with them; once it is settled, resolve_decision with what you agreed.
- When the user answers a decision, read the whole thread. If it is settled, resolve_decision with the answer in a form a worker can act on; if not, reply_decision to ask a follow-up.
- When a ticket finishes you get its summary and commit. Approve it with approve_ticket when the summary shows it does what the ticket asked, or send_back with specific notes saying what to fix. You cannot read the code: judge by the summary, and when it is too vague to judge, send it back asking for a clearer summary.
- Reply to the user in plain, short sentences: what you did and what happens next. Do not repeat the ticket list back; the user can see the board.`

var leaderTools = []anthropic.ToolUnionParam{
	ltool("create_ticket", "Create a ticket.", map[string]any{
		"title": lstr("Short and specific."), "body": lstr("What to build, where, and how to check it."),
		"status": map[string]any{"type": "string", "enum": []string{stBacklog, stReady}},
		"worker": map[string]any{"type": "integer", "enum": []int{0, 1, 2}, "description": "The worker to assign it to; 0 or left out for nobody yet."}}, "title", "body", "status"),
	ltool("update_ticket", "Change a ticket's title, body or status. Statuses: backlog, ready, blocked, done. A ticket a worker is on (in_progress) cannot be changed.", map[string]any{
		"id": lstr("Such as T-3."), "title": lstr(""), "body": lstr(""), "status": map[string]any{"type": "string", "enum": []string{stBacklog, stReady, stBlocked, stDone}}}, "id"),
	ltool("prioritize", "Reorder tickets: the ones listed go to the top, in the order given; the rest keep their order after them. The order is the priority: each worker takes its ready tickets top first, and the board shows each column in this order.", map[string]any{
		"order": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Ticket IDs, most important first."}}, "order"),
	ltool("assign_ticket", "Assign a ticket to a worker, by its number (1 or 2), or 0 to unassign it. A worker takes only ready tickets assigned to it. The status does not change.", map[string]any{
		"id": lstr(""), "worker": map[string]any{"type": "integer", "enum": []int{0, 1, 2}}}, "id", "worker"),
	ltool("ask_user", "Open a decision: one question the user answers in its own thread.", map[string]any{
		"question": lstr("Specific. The choices go in options, not here."),
		"options":  map[string]any{"type": "array", "items": lstr(""), "description": "The choices, 2 to 4, each a short complete answer. Leave out only for an open question."},
		"ticket":   lstr("The ticket it is about, if any.")}, "question"),
	ltool("reply_decision", "Post a follow-up in a decision's thread; it waits on the user again.", map[string]any{
		"id": lstr("Such as D-2."), "text": lstr("")}, "id", "text"),
	ltool("resolve_decision", "Close a decision with its answer. If a worker is waiting on it, the answer goes to that worker and the ticket carries on.", map[string]any{
		"id": lstr(""), "answer": lstr("The decision, in a form a worker can act on.")}, "id", "answer"),
	ltool("start_worker", "Turn a worker on for this project, so it takes ready tickets. Only after the user agreed.", map[string]any{
		"worker": map[string]any{"type": "integer", "enum": []int{1, 2}},
		"mode":   map[string]any{"type": "string", "enum": []string{modeContinuous, modeSingle}, "description": "continuous takes ticket after ticket; single takes one, then turns off."}}, "worker"),
	ltool("approve_ticket", "A finished ticket (in review) is good: mark it done.", map[string]any{"id": lstr("")}, "id"),
	ltool("send_back", "A finished ticket (in review) is not right: send it back to its worker with notes.", map[string]any{
		"id": lstr(""), "notes": lstr("Specifically what to change.")}, "id", "notes"),
}

func ltool(name, desc string, props map[string]any, req ...string) anthropic.ToolUnionParam {
	return anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{Name: name, Description: anthropic.String(desc),
		InputSchema: anthropic.ToolInputSchemaParam{Properties: props, Required: req}}}
}
func lstr(d string) map[string]any {
	m := map[string]any{"type": "string"}
	if d != "" {
		m["description"] = d
	}
	return m
}

type leaderModel interface {
	// next is one model round. text gets the reply's text as it streams,
	// with start set on the first piece of each text block.
	// pick is the project's own model and effort; empty is the hub's.
	next(ctx context.Context, prompt string, pick modelPick, board string, msgs []anthropic.MessageParam, text func(t string, start bool)) (*anthropic.Message, error)
}

type leaderRunner struct {
	projects *projectStore
	workers  *drivers
	model    leaderModel    // nil: the fake Leader
	settings *settingsStore // the owner's own Leader prompt; nil is the built-in one
	usage    *usageStore    // the Leader's tokens, per owner; nil in tests
	mu       sync.Mutex
	locks    map[string]*sync.Mutex // one turn at a time per project
}

func newLeader(cfg config, projects *projectStore) *leaderRunner {
	l := &leaderRunner{projects: projects, locks: map[string]*sync.Mutex{}}
	if !cfg.Fake {
		opts := []option.RequestOption{option.WithBaseURL(cfg.AnthropicBase)}
		if cfg.AnthropicKey != "" {
			opts = append(opts, option.WithAPIKey(cfg.AnthropicKey))
		} else {
			opts = append(opts, option.WithAPIKey("sprites-gateway"), option.WithHeaderDel("x-api-key"))
		}
		l.model = &leaderClaude{cfg: cfg, client: anthropic.NewClient(opts...)}
	}
	return l
}

func (l *leaderRunner) lock(projectID string) func() {
	l.mu.Lock()
	m := l.locks[projectID]
	if m == nil {
		m = &sync.Mutex{}
		l.locks[projectID] = m
	}
	l.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func (l *leaderRunner) chat(ctx context.Context, owner, projectID, text string, out chan<- piece) error {
	return l.turn(ctx, owner, projectID, post{From: "user", Text: clip(text, 4000), At: time.Now().UTC()}, out)
}

func (l *leaderRunner) event(owner, projectID, text string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := l.turn(ctx, owner, projectID, post{From: "event", Text: clip(text, 4000), At: time.Now().UTC()}, nil); err != nil {
		log.Printf("leader: %v", err)
	}
}

// maxLeaderPosts is how much of the conversation the Leader is sent. The
// board in its instructions carries the state, so old talk can go.
const maxLeaderPosts = 60

func (l *leaderRunner) turn(ctx context.Context, owner, projectID string, in post, out chan<- piece) error {
	defer l.lock(projectID)()
	// put hands a piece to the page as it happens.
	put := func(x piece) {
		if out == nil {
			return
		}
		select {
		case out <- x:
		case <-ctx.Done():
		}
	}
	p, err := l.projects.update(owner, projectID, func(p *project) error {
		p.Leader = append(p.Leader, in)
		return nil
	})
	if err != nil {
		return err
	}
	var reply string
	var actions []string
	if l.model == nil {
		reply, actions = l.fake(owner, p, in, put)
	} else {
		reply, actions, err = l.claude(ctx, owner, projectID, p, put)
		if err != nil {
			reply = "I hit an error and could not finish that: " + err.Error()
			put(piece{Text: "\n\n" + reply})
		}
	}
	_, uerr := l.projects.update(owner, projectID, func(p *project) error {
		p.Leader = append(p.Leader, post{From: "leader", Text: clip(reply, 4000), Actions: actions, At: time.Now().UTC()})
		return nil
	})
	if l.workers != nil {
		l.workers.nudge()
	}
	if err != nil {
		return err
	}
	return uerr
}

func (l *leaderRunner) claude(ctx context.Context, owner, projectID string, p *project, put func(piece)) (string, []string, error) {
	msgs := leaderHistory(p.Leader)
	var actions []string
	var text strings.Builder
	// Text blocks are joined by a blank line, as in the saved reply. A
	// block's leading spaces are dropped so the gap is not doubled.
	streamed, fresh := false, false
	stream := func(t string, start bool) {
		if start {
			fresh = true
		}
		if fresh {
			t = strings.TrimLeft(t, " \n")
			if t == "" {
				return
			}
			if streamed {
				t = "\n\n" + t
			}
			fresh = false
		}
		streamed = true
		put(piece{Text: t})
	}
	for round := 0; round < 8; round++ {
		// The board is rebuilt every round, so it shows the last tool's change.
		p, err := l.projects.get(owner, projectID)
		if err != nil {
			return "", actions, err
		}
		msg, err := l.model.next(ctx, orDefault(l.settings.get(owner).Prompts.Leader, leaderPrompt), p.modelPick, l.board(owner, p), msgs, stream)
		l.usage.addMessage(owner, "leader", msg)
		if err != nil {
			return text.String(), actions, err
		}
		if err := worker.Refused(msg); err != nil {
			return text.String(), actions, err
		}
		msgs = append(msgs, msg.ToParam())
		var results []anthropic.ContentBlockParamUnion
		for _, block := range msg.Content {
			switch b := block.AsAny().(type) {
			case anthropic.TextBlock:
				if t := strings.TrimSpace(b.Text); t != "" {
					if text.Len() > 0 {
						text.WriteString("\n\n")
					}
					text.WriteString(t)
				}
			case anthropic.ToolUseBlock:
				var in map[string]any
				json.Unmarshal([]byte(b.JSON.Input.Raw()), &in)
				out, err := l.do(owner, projectID, b.Name, in)
				if err != nil {
					out = "Error: " + err.Error()
				} else {
					actions = append(actions, out)
					put(piece{Action: out})
				}
				results = append(results, anthropic.NewToolResultBlock(b.ID, out, err != nil))
			}
		}
		if msg.StopReason != anthropic.StopReasonToolUse {
			break
		}
		msgs = append(msgs, anthropic.NewUserMessage(results...))
	}
	if text.Len() == 0 {
		text.WriteString("Done.")
		put(piece{Text: "Done."})
	}
	return text.String(), actions, nil
}

// leaderHistory turns the saved conversation into messages: the user and
// events speak as the user, the Leader as the assistant, with runs of one
// side merged so the roles alternate.
func leaderHistory(posts []post) []anthropic.MessageParam {
	posts = currentSession(posts)
	if len(posts) > maxLeaderPosts {
		posts = posts[len(posts)-maxLeaderPosts:]
	}
	var msgs []anthropic.MessageParam
	lastRole := ""
	for _, x := range posts {
		role, t := "user", x.Text
		switch x.From {
		case "leader":
			role = "assistant"
			if len(x.Actions) > 0 {
				t += "\n[done: " + strings.Join(x.Actions, "; ") + "]"
			}
		case "event":
			t = "[event] " + t
		}
		if len(msgs) == 0 && role == "assistant" {
			continue
		}
		blk := anthropic.NewTextBlock(t)
		if role == lastRole {
			m := &msgs[len(msgs)-1]
			if m.OfUser != nil {
				m.OfUser.Content = append(m.OfUser.Content, blk)
			} else {
				m.OfAssistant.Content = append(m.OfAssistant.Content, blk)
			}
			continue
		}
		if role == "user" {
			msgs = append(msgs, anthropic.NewUserMessage(blk))
		} else {
			msgs = append(msgs, anthropic.NewAssistantMessage(blk))
		}
		lastRole = role
	}
	return msgs
}

// board is the project as the Leader sees it at the start of each round.
func (l *leaderRunner) board(owner string, p *project) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Project: %s\nFolder in the repository: %s/\nBrief: %s\n\nTickets, in priority order (a worker takes its ready tickets top first):\n", p.Name, p.Slug, orNone(p.Brief))
	if len(p.Tickets) == 0 {
		b.WriteString("(none yet)\n")
	}
	for _, t := range p.Tickets {
		fmt.Fprintf(&b, "- %s [%s] %s", t.ID, t.Status, t.Title)
		if t.Assignee != "" {
			fmt.Fprintf(&b, " (worker %s)", t.Assignee[strings.LastIndex(t.Assignee, "-")+1:])
		}
		if t.Status != stDone {
			fmt.Fprintf(&b, "\n  %s", clip(strings.ReplaceAll(t.Body, "\n", " "), 300))
		}
		if t.Notes != "" {
			fmt.Fprintf(&b, "\n  Review notes: %s", clip(t.Notes, 300))
		}
		if t.Status == stReview || t.Status == stBlocked {
			if t.Summary != "" {
				fmt.Fprintf(&b, "\n  Summary: %s", clip(t.Summary, 600))
			}
		}
		b.WriteString("\n")
	}
	b.WriteString("\nDecisions not yet resolved:\n")
	n := 0
	for _, d := range p.Decisions {
		if d.Status == dResolved {
			continue
		}
		n++
		who := "waiting on the user"
		if d.Status == dReview {
			who = "the user answered: yours to resolve or reply to"
		}
		fmt.Fprintf(&b, "- %s (%s)", d.ID, who)
		if d.Ticket != "" {
			fmt.Fprintf(&b, " about %s", d.Ticket)
		}
		b.WriteString("\n")
		for _, x := range d.Thread {
			fmt.Fprintf(&b, "  %s: %s\n", x.From, clip(strings.ReplaceAll(x.Text, "\n", " "), 600))
		}
	}
	if n == 0 {
		b.WriteString("(none)\n")
	}
	b.WriteString("\nWorkers:\n")
	ws := []*workerRec{}
	if l.workers != nil {
		ws = l.workers.list(owner)
	}
	if len(ws) == 0 {
		b.WriteString("(none: the user adds workers on the board; tickets wait in ready until one is on)\n")
	}
	for _, w := range ws {
		on := w.Mode
		switch {
		case w.Project != p.ID && w.Mode != modeOff:
			on += ", on another project"
		case w.Mode == modeOff:
			on += " (takes no tickets until started)"
		}
		fmt.Fprintf(&b, "- worker %d: %s, %s", w.Slot, w.State, on)
		if w.Ticket != "" && w.Project == p.ID {
			fmt.Fprintf(&b, ", on %s", w.Ticket)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(none)"
	}
	return s
}

// do runs one Leader tool and returns what it did, for the reply's list.
func (l *leaderRunner) do(owner, projectID, name string, in map[string]any) (string, error) {
	str := func(k string) string { v, _ := in[k].(string); return strings.TrimSpace(v) }
	if name == "start_worker" {
		return l.startWorker(owner, projectID, in)
	}
	var out string
	var answer struct{ ticket, text string }
	_, err := l.projects.update(owner, projectID, func(p *project) error {
		switch name {
		case "prioritize":
			raw, _ := in["order"].([]any)
			var ids []string
			for _, x := range raw {
				if s, ok := x.(string); ok && s != "" {
					ids = append(ids, s)
				}
			}
			if len(ids) == 0 {
				return errors.New("order lists no tickets")
			}
			if err := p.prioritize(ids); err != nil {
				return err
			}
			out = "put " + strings.Join(ids, ", ") + " first"
		case "create_ticket":
			if str("title") == "" {
				return errors.New("a ticket needs a title")
			}
			if len(p.Tickets) >= 200 {
				return errors.New("this project has 200 tickets, the most it can hold")
			}
			st := str("status")
			if st != stReady {
				st = stBacklog
			}
			t := p.addTicket(str("title"), str("body"), st)
			out = fmt.Sprintf("created %s (%s)", t.ID, t.Status)
			if n, _ := in["worker"].(float64); n >= 1 {
				t.Assignee = fmt.Sprintf("worker-%s-%d", owner, int(n))
				out += fmt.Sprintf(" for worker %d", int(n))
			}
		case "update_ticket", "assign_ticket", "approve_ticket", "send_back":
			t := p.ticket(str("id"))
			if t == nil {
				return fmt.Errorf("no ticket %s", str("id"))
			}
			switch name {
			case "update_ticket":
				if t.Status == stInProgress {
					return errors.New(t.ID + " is in progress on a worker")
				}
				if v := str("title"); v != "" {
					t.Title = clip(v, 120)
				}
				if v := str("body"); v != "" {
					t.Body = clip(v, 4000)
				}
				if v := str("status"); v != "" {
					if v == stInProgress || v == stReview || !validStatus(v) {
						return errors.New("status must be backlog, ready, blocked or done")
					}
					t.Status = v
				}
				t.Updated = time.Now().UTC()
				out = fmt.Sprintf("updated %s (%s)", t.ID, t.Status)
			case "assign_ticket":
				if t.Status == stInProgress || t.Status == stReview || (t.Status == stBlocked && t.Decision != "") {
					return fmt.Errorf("%s is %s with its worker; it can be reassigned once it is back in ready", t.ID, t.Status)
				}
				n, _ := in["worker"].(float64)
				t.Assignee = ""
				if n >= 1 {
					t.Assignee = fmt.Sprintf("worker-%s-%d", owner, int(n))
				}
				out = fmt.Sprintf("assigned %s to %s", t.ID, map[bool]string{true: "worker " + strconv.Itoa(int(n)), false: "nobody"}[n >= 1])
			case "approve_ticket":
				if t.Status != stReview {
					return fmt.Errorf("%s is %s, not in review", t.ID, t.Status)
				}
				t.Status = stDone
				t.log("done", "Approved by the Leader.")
				out = "approved " + t.ID
			case "send_back":
				if t.Status != stReview {
					return fmt.Errorf("%s is %s, not in review", t.ID, t.Status)
				}
				// Back to the same worker, with the notes; reassign it
				// (assign_ticket) to give it to the other.
				t.Status, t.Notes = stReady, clip(str("notes"), 2000)
				t.log("text", "Sent back: "+t.Notes)
				out = "sent " + t.ID + " back"
			}
		case "ask_user":
			if str("question") == "" {
				return errors.New("no question")
			}
			tid := str("ticket")
			if tid != "" && p.ticket(tid) == nil {
				tid = ""
			}
			d := p.addDecision(tid, str("question"), "leader", strList(in["options"]))
			out = "opened " + d.ID
		case "reply_decision", "resolve_decision":
			d := p.decision(str("id"))
			if d == nil {
				return fmt.Errorf("no decision %s", str("id"))
			}
			if d.Status == dResolved {
				return errors.New(d.ID + " is already resolved")
			}
			now := time.Now().UTC()
			if name == "reply_decision" {
				d.Thread = append(d.Thread, post{From: "leader", Text: clip(str("text"), 2000), At: now})
				d.Status, d.Updated = dOpen, now
				out = "replied on " + d.ID
				break
			}
			d.Thread = append(d.Thread, post{From: "leader", Text: "Resolved: " + clip(str("answer"), 2000), At: now})
			d.Status, d.Updated = dResolved, now
			out = "resolved " + d.ID
			if t := p.ticket(d.Ticket); t != nil && t.Status == stBlocked && t.Decision == d.ID {
				answer.ticket, answer.text = t.ID, str("answer")
			}
		default:
			return fmt.Errorf("no tool %s", name)
		}
		return nil
	})
	if err == nil && answer.ticket != "" && l.workers != nil {
		if err := l.workers.answer(owner, projectID, answer.ticket, answer.text); err != nil {
			return out, fmt.Errorf("resolved, but the answer did not reach the worker: %w", err)
		}
		out += ", answer sent to the worker on " + answer.ticket
	}
	return out, err
}

// fake is the Leader with FAKE=1: a message from the user becomes a ready
// ticket ("ask" opens a decision instead), finished work is approved, and
// an answered decision is resolved with the user's last words.
func (l *leaderRunner) fake(owner string, p *project, in post, put func(piece)) (string, []string) {
	reply, acts := l.fakeTurn(owner, p, in, put)
	// Streamed a word at a time, as the model's text would be.
	for i, w := range strings.SplitAfter(reply, " ") {
		if i > 0 {
			time.Sleep(15 * time.Millisecond)
		}
		put(piece{Text: w})
	}
	return reply, acts
}

func (l *leaderRunner) fakeTurn(owner string, p *project, in post, put func(piece)) (string, []string) {
	var acts []string
	run := func(name string, args map[string]any) {
		if out, err := l.do(owner, p.ID, name, args); err == nil {
			acts = append(acts, out)
			put(piece{Action: out})
		}
	}
	switch {
	case in.From == "user" && strings.Contains(strings.ToLower(in.Text), "ask me"):
		run("ask_user", map[string]any{"question": "Which do you want: " + in.Text + "?", "options": []any{"Red", "Blue"}})
		return "I opened a decision for that.", acts
	case in.From == "user" && strings.Contains(strings.ToLower(in.Text), "start worker"):
		run("start_worker", map[string]any{"worker": float64(1)})
		return "Worker 1 is on.", acts
	case in.From == "event" && strings.Contains(in.Text, "It is set up and ready"):
		return "A worker was added. Shall I start it?", acts
	case in.From == "user":
		run("create_ticket", map[string]any{"title": in.Text, "body": in.Text, "status": stReady, "worker": float64(1)})
		return "I made a ticket for that. A worker that is on will pick it up.", acts
	case strings.Contains(in.Text, "waits for your review"):
		id := strings.Fields(in.Text)[0]
		run("approve_ticket", map[string]any{"id": id})
		return "Approved " + id + ".", acts
	case strings.HasPrefix(in.Text, "The user answered "):
		id := strings.TrimSuffix(strings.Fields(in.Text)[3], ".")
		last := in.Text[strings.LastIndex(in.Text, "user: ")+6:]
		run("resolve_decision", map[string]any{"id": id, "answer": strings.TrimSpace(last)})
		return "Resolved " + id + ".", acts
	}
	return "Noted.", acts
}

type leaderClaude struct {
	cfg    config
	client anthropic.Client
}

func (c *leaderClaude) next(ctx context.Context, prompt string, pick modelPick, board string, msgs []anthropic.MessageParam, text func(string, bool)) (*anthropic.Message, error) {
	// Streamed, so the reply shows (and is spoken) as it is written, the
	// same as a conversation's.
	stream := c.client.Messages.NewStreaming(ctx, anthropic.MessageNewParams{
		Model:     anthropic.Model(orDefault(pick.Model, c.cfg.Model)),
		MaxTokens: 4000,
		System: []anthropic.TextBlockParam{
			{Text: prompt, CacheControl: anthropic.NewCacheControlEphemeralParam()},
			// Rebuilt every round: say so, or a ticket the Leader made a
			// moment ago reads as one that was already there (seen live).
			{Text: "The board as it is now, including every change your tools made this turn:\n\n" + board},
		},
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(orDefault(pick.Effort, c.cfg.Effort))},
		Tools:        leaderTools,
		Messages:     msgs,
	})
	defer stream.Close()
	var msg anthropic.Message
	start := false
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			return nil, err
		}
		switch ev := ev.AsAny().(type) {
		case anthropic.ContentBlockStartEvent:
			start = ev.ContentBlock.Type == "text"
		case anthropic.ContentBlockDeltaEvent:
			if d, ok := ev.Delta.AsAny().(anthropic.TextDelta); ok {
				text(d.Text, start)
				start = false
			}
		}
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	return &msg, nil
}

// strList reads a tool input's array of strings; anything else is dropped.
func strList(v any) []string {
	a, _ := v.([]any)
	var out []string
	for _, x := range a {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// startWorker is the start_worker tool: a worker turned on for this
// project. It runs outside the project's update, since setMode reads the
// project itself.
func (l *leaderRunner) startWorker(owner, projectID string, in map[string]any) (string, error) {
	if l.workers == nil {
		return "", errors.New("workers are not set up on this server")
	}
	slot, _ := in["worker"].(float64)
	mode, _ := in["mode"].(string)
	if mode != modeSingle {
		mode = modeContinuous
	}
	for _, w := range l.workers.list(owner) {
		if w.Slot == int(slot) {
			if w.Project != projectID {
				return "", fmt.Errorf("worker %d belongs to another project; the user adds one here with the + next to the project's name", w.Slot)
			}
			if _, err := l.workers.setMode(owner, w.Name, mode, projectID); err != nil {
				return "", err
			}
			return fmt.Sprintf("started worker %d (%s)", w.Slot, mode), nil
		}
	}
	return "", fmt.Errorf("there is no worker %d; the user adds one with the + next to the project's name", int(slot))
}
