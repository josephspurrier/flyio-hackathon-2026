package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// newDrivers sets up the worker driver: Sprites for real with a Sprites
// token, folders and goroutines with FAKE=1, and none otherwise (the board
// still works; the page says workers are not set up).
func newDrivers(cfg config, projects *projectStore, l leader) *drivers {
	d := &drivers{dir: filepath.Join(cfg.DataDir, "workers"), projects: projects, leader: l,
		kick: make(chan struct{}, 1), poll: 2 * time.Second}
	switch {
	case cfg.Fake:
		repo, err := fakeRepo(filepath.Join(cfg.DataDir, "fake-repo.git"))
		if err != nil {
			log.Printf("workers: no fake repo, so no workers: %v", err)
			return nil
		}
		d.api = newLocalSprites(filepath.Join(cfg.DataDir, "fake-sprites"))
		d.cfg = workerConfig{RepoURL: repo, Model: "fake"}
		d.poll = 500 * time.Millisecond
	case cfg.SpritesTokenFile != "":
		api, err := newSpritesHTTP(cfg.SpritesTokenFile)
		if err != nil {
			log.Printf("workers: off: %v", err)
			return nil
		}
		d.api = api
		d.cfg = workerConfig{BinFile: cfg.WorkerBin, TokenFile: cfg.GithubTokenFile,
			RepoURL: "https://github.com/" + cfg.WorkerRepo + ".git", RepoWeb: "https://github.com/" + cfg.WorkerRepo,
			Model: cfg.WorkerModel, Effort: cfg.WorkerEffort, Anthropic: cfg.AnthropicBase}
	default:
		return nil
	}
	return d
}

// fakeRepo makes a local bare repository with one commit on main, standing
// in for the GitHub repo with FAKE=1.
func fakeRepo(bare string) (string, error) {
	abs, _ := filepath.Abs(bare)
	if _, err := os.Stat(filepath.Join(abs, "HEAD")); err == nil {
		return abs, nil
	}
	seed, err := os.MkdirTemp("", "seed")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(seed)
	steps := [][]string{
		{"init", "-q", "--bare", "-b", "main", abs},
		{"-C", seed, "init", "-q", "-b", "main"},
		{"-C", seed, "commit", "-q", "--allow-empty", "-m", "Start"},
		{"-C", seed, "push", "-q", abs, "main"},
	}
	for _, s := range steps {
		cmd := exec.Command("git", append([]string{"-c", "user.name=fake", "-c", "user.email=fake@fake"}, s...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("git %v: %v: %s", s, err, out)
		}
	}
	return abs, nil
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(v)
}

func httpErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNoProject), errors.Is(err, errNoWorker):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, errTooMany):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
}

func (a *app) listProjects(w http.ResponseWriter, r *http.Request, user string) {
	l, err := a.projects.list(userHash(user))
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, l)
}

func (a *app) createProject(w http.ResponseWriter, r *http.Request, user string) {
	var in struct{ Name, Brief string }
	if err := readJSON(r, &in); err != nil {
		httpErr(w, err)
		return
	}
	p, err := a.projects.create(userHash(user), in.Name, in.Brief)
	if err != nil {
		httpErr(w, err)
		return
	}
	writeJSON(w, a.view(user, p))
}

// projectView is a project with the user's workers, for the board.
type projectView struct {
	*project
	Workers   []*workerRec `json:"workers"`
	WorkersOn bool         `json:"workers_on"` // can workers be added at all
	Repo      string       `json:"repo,omitempty"`
}

func (a *app) view(user string, p *project) projectView {
	v := projectView{project: p, Workers: []*workerRec{}}
	if a.workers != nil {
		v.WorkersOn, v.Workers, v.Repo = true, a.workers.list(userHash(user)), a.workers.cfg.RepoWeb
	}
	return v
}

func (a *app) getProject(w http.ResponseWriter, r *http.Request, user string) {
	p, err := a.projects.get(userHash(user), r.PathValue("id"))
	if err != nil {
		httpErr(w, err)
		return
	}
	writeJSON(w, a.view(user, p))
}

// editProject renames the project or changes its description, each only
// when sent. The Leader is told with an event post (it sees both on its
// board from now on, and replies only when next spoken to) and, for the
// description, each worker on the project with a line on its page; its
// next ticket or message carries it. The project's folder in the repo
// (Slug) keeps its first name, so a rename moves no code.
func (a *app) editProject(w http.ResponseWriter, r *http.Request, user string) {
	var in struct{ Name, Brief, Model, Effort *string }
	if err := readJSON(r, &in); err != nil {
		httpErr(w, err)
		return
	}
	if in.Model != nil || in.Effort != nil {
		if err := (modelPick{deref(in.Model), deref(in.Effort)}).check(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	var name, brief string
	if in.Name != nil {
		if name = clip(strings.TrimSpace(*in.Name), 80); name == "" {
			http.Error(w, "a project needs a name", http.StatusBadRequest)
			return
		}
	}
	if in.Brief != nil {
		brief = clip(strings.TrimSpace(*in.Brief), 4000)
	}
	changed := false
	p, err := a.projects.update(userHash(user), r.PathValue("id"), func(p *project) error {
		now := time.Now().UTC()
		if in.Model != nil {
			p.Model = *in.Model
		}
		if in.Effort != nil {
			p.Effort = *in.Effort
		}
		if in.Name != nil && p.Name != name {
			p.Leader = append(p.Leader, post{From: "event", Text: fmt.Sprintf("The user renamed the project from %q to %q.", p.Name, name), At: now})
			p.Name = name
		}
		if in.Brief == nil || p.Brief == brief {
			return nil
		}
		changed = true
		p.Brief = brief
		t := "The user changed the project description. It is now:\n" + brief
		if brief == "" {
			t = "The user removed the project description."
		}
		p.Leader = append(p.Leader, post{From: "event", Text: t, At: now})
		return nil
	})
	if err != nil {
		httpErr(w, err)
		return
	}
	if changed && a.workers != nil {
		a.workers.briefChanged(userHash(user), p.ID, brief)
	}
	writeJSON(w, a.view(user, p))
}

func (a *app) deleteProject(w http.ResponseWriter, r *http.Request, user string) {
	id, owner := r.PathValue("id"), userHash(user)
	if a.workers != nil {
		for _, x := range a.workers.list(owner) {
			if x.Project == id && x.Ticket != "" {
				http.Error(w, "a worker is on "+x.Ticket+" in this project: turn it off first", http.StatusConflict)
				return
			}
		}
	}
	if err := a.projects.delete(owner, id); err != nil {
		httpErr(w, err)
		return
	}
	// Its workers go with it: a worker never moves to another project.
	// Deleting a Sprite takes a few seconds, so the page does not wait.
	if a.workers != nil {
		for _, x := range a.workers.list(owner) {
			if x.Project == id {
				go a.workers.remove(owner, x.Name)
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// leaderChat sends the user's message to the Leader and answers with the
// project once the Leader has replied (several seconds with tools).
func (a *app) leaderChat(w http.ResponseWriter, r *http.Request, user string) {
	var in struct{ Text string }
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
		http.Error(w, "say something", http.StatusBadRequest)
		return
	}
	if !a.spend(w, user) {
		return
	}
	owner, id := userHash(user), r.PathValue("id")
	if _, err := a.projects.get(owner, id); err != nil {
		httpErr(w, err)
		return
	}
	// The turn runs to the end even when the page stops listening (the
	// user pressed stop, or left): its tools change the board, and a turn
	// cut between them would leave half a plan and no reply saved.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Minute)
	defer cancel()
	stream := r.URL.Query().Get("stream") == "1"
	if !stream {
		if err := a.leader.chat(ctx, owner, id, in.Text, nil); err != nil {
			httpErr(w, err)
			return
		}
		a.getProject(w, r, user)
		return
	}

	// ?stream=1: the reply as NDJSON, the same events as a conversation's
	// turn (delta, audio unless ?speak=0, error) plus action {text} for
	// each tool the Leader ran, then project {project} with the board as
	// saved and done {timings}.
	start := time.Now()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	send := func(e event) {
		enc.Encode(e)
		if flusher != nil {
			flusher.Flush()
		}
	}
	timings := map[string]int{}
	mark := func(k string) { timings[k] = int(time.Since(start).Milliseconds()) }
	deltas := make(chan piece)
	done := make(chan error, 1)
	go func() {
		done <- a.leader.chat(ctx, owner, id, in.Text, deltas)
		close(deltas)
	}()
	a.pump(r.Context(), user, a.choice(r, user), r.URL.Query().Get("speak") != "0", deltas, send, mark)
	if err := <-done; err != nil {
		send(event{Type: "error", Text: "The Leader couldn't answer: " + err.Error()})
	}
	if p, err := a.projects.get(owner, id); err == nil {
		v := a.view(user, p)
		send(event{Type: "project", Project: &v})
	}
	timings["total"] = int(time.Since(start).Milliseconds())
	send(event{Type: "done", Timings: timings})
}

// answerDecision posts the user's reply in a decision's thread and hands
// it to the Leader, which resolves it or asks a follow-up.
func (a *app) answerDecision(w http.ResponseWriter, r *http.Request, user string) {
	var in struct{ Text string }
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
		http.Error(w, "write an answer", http.StatusBadRequest)
		return
	}
	owner, id, did := userHash(user), r.PathValue("id"), r.PathValue("did")
	var tell string
	p, err := a.projects.update(owner, id, func(p *project) error {
		d := p.decision(did)
		if d == nil {
			return errNoProject
		}
		if d.Status == dResolved {
			return errors.New(d.ID + " is already resolved")
		}
		now := time.Now().UTC()
		d.Thread = append(d.Thread, post{From: "user", Text: clip(in.Text, 4000), At: now})
		d.Status, d.Updated = dReview, now
		var b strings.Builder
		fmt.Fprintf(&b, "The user answered %s.", d.ID)
		if d.Ticket != "" {
			fmt.Fprintf(&b, " It is about %s.", d.Ticket)
		}
		b.WriteString(" The thread:\n")
		for _, x := range d.Thread {
			fmt.Fprintf(&b, "%s: %s\n", x.From, x.Text)
		}
		tell = strings.TrimSpace(b.String())
		return nil
	})
	if err != nil {
		httpErr(w, err)
		return
	}
	go a.leader.event(owner, id, tell)
	writeJSON(w, a.view(user, p))
}

// moveTicket is the board's manual override: the user moves a ticket that
// no worker is on, or assigns it to a worker (a worker's name, "" for
// nobody). A worker takes only ready tickets assigned to it.
func (a *app) moveTicket(w http.ResponseWriter, r *http.Request, user string) {
	var in struct {
		Status        string
		Assignee      *string
		Before, After string // where it goes in the priority order
	}
	if err := readJSON(r, &in); err != nil {
		httpErr(w, err)
		return
	}
	owner := userHash(user)
	slot := 0
	if in.Assignee != nil && *in.Assignee != "" {
		if a.workers == nil {
			http.Error(w, "workers are not set up on this server", http.StatusServiceUnavailable)
			return
		}
		for _, x := range a.workers.list(owner) {
			if x.Name == *in.Assignee {
				slot = x.Slot
			}
		}
		if slot == 0 {
			httpErr(w, errNoWorker)
			return
		}
	}
	p, err := a.projects.update(owner, r.PathValue("id"), func(p *project) error {
		t := p.ticket(r.PathValue("tid"))
		if t == nil {
			return errNoProject
		}
		if in.Status != "" && in.Status != t.Status {
			if t.Status == stInProgress || in.Status == stInProgress || in.Status == stReview || !validStatus(in.Status) {
				return errors.New("a ticket a worker is on cannot be moved, and none can be moved to in progress or review")
			}
			t.Status = in.Status
			t.log("text", "Moved to "+in.Status+" by the user.")
		}
		if in.Assignee != nil && *in.Assignee != t.Assignee {
			if t.Status == stInProgress || t.Status == stReview || (t.Status == stBlocked && t.Decision != "") {
				return errors.New(t.ID + " is with its worker; it can be reassigned once it is back in ready")
			}
			t.Assignee = *in.Assignee
			if slot > 0 {
				t.log("text", fmt.Sprintf("Assigned to worker %d by the user.", slot))
			} else {
				t.log("text", "Unassigned by the user.")
			}
		}
		if in.Before != "" || in.After != "" {
			if err := p.place(t.ID, in.Before, in.After); err != nil {
				return err
			}
		}
		t.Updated = time.Now().UTC()
		return nil
	})
	if err != nil {
		httpErr(w, err)
		return
	}
	if a.workers != nil {
		a.workers.nudge()
	}
	writeJSON(w, a.view(user, p))
}

func (a *app) needWorkers(w http.ResponseWriter) bool {
	if a.workers == nil {
		http.Error(w, "workers are not set up on this server (SPRITES_TOKEN_FILE)", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (a *app) listWorkers(w http.ResponseWriter, r *http.Request, user string) {
	if !a.needWorkers(w) {
		return
	}
	writeJSON(w, a.workers.list(userHash(user)))
}

func (a *app) addWorker(w http.ResponseWriter, r *http.Request, user string) {
	if !a.needWorkers(w) {
		return
	}
	var in struct{ Project string }
	readJSON(r, &in) // no project is refused: a worker is added from one
	x, err := a.workers.add(userHash(user), in.Project)
	if err != nil {
		httpErr(w, err)
		return
	}
	writeJSON(w, x)
}

func (a *app) removeWorker(w http.ResponseWriter, r *http.Request, user string) {
	if !a.needWorkers(w) {
		return
	}
	if err := a.workers.remove(userHash(user), r.PathValue("name")); err != nil {
		httpErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) getWorker(w http.ResponseWriter, r *http.Request, user string) {
	if !a.needWorkers(w) {
		return
	}
	p, err := a.workers.page(userHash(user), r.PathValue("name"))
	if err != nil {
		httpErr(w, err)
		return
	}
	writeJSON(w, p)
}

// chatWorker sends the user's message to a worker and answers at once with
// the chat's id: the reply comes through the outbox, in seconds or after
// the ticket the worker is on, and the page polls GET /api/workers/{name}.
// clearLeader is /clear on a project: a new Leader session. The old posts
// are kept (a later page may show past sessions); a "clear" post marks
// where the new one starts, and neither the Leader nor the page reads
// past it.
func (a *app) clearLeader(w http.ResponseWriter, r *http.Request, user string) {
	p, err := a.projects.update(userHash(user), r.PathValue("id"), func(p *project) error {
		if n := len(p.Leader); n > 0 && p.Leader[n-1].From != "clear" {
			p.Leader = append(p.Leader, post{From: "clear", At: time.Now().UTC()})
		}
		return nil
	})
	if err != nil {
		httpErr(w, err)
		return
	}
	writeJSON(w, a.view(user, p))
}

// clearWorker is /clear on a worker's page: its chat starts over.
func (a *app) clearWorker(w http.ResponseWriter, r *http.Request, user string) {
	if !a.needWorkers(w) {
		return
	}
	if err := a.workers.clear(userHash(user), r.PathValue("name")); err != nil {
		httpErr(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *app) stopWorker(w http.ResponseWriter, r *http.Request, user string) {
	if !a.needWorkers(w) {
		return
	}
	if err := a.workers.stopRun(userHash(user), r.PathValue("name")); err != nil {
		httpErr(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *app) chatWorker(w http.ResponseWriter, r *http.Request, user string) {
	if !a.needWorkers(w) {
		return
	}
	var in struct{ Text string }
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
		http.Error(w, "say something", http.StatusBadRequest)
		return
	}
	if !a.spend(w, user) {
		return
	}
	id, err := a.workers.chat(userHash(user), r.PathValue("name"), in.Text)
	if err != nil {
		httpErr(w, err)
		return
	}
	writeJSON(w, map[string]string{"chat": id})
}

func (a *app) setWorker(w http.ResponseWriter, r *http.Request, user string) {
	if !a.needWorkers(w) {
		return
	}
	var in struct {
		Mode, Project string
		Model, Effort *string
	}
	if err := readJSON(r, &in); err != nil {
		httpErr(w, err)
		return
	}
	// A model or effort alone changes only that; the next message to the
	// worker carries it.
	if in.Mode == "" && (in.Model != nil || in.Effort != nil) {
		x, err := a.workers.setPick(userHash(user), r.PathValue("name"), in.Model, in.Effort)
		if err != nil {
			httpErr(w, err)
			return
		}
		writeJSON(w, x)
		return
	}
	x, err := a.workers.setMode(userHash(user), r.PathValue("name"), in.Mode, in.Project)
	if err != nil {
		httpErr(w, err)
		return
	}
	writeJSON(w, x)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
