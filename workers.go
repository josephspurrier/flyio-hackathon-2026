package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/josephspurrier/flyio-hackathon-2026/worker"
)

// The worker driver (ADR 0010): it creates each worker Sprite, copies the
// worker program and the GitHub token onto it, turns its service on and
// off, writes tickets and answers to its inbox, and reads its outbox by
// byte offset into the project's tickets.

// maxWorkers per user is hard-coded: each one is a Sprite and a model
// running on its own.
const maxWorkers = 2

// Modes. Off stops the service. Single takes one ticket and turns itself
// off; continuous keeps taking ready tickets.
const (
	modeOff        = "off"
	modeSingle     = "single"
	modeContinuous = "continuous"
)

type workerRec struct {
	Name    string    `json:"name"`
	Slot    int       `json:"slot"`
	Mode    string    `json:"mode"`
	Project string    `json:"project,omitempty"` // the project it takes tickets from
	Ticket  string    `json:"ticket,omitempty"`  // the ticket it holds
	Chat    string    `json:"chat,omitempty"`    // a chat message it has not answered yet
	State   string    `json:"state"`             // setting up, ready, error
	Error   string    `json:"error,omitempty"`
	Offset  int64     `json:"offset"`        // how much of the outbox is read
	Bin     string    `json:"bin,omitempty"` // binVersion of the program it runs
	Created time.Time `json:"created"`
	// The worker's own model and effort; empty is the hub's MODEL and EFFORT.
	modelPick
	// Tokens is what the run in hand has spent so far (output tokens, from
	// the worker's usage events), for the page's "Working" line. It goes
	// into the run's last log line and back to zero when the run ends.
	Tokens int64 `json:"tokens,omitempty"`
	// Stopped is the ticket the user last stopped on this worker. The
	// worker kept its whole conversation, so the next thing the user says
	// on the worker's page goes back to that ticket (a resume) rather than
	// to a chat that never saw it. Taking another ticket clears it.
	Stopped string `json:"stopped,omitempty"`

	answered string // the chat apply saw answered, during one follow
}

const (
	wSettingUp = "setting up"
	wReady     = "ready"
	wError     = "error"
)

// Paths on a worker Sprite.
const (
	wDir    = "/home/sprite/w"
	wBin    = wDir + "/worker"
	wToken  = wDir + "/github.token"
	wOutbox = wDir + "/outbox/events.jsonl"
)

type workerConfig struct {
	BinFile   string // the linux worker binary to copy onto each Sprite
	TokenFile string // the GitHub token to copy
	RepoURL   string
	RepoWeb   string // for links to commits
	Model     string
	Effort    string
	Anthropic string // the gateway URL the workers use
}

type drivers struct {
	dir      string
	cfg      workerConfig
	api      spritesAPI
	projects *projectStore
	leader   leader
	mirror   *mirror
	settings *settingsStore // the owner's own worker prompts; nil is the built-in ones
	usage    *usageStore    // a run's output tokens, per owner; nil in tests
	mu       sync.Mutex     // the worker files
	logMu    sync.Mutex     // the workers' histories (workerlog.go)
	kick     chan struct{}
	poll     time.Duration
}

func (d *drivers) path(owner string) string { return filepath.Join(d.dir, owner+".json") }

func (d *drivers) load(owner string) []*workerRec {
	b, err := os.ReadFile(d.path(owner))
	var ws []*workerRec
	if err == nil {
		json.Unmarshal(b, &ws)
	}
	return ws
}

func (d *drivers) save(owner string, ws []*workerRec) error {
	os.MkdirAll(d.dir, 0o700)
	b, _ := json.MarshalIndent(ws, "", " ")
	p := d.path(owner)
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		return err
	}
	d.mirror.mark(p)
	return nil
}

// edit changes one owner's workers under the lock and saves them.
func (d *drivers) edit(owner string, f func(ws []*workerRec) ([]*workerRec, error)) ([]*workerRec, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	ws, err := f(d.load(owner))
	if err != nil {
		return ws, err
	}
	return ws, d.save(owner, ws)
}

func (d *drivers) list(owner string) []*workerRec {
	d.mu.Lock()
	defer d.mu.Unlock()
	ws := d.load(owner)
	if ws == nil {
		ws = []*workerRec{}
	}
	return ws
}

func (d *drivers) nudge() {
	select {
	case d.kick <- struct{}{}:
	default:
	}
}

// add creates a worker in the first free slot and sets it up in the
// background; the page shows "setting up" until it is ready. Made from an
// open project (projectID), it joins that project, off: it takes no
// tickets until the user or the Leader starts it.
// add makes a worker for a project. A worker belongs to the project it was
// added from for good: it cannot be moved to another (its folder, chats and
// tickets are that project's), and deleting the project removes it.
func (d *drivers) add(owner, projectID string) (*workerRec, error) {
	if projectID == "" {
		return nil, errors.New("a worker is added from its project")
	}
	if _, err := d.projects.get(owner, projectID); err != nil {
		return nil, err
	}
	var w *workerRec
	_, err := d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		if len(ws) >= maxWorkers {
			return ws, fmt.Errorf("%w: %d workers at most", errTooMany, maxWorkers)
		}
		slot := 1
		for _, x := range ws {
			if x.Slot == slot {
				slot = 2
			}
		}
		w = &workerRec{Name: fmt.Sprintf("worker-%s-%d", owner, slot), Slot: slot, Mode: modeOff, Project: projectID, State: wSettingUp, Created: time.Now().UTC()}
		return append(ws, w), nil
	})
	if err != nil {
		return nil, err
	}
	go d.setup(owner, w.Name, w.Created)
	return w, nil
}

// setup creates the worker's Sprite. created tells this worker from a newer
// one in the same slot (same name), added after this one was removed.
func (d *drivers) setup(owner, name string, created time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	bin := d.binVersion()
	err := d.install(ctx, name)
	kept := false
	d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		for _, w := range ws {
			if w.Name == name && w.Created.Equal(created) {
				kept = true
				w.State, w.Error, w.Bin = wReady, "", bin
				if err != nil {
					w.State, w.Error = wError, err.Error()
				}
			}
		}
		return ws, nil
	})
	// Removed while it was being set up: remove's destroy ran before the
	// Sprite existed (or while it was half made), so the Sprite created here
	// would be left running with no worker. Delete it now, unless a newer
	// worker in the same slot has taken the name.
	if !kept {
		if !d.has(owner, name) {
			if e := d.api.destroy(ctx, name); e != nil {
				log.Printf("workers: deleting %s, removed while setting up: %v", name, e)
			}
		}
		return
	}
	if err != nil {
		log.Printf("workers: setting up %s: %v", name, err)
	}
	d.nudge()
	d.added(owner, name, err)
}

// added tells the Leader a new worker is ready (or failed to set up), so it
// can offer to start it: the worker's project, or, for a worker made
// outside any project, each project with tickets ready.
func (d *drivers) added(owner, name string, err error) {
	if d.leader == nil {
		return
	}
	var w *workerRec
	for _, x := range d.list(owner) {
		if x.Name == name {
			w = x
		}
	}
	if w == nil {
		return
	}
	var tell string
	if err != nil {
		tell = fmt.Sprintf("The user added worker %d, but it failed to set up: %v. Tell the user; they can remove it and add another.", w.Slot, err)
	} else {
		tell = fmt.Sprintf("The user added worker %d. It is set up and ready, but off: it takes no tickets until it is started.", w.Slot)
		if w.Project == "" {
			tell += " It is not on any project yet."
		}
	}
	var ids []string
	if w.Project != "" {
		ids = []string{w.Project}
	} else if ps, err := d.projects.list(owner); err == nil {
		for _, p := range ps {
			if p.Counts[stReady] > 0 {
				ids = append(ids, p.ID)
			}
		}
	}
	for _, id := range ids {
		go d.leader.event(owner, id, tell)
	}
}

func (d *drivers) install(ctx context.Context, name string) error {
	bin, err := os.ReadFile(d.cfg.BinFile)
	if err != nil && d.cfg.BinFile != "" {
		return fmt.Errorf("the worker program: %w", err)
	}
	if err := d.api.create(ctx, name); err != nil {
		return err
	}
	if err := d.api.upload(ctx, name, wBin, bin, "0755"); err != nil {
		return err
	}
	env := map[string]string{"WORK_DIR": wDir, "REPO_URL": d.cfg.RepoURL, "MODEL": d.cfg.Model, "ANTHROPIC_BASE": d.cfg.Anthropic}
	if d.cfg.Effort != "" {
		env["EFFORT"] = d.cfg.Effort
	}
	if d.cfg.TokenFile != "" {
		tok, err := os.ReadFile(d.cfg.TokenFile)
		if err != nil {
			return fmt.Errorf("the GitHub token: %w", err)
		}
		if err := d.api.write(ctx, name, wToken, bytes.TrimSpace(tok), "0600"); err != nil {
			return err
		}
		env["GITHUB_TOKEN_FILE"] = wToken
	}
	// Creating the service starts it; it stays on only while the worker
	// is not off.
	if err := d.api.service(ctx, name, serviceSpec{Name: "worker", Cmd: wBin, Args: []string{}, Dir: wDir, Env: env, Needs: []string{}}); err != nil {
		return err
	}
	return d.api.stop(ctx, name, "worker")
}

// binVersion names the worker program the hub has now (the start of its
// SHA-256), "" when there is none (tests, a missing file).
func (d *drivers) binVersion() string {
	b, err := os.ReadFile(d.cfg.BinFile)
	if err != nil || len(b) == 0 {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:6])
}

// refresh puts the hub's current worker program on a worker made before a
// deploy, so it understands what the hub now sends it (a worker made before
// chat existed rejected every message, and the page waited forever). It
// runs only between tickets: a worker on one keeps its program until done.
// The upload replaces the file by rename, so a running program is not hurt;
// the service restarts to pick it up, and is left running only when the
// worker is on.
func (d *drivers) refresh(ctx context.Context, owner string, w *workerRec) error {
	cur := d.binVersion()
	if cur == "" || w.Bin == cur || w.Ticket != "" || w.State != wReady {
		return nil
	}
	bin, err := os.ReadFile(d.cfg.BinFile)
	if err != nil {
		return err
	}
	if err := d.api.upload(ctx, w.Name, wBin, bin, "0755"); err != nil {
		return fmt.Errorf("update the worker program: %w", err)
	}
	d.api.stop(ctx, w.Name, "worker")
	if w.Mode != modeOff {
		if err := d.api.start(ctx, w.Name, "worker"); err != nil {
			return err
		}
	}
	w.Bin = cur
	_, err = d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		for _, x := range ws {
			if x.Name == w.Name {
				x.Bin = cur
			}
		}
		return ws, nil
	})
	log.Printf("workers: %s: updated to program %s", w.Name, cur)
	return err
}

// remove destroys the worker's Sprite. Its tickets become unassigned, and
// the one it was on goes back to ready.
func (d *drivers) remove(owner, name string) error {
	_, err := d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		for i, w := range ws {
			if w.Name == name {
				return append(ws[:i:i], ws[i+1:]...), nil
			}
		}
		return ws, errNoWorker
	})
	if err != nil {
		return err
	}
	// Its tickets are nobody's now; the one it was on goes back to ready.
	if ps, err := d.projects.list(owner); err == nil {
		for _, ps := range ps {
			d.projects.update(owner, ps.ID, func(p *project) error {
				for _, t := range p.Tickets {
					if t.Assignee != name || t.Status == stDone {
						continue
					}
					t.Assignee = ""
					if t.Status == stInProgress {
						t.Status = stReady
						t.log("error", "Its worker was removed; back to ready, unassigned.")
					}
				}
				return nil
			})
		}
	}
	d.logMu.Lock()
	os.Remove(d.logPath(owner, name))
	d.logMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return d.api.destroy(ctx, name)
}

var errNoWorker = errors.New("no such worker")

// has is true while owner has a worker called name.
func (d *drivers) has(owner, name string) bool {
	for _, w := range d.list(owner) {
		if w.Name == name {
			return true
		}
	}
	return false
}

// setMode turns a worker on (single or continuous) for its project, or off.
// projectID, when given, must be the worker's own: workers do not move.
// setPick changes a worker's model or effort (nil leaves one as it is).
func (d *drivers) setPick(owner, name string, model, effort *string) (*workerRec, error) {
	var w *workerRec
	_, err := d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		for _, x := range ws {
			if x.Name == name {
				w = x
			}
		}
		if w == nil {
			return ws, errNoWorker
		}
		p := w.modelPick
		if model != nil {
			p.Model = *model
		}
		if effort != nil {
			p.Effort = *effort
		}
		if err := p.check(); err != nil {
			return ws, err
		}
		w.modelPick = p
		return ws, nil
	})
	return w, err
}

func (d *drivers) setMode(owner, name, mode, projectID string) (*workerRec, error) {
	if mode != modeOff && mode != modeSingle && mode != modeContinuous {
		return nil, errors.New("mode is off, single or continuous")
	}
	var w *workerRec
	_, err := d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		for _, x := range ws {
			if x.Name == name {
				w = x
			}
		}
		if w == nil {
			return ws, errNoWorker
		}
		if w.State != wReady {
			return ws, errors.New("the worker is " + w.State)
		}
		if projectID != "" && projectID != w.Project {
			return ws, fmt.Errorf("worker %d belongs to another project", w.Slot)
		}
		if mode != modeOff {
			if _, err := d.projects.get(owner, w.Project); err != nil {
				return ws, err
			}
		}
		w.Mode = mode
		return ws, nil
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if mode == modeOff && w.Chat == "" {
		err = d.api.stop(ctx, name, "worker")
	} else if mode == modeOff {
		// Left on to answer the chat; follow stops it after the reply.
	} else {
		err = d.api.start(ctx, name, "worker")
	}
	d.nudge()
	return w, err
}

// run is the dispatcher: every poll it reads each busy worker's outbox and
// gives each idle worker that is on its next ticket.
func (d *drivers) run(ctx context.Context) {
	t := time.NewTicker(d.poll)
	defer t.Stop()
	// The hub's own Sprite pauses when no page is open, and a paused
	// dispatcher reads no outbox and hands out no next ticket: while any
	// worker is busy, hold it awake (worker.Hold says why).
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	for {
		names, _ := filepath.Glob(filepath.Join(d.dir, "*.json"))
		busy := false
		for _, n := range names {
			owner := strings.TrimSuffix(filepath.Base(n), ".json")
			if validID.MatchString(owner) {
				d.tick(ctx, owner)
				for _, w := range d.list(owner) {
					busy = busy || w.Ticket != "" || w.Chat != ""
				}
			}
		}
		switch {
		case busy && release == nil:
			hold, cancel := context.WithCancel(ctx)
			worker.Hold(hold, "hub-workers", nil)
			release = cancel
		case !busy && release != nil:
			release()
			release = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-d.kick:
		}
	}
}

func (d *drivers) tick(ctx context.Context, owner string) {
	for _, w := range d.list(owner) {
		// Only a worker with something in hand: reading an idle worker's
		// outbox wakes a cold Sprite (measured 2026-11-25: opening the page
		// woke the hub, whose read woke the worker), and with ten workers
		// that is ten Sprites billed for nothing. Whatever an idle one wrote
		// (a "worker started" line) is read on its next ticket or message,
		// from the saved offset. A stop is covered: it waits on the ticket
		// or chat it stops.
		if w.State != wReady || (w.Ticket == "" && w.Chat == "") {
			continue
		}
		if err := d.follow(ctx, owner, w); err != nil {
			log.Printf("workers: %s: %v", w.Name, err)
		}
	}
	for _, w := range d.list(owner) {
		if w.State == wReady && w.Mode != modeOff && w.Ticket == "" {
			if err := d.assign(ctx, owner, w); err != nil {
				log.Printf("workers: %s: %v", w.Name, err)
			}
		}
	}
}

// follow reads the outbox from the stored offset and applies each whole
// line. The offset is saved after, so a hub restart reads on from there.
func (d *drivers) follow(ctx context.Context, owner string, w *workerRec) error {
	b, err := d.api.read(ctx, w.Name, wOutbox, w.Offset)
	if err != nil || len(b) == 0 {
		return err
	}
	end := bytes.LastIndexByte(b, '\n')
	if end < 0 {
		return nil // half a line: wait for the rest
	}
	for _, line := range bytes.Split(b[:end], []byte("\n")) {
		var e worker.Event
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		// An error about no ticket or chat (a message the worker could not
		// read) while a chat waits is that chat's answer: without this the
		// page would wait for a reply that never comes.
		if e.Ticket == "" && e.Chat == "" && e.Kind == "error" && w.Chat != "" {
			e.Chat = w.Chat
		}
		if e.Ticket == "" && e.Chat == "" {
			continue
		}
		d.apply(owner, w, e)
	}
	chat := w.Chat
	stop := false
	_, err = d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		for _, x := range ws {
			if x.Name == w.Name {
				x.Offset += int64(end + 1)
				x.Ticket, x.Mode, x.Tokens, x.Stopped = w.Ticket, w.Mode, w.Tokens, w.Stopped
				// A chat sent while this tick ran is still waiting.
				if chat == "" && x.Chat == w.answered {
					x.Chat = ""
				}
				stop = x.Mode == modeOff && x.Ticket == "" && x.Chat == ""
			}
		}
		return ws, nil
	})
	if stop {
		d.api.stop(ctx, w.Name, "worker")
	}
	return err
}

// apply records one event on its ticket. A finished or failed ticket goes
// to the Leader; a question becomes a decision for the user.
func (d *drivers) apply(owner string, w *workerRec, e worker.Event) {
	// Usage is a running count, not something that happened: kept on the
	// worker, not logged (one per model round would crowd out the log).
	if e.Kind == "usage" {
		w.Tokens = e.Tokens
		return
	}
	l := wlogLine{At: e.At, Kind: e.Kind, Project: w.Project, Ticket: e.Ticket, Chat: e.Chat, Text: e.Text, Commit: e.Commit, Failed: e.Failed}
	switch e.Kind {
	case "question", "done", "replied", "error", "stopped":
		l.Tokens, w.Tokens = w.Tokens, 0
		// The worker reports output tokens only, so that is all Usage shows.
		if l.Tokens > 0 {
			d.usage.add(owner, "worker", orDefault(w.Model, d.cfg.Model), tokenCount{Out: l.Tokens})
		}
	}
	d.note(owner, w.Name, l)
	if e.Chat != "" {
		// A chat is between the user and the worker: no ticket to update.
		if (e.Kind == "replied" || e.Kind == "error" || e.Kind == "stopped") && e.Chat == w.Chat {
			w.Chat, w.answered = "", e.Chat
		}
		return
	}
	var tell string
	d.projects.update(owner, w.Project, func(p *project) error {
		t := p.ticket(e.Ticket)
		if t == nil {
			return errors.New("gone")
		}
		switch e.Kind {
		case "started", "text", "tool":
			t.log(e.Kind, e.Text)
		case "question":
			t.log("question", e.Text)
			dc := p.addDecision(t.ID, e.Text, "worker", e.Options)
			t.Status, t.Decision = stBlocked, dc.ID
		case "done":
			t.log("done", e.Text)
			t.Status, t.Summary, t.Commit, t.Notes = stReview, e.Text, e.Commit, ""
			if w.Ticket == t.ID {
				w.Ticket = ""
			}
			tell = fmt.Sprintf("%s %q is finished, by worker %d, and waits for your review.\nSummary: %s\nCommit: %s",
				t.ID, t.Title, w.Slot, e.Text, d.commitLink(e.Commit))
		case "stopped":
			// The user stopped it: blocked, and the worker turned off so it
			// does not take the next ticket straight away.
			t.log("stopped", "Stopped by the user.")
			t.Status = stBlocked
			if w.Ticket == t.ID {
				w.Ticket = ""
			}
			w.Mode, w.Stopped = modeOff, t.ID
			tell = fmt.Sprintf("The user stopped %s %q on worker %d. It is blocked and the worker is off; wait for the user to say what to do with it. The worker kept its work: setting the ticket ready, or the user talking to the worker, carries on from where it stopped.", t.ID, t.Title, w.Slot)
		case "error":
			t.log("error", e.Text)
			t.Status = stBlocked
			if w.Ticket == t.ID {
				w.Ticket = ""
			}
			tell = fmt.Sprintf("%s %q failed on worker %d: %s\nDecide what to do: change it and set it ready again, or ask the user.", t.ID, t.Title, w.Slot, e.Text)
		}
		return nil
	})
	if (e.Kind == "done" || e.Kind == "error") && w.Ticket == "" && w.Mode == modeSingle {
		w.Mode = modeOff
	}
	if tell != "" && d.leader != nil {
		go d.leader.event(owner, w.Project, tell)
	}
}

func (d *drivers) commitLink(c string) string {
	if c == "" {
		return "(no changes)"
	}
	if d.cfg.RepoWeb != "" {
		return d.cfg.RepoWeb + "/commit/" + c
	}
	return c
}

// assign gives an idle worker the next ready ticket in its project that is
// assigned to it. An unassigned ticket waits: the user (on the board) or
// the Leader (assign_ticket) chooses who does it.
func (d *drivers) assign(ctx context.Context, owner string, w *workerRec) error {
	var msg *worker.Message
	_, err := d.projects.update(owner, w.Project, func(p *project) error {
		var pick *ticket
		for _, t := range p.Tickets {
			if t.Status != stReady {
				continue
			}
			if t.Assignee == w.Name {
				pick = t
				break
			}
		}
		if pick == nil {
			return errNothing
		}
		pick.Status, pick.Assignee = stInProgress, w.Name
		pick.log("started", fmt.Sprintf("Given to worker %d.", w.Slot))
		msg = &worker.Message{Kind: "ticket", Ticket: pick.ID, Folder: p.Slug, Project: p.Name, Title: pick.Title, Body: pick.Body, Notes: pick.Notes, Brief: p.Brief}
		return nil
	})
	if errors.Is(err, errNothing) || errors.Is(err, errNoProject) {
		return nil
	}
	if err != nil {
		return err
	}
	// The program update waits for a ticket to give: done before checking
	// for one, every idle worker was woken after each deploy.
	err = d.refresh(ctx, owner, w)
	if err == nil {
		err = d.send(ctx, owner, w.Name, *msg)
	}
	if err != nil {
		// Not delivered: put it back for the next tick.
		d.projects.update(owner, w.Project, func(p *project) error {
			if t := p.ticket(msg.Ticket); t != nil {
				t.Status = stReady
			}
			return nil
		})
		return err
	}
	text := msg.Body
	if msg.Notes != "" {
		text += "\n\nSent back after review: " + msg.Notes
	}
	d.note(owner, w.Name, wlogLine{Kind: "ticket", Project: w.Project, Ticket: msg.Ticket, Title: msg.Title, Text: text})
	_, err = d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		for _, x := range ws {
			if x.Name == w.Name {
				x.Ticket, x.Stopped = msg.Ticket, ""
			}
		}
		return ws, nil
	})
	return err
}

var errNothing = errors.New("nothing to do")

// send writes one inbox file. Names sort by time, so the worker handles
// them in the order they were sent.
func (d *drivers) send(ctx context.Context, owner, name string, m worker.Message) error {
	// The owner's prompt from Settings rides on every message, so an edit
	// reaches the worker's next model call with no restart.
	if p := d.settings.get(owner).Prompts; m.Kind == "chat" {
		m.System = p.WorkerChat
	} else {
		m.System = p.Ticket
	}
	// So do the worker's model and effort; empty is its MODEL and EFFORT.
	for _, x := range d.list(owner) {
		if x.Name == name {
			m.Model, m.Effort = x.Model, x.Effort
		}
	}
	b, _ := json.Marshal(m)
	id := m.Ticket
	if m.Chat != "" {
		id = m.Chat
	}
	f := fmt.Sprintf("%s/inbox/%d-%s.json", wDir, time.Now().UnixNano(), id)
	return d.api.write(ctx, name, f, b, "0600")
}

// answer sends a resolved decision's answer to the worker holding the
// ticket, and the ticket back to in progress. Called by the Leader.
func (d *drivers) answer(owner, projectID, ticketID, text string) error {
	var holder string
	_, err := d.projects.update(owner, projectID, func(p *project) error {
		t := p.ticket(ticketID)
		if t == nil {
			return fmt.Errorf("no ticket %s", ticketID)
		}
		holder = t.Assignee
		if t.Status == stBlocked && holder != "" {
			t.Status, t.Decision = stInProgress, ""
			t.log("text", "Answer sent to the worker: "+text)
		}
		return nil
	})
	if err != nil || holder == "" {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := d.send(ctx, owner, holder, worker.Message{Kind: "answer", Ticket: ticketID, Answer: text}); err != nil {
		return err
	}
	d.note(owner, holder, wlogLine{Kind: "answer", Project: projectID, Ticket: ticketID, Text: text})
	return nil
}

// chat sends the user's message to a worker (ADR 0010, worker pages). An
// off worker's service is started for it and stopped by follow once the
// reply is in; a busy one answers after its ticket, since it works one
// inbox file at a time. It returns the chat's id, which the reply's events
// carry.
// resume sends what the user said to the ticket they stopped on this
// worker, when there is one and it is still blocked on this worker: the
// worker carries on that ticket's own conversation with it, so "continue"
// means what it says. It reports false when there is none, for a chat.
// lastStopped is the ticket the worker's log says it was last stopped on,
// when the record does not (a stop from before Stopped was kept, or a
// record written by an older hub): the last ticket line is a stop. The
// board check in resume still decides whether it can be carried on.
func (d *drivers) lastStopped(owner, name string) string {
	l := d.history(owner, name)
	for i := len(l) - 1; i >= 0; i-- {
		if l[i].Ticket != "" {
			if l[i].Kind == "stopped" {
				return l[i].Ticket
			}
			return ""
		}
	}
	return ""
}

func (d *drivers) resume(owner, name, text string) (bool, error) {
	var w workerRec
	for _, x := range d.list(owner) {
		if x.Name == name {
			w = *x
		}
	}
	if w.Stopped == "" {
		w.Stopped = d.lastStopped(owner, name)
	}
	if w.Stopped == "" || w.Ticket != "" || w.Chat != "" || w.State != wReady {
		return false, nil
	}
	var m worker.Message
	_, err := d.projects.update(owner, w.Project, func(p *project) error {
		t := p.ticket(w.Stopped)
		if t == nil || t.Status != stBlocked || t.Assignee != name {
			return errNothing
		}
		t.Status, t.Decision = stInProgress, ""
		t.log("started", "The user carried it on from the worker's page: "+clip(text, 300))
		m = worker.Message{Kind: "resume", Ticket: t.ID, Text: clip(text, 8000), Folder: p.Slug, Project: p.Name, Title: t.Title, Body: t.Body, Notes: t.Notes, Brief: p.Brief}
		return nil
	})
	if errors.Is(err, errNothing) || errors.Is(err, errNoProject) {
		d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
			for _, x := range ws {
				if x.Name == name && x.Stopped == w.Stopped {
					x.Stopped = ""
				}
			}
			return ws, nil
		})
		return false, nil
	}
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err = d.refresh(ctx, owner, &w)
	if err == nil {
		err = d.send(ctx, owner, name, m)
	}
	if err == nil {
		err = d.api.start(ctx, name, "worker")
	}
	if err != nil {
		d.projects.update(owner, w.Project, func(p *project) error {
			if t := p.ticket(m.Ticket); t != nil && t.Status == stInProgress {
				t.Status = stBlocked
			}
			return nil
		})
		return false, err
	}
	d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		for _, x := range ws {
			if x.Name == name {
				x.Ticket, x.Stopped = m.Ticket, ""
			}
		}
		return ws, nil
	})
	d.note(owner, name, wlogLine{Kind: "say", Project: w.Project, Ticket: m.Ticket, Text: text})
	if d.leader != nil {
		go d.leader.event(owner, w.Project, fmt.Sprintf("The user carried on %s %q on worker %d from the worker's page; it is in progress again.", m.Ticket, m.Title, w.Slot))
	}
	d.nudge()
	return true, nil
}

// briefChanged tells each worker on the project that its description
// changed, as a line on the worker's page. The worker itself gets the new
// description with its next ticket or message (worker.Message.Brief); no
// answer is asked for, so none is waited on.
func (d *drivers) briefChanged(owner, project, brief string) {
	for _, w := range d.list(owner) {
		if w.Project == project {
			d.note(owner, w.Name, wlogLine{Kind: "brief", Project: project, Text: brief})
		}
	}
}

// wChatState is the worker's saved chat (worker.chatState); emptying it
// is how the worker forgets the conversation.
const wChatState = wDir + "/state/chat.json"

// clear is /clear: the worker forgets its chat, and its page starts empty.
// Its log keeps the old lines behind a "clear" line (history shows only
// what follows the last one). Refused while it answers a message, which
// would write the old conversation back when it finished.
// stopWait is how long a stop may go unanswered before the worker is
// taken as hung and its program restarted.
var stopWait = 45 * time.Second

// stopRun stops what a worker is doing (the ticket it holds, else the
// message it is answering), from the Stop button on its page. The worker
// watches for the stop file and cancels the run, which ends as "stopped"
// (apply). A worker that does not answer within stopWait is hung: its
// program is restarted, and on start it finds the stop file still there and
// ends that message as stopped without running it.
func (d *drivers) stopRun(owner, name string) error {
	var w *workerRec
	for _, x := range d.list(owner) {
		if x.Name == name {
			w = x
		}
	}
	if w == nil {
		return errNoWorker
	}
	id := w.Ticket
	if id == "" {
		id = w.Chat
	}
	if id == "" {
		return errors.New("it is not working on anything")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := d.api.write(ctx, name, wDir+"/inbox/stop", []byte(id), "0600"); err != nil {
		return err
	}
	d.note(owner, name, wlogLine{Kind: "stopping", Project: w.Project, Ticket: w.Ticket, Chat: w.Chat, Text: id})
	go func() {
		time.Sleep(stopWait)
		for _, x := range d.list(owner) {
			if x.Name == name && (x.Ticket == id || x.Chat == id) {
				log.Printf("workers: %s: no answer to a stop; restarting its program", name)
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				d.api.stop(ctx, name, "worker")
				// The restart is the moment to bring an old program up to
				// date (refresh waits for a worker with no ticket), and a
				// program from before Stop would ignore the stop file and
				// run the ticket again.
				if cur := d.binVersion(); cur != "" && x.Bin != cur {
					if bin, err := os.ReadFile(d.cfg.BinFile); err == nil && d.api.upload(ctx, name, wBin, bin, "0755") == nil {
						d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
							for _, y := range ws {
								if y.Name == name {
									y.Bin = cur
								}
							}
							return ws, nil
						})
					}
				}
				d.api.start(ctx, name, "worker")
			}
		}
	}()
	d.nudge()
	return nil
}

func (d *drivers) clear(owner, name string) error {
	var w *workerRec
	for _, x := range d.list(owner) {
		if x.Name == name {
			w = x
		}
	}
	if w == nil {
		return errNoWorker
	}
	if w.Chat != "" {
		return errors.New("it is answering a message; clear it when it is done")
	}
	if w.State == wReady {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := d.api.write(ctx, name, wChatState, []byte(`{"turns":[]}`), "0600"); err != nil {
			return fmt.Errorf("clear the worker's chat: %w", err)
		}
	}
	// A cleared page starts a new conversation: what is said next is a
	// chat, not the stopped ticket's resume.
	d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		for _, x := range ws {
			if x.Name == name {
				x.Stopped = ""
			}
		}
		return ws, nil
	})
	d.note(owner, name, wlogLine{Kind: "clear"})
	return nil
}

func (d *drivers) chat(owner, name, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errors.New("say something")
	}
	if ok, err := d.resume(owner, name, text); ok || err != nil {
		return "", err
	}
	id := fmt.Sprintf("c-%d", time.Now().UnixNano())
	var w workerRec
	_, err := d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
		for _, x := range ws {
			if x.Name == name {
				if x.State != wReady {
					return ws, errors.New("the worker is " + x.State)
				}
				x.Chat = id
				w = *x
				return ws, nil
			}
		}
		return ws, errNoWorker
	})
	if err != nil {
		return "", err
	}
	m := worker.Message{Kind: "chat", Chat: id, Text: clip(text, 8000)}
	if p, err := d.projects.get(owner, w.Project); err == nil && w.Project != "" {
		m.Project, m.Folder, m.Brief = p.Name, p.Slug, p.Brief
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err = d.refresh(ctx, owner, &w)
	if err == nil {
		err = d.send(ctx, owner, name, m)
	}
	if err == nil && w.Mode == modeOff {
		err = d.api.start(ctx, name, "worker")
	}
	if err != nil {
		d.edit(owner, func(ws []*workerRec) ([]*workerRec, error) {
			for _, x := range ws {
				if x.Name == name && x.Chat == id {
					x.Chat = ""
				}
			}
			return ws, nil
		})
		return "", err
	}
	d.note(owner, name, wlogLine{Kind: "say", Project: w.Project, Chat: id, Text: text})
	d.nudge()
	return id, nil
}
