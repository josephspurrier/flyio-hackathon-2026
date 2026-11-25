package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Projects hold the work the Leader plans and the workers do (ADR 0010).
// One JSON file per project under data/projects/<user hash>/<id>.json,
// written whole on every change: a project has tens of tickets, and the
// file is the unit the mirror copies to Tigris.

// Ticket statuses, in the order the board shows them.
const (
	stBacklog    = "backlog"     // planned, not ready to start
	stReady      = "ready"       // can be started; waits for its worker
	stInProgress = "in_progress" // a worker has it
	stBlocked    = "blocked"     // waiting on a decision, or failed
	stReview     = "review"      // finished, waiting for the Leader
	stDone       = "done"
)

var statuses = []string{stBacklog, stReady, stInProgress, stBlocked, stReview, stDone}

func validStatus(s string) bool {
	for _, x := range statuses {
		if x == s {
			return true
		}
	}
	return false
}

// Decision statuses. A decision is open while it waits on the user,
// review once the user has answered and the Leader is reading it, and
// resolved when the Leader has closed it.
const (
	dOpen     = "open"
	dReview   = "review"
	dResolved = "resolved"
)

type project struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Slug    string    `json:"slug"` // its folder in the worker repo
	Brief   string    `json:"brief"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	// The Leader's own model and effort; empty is the hub's.
	modelPick

	Tickets   []*ticket   `json:"tickets"`
	Decisions []*decision `json:"decisions"`
	// Leader is the project's persistent conversation with the Leader:
	// what the user typed, what the Leader said, and each event it was
	// shown (a ticket finished, a decision answered).
	Leader []post `json:"leader"`

	NextTicket   int `json:"next_ticket"`
	NextDecision int `json:"next_decision"`
}

type ticket struct {
	ID       string `json:"id"` // T-1, T-2...
	Title    string `json:"title"`
	Body     string `json:"body"`
	Status   string `json:"status"`
	Assignee string `json:"assignee,omitempty"` // a worker's name
	// Notes are the Leader's review notes when it sends work back.
	Notes string `json:"notes,omitempty"`
	// Answer is a resolved decision waiting to be handed to the worker.
	Answer   string    `json:"answer,omitempty"`
	Decision string    `json:"decision,omitempty"` // the open decision blocking it
	Commit   string    `json:"commit,omitempty"`
	Summary  string    `json:"summary,omitempty"`
	Log      []logLine `json:"log,omitempty"`
	Updated  time.Time `json:"updated"`
}

// logLine is one thing a worker did on a ticket, shown under it.
type logLine struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"` // started, text, tool, question, done, error
	Text string    `json:"text"`
}

// maxLog keeps a ticket's file small; the worker's own outbox has all of it.
const maxLog = 200

type decision struct {
	ID       string    `json:"id"` // D-1, D-2...
	Ticket   string    `json:"ticket,omitempty"`
	Question string    `json:"question"`
	Options  []string  `json:"options,omitempty"` // shown as buttons; the user can still write their own answer
	Status   string    `json:"status"`
	Thread   []post    `json:"thread"`
	Updated  time.Time `json:"updated"`
}

// post is one message in a decision thread or the Leader conversation.
// currentSession is the posts since the last /clear.
func currentSession(posts []post) []post {
	for i := len(posts) - 1; i >= 0; i-- {
		if posts[i].From == "clear" {
			return posts[i+1:]
		}
	}
	return posts
}

type post struct {
	From string `json:"from"` // user, leader, worker, event, clear (a /clear: a new session starts after it)
	Text string `json:"text"`
	// Actions are what the Leader's tools did in that reply.
	Actions []string  `json:"actions,omitempty"`
	At      time.Time `json:"at"`
}

// waiting is true when the decision needs the user: the badge counts these.
func (d *decision) waiting() bool { return d.Status == dOpen }

func (p *project) ticket(id string) *ticket {
	for _, t := range p.Tickets {
		if strings.EqualFold(t.ID, id) {
			return t
		}
	}
	return nil
}

func (p *project) decision(id string) *decision {
	for _, d := range p.Decisions {
		if strings.EqualFold(d.ID, id) {
			return d
		}
	}
	return nil
}

func (p *project) waiting() int {
	n := 0
	for _, d := range p.Decisions {
		if d.waiting() {
			n++
		}
	}
	return n
}

func (p *project) addTicket(title, body, status string) *ticket {
	if !validStatus(status) {
		status = stBacklog
	}
	p.NextTicket++
	t := &ticket{ID: fmt.Sprintf("T-%d", p.NextTicket), Title: clip(title, 120), Body: clip(body, 4000),
		Status: status, Updated: time.Now().UTC()}
	p.Tickets = append(p.Tickets, t)
	return t
}

// place moves a ticket to just before another (before) or just after one
// (after), or to the end with neither. The order of Tickets is the
// priority: a worker takes its ready tickets top first, and the board
// shows each column in this order.
func (p *project) place(id, before, after string) error {
	i := slices.IndexFunc(p.Tickets, func(t *ticket) bool { return t.ID == id })
	if i < 0 {
		return fmt.Errorf("no ticket %s", id)
	}
	for _, o := range []string{before, after} {
		if o != "" && p.ticket(o) == nil {
			return fmt.Errorf("no ticket %s", o)
		}
	}
	if id == before || id == after {
		return nil
	}
	t := p.Tickets[i]
	rest := slices.Delete(slices.Clone(p.Tickets), i, i+1)
	at := len(rest)
	for j, x := range rest {
		if x.ID == before {
			at = j
			break
		}
		if x.ID == after {
			at = j + 1
			break
		}
	}
	p.Tickets = slices.Insert(rest, at, t)
	return nil
}

// prioritize puts the given tickets first, in the given order; the rest
// keep their order after them.
func (p *project) prioritize(ids []string) error {
	var top []*ticket
	seen := map[string]bool{}
	for _, id := range ids {
		t := p.ticket(id)
		if t == nil {
			return fmt.Errorf("no ticket %s", id)
		}
		if !seen[id] {
			seen[id] = true
			top = append(top, t)
		}
	}
	for _, t := range p.Tickets {
		if !seen[t.ID] {
			top = append(top, t)
		}
	}
	p.Tickets = top
	return nil
}

func (p *project) addDecision(ticketID, question, from string, options []string) *decision {
	p.NextDecision++
	now := time.Now().UTC()
	d := &decision{ID: fmt.Sprintf("D-%d", p.NextDecision), Ticket: ticketID, Question: clip(question, 2000),
		Options: cleanOptions(options), Status: dOpen, Updated: now, Thread: []post{{From: from, Text: clip(question, 2000), At: now}}}
	p.Decisions = append(p.Decisions, d)
	return d
}

// cleanOptions keeps up to maxOptions distinct, non-empty choices.
const maxOptions = 6

func cleanOptions(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, o := range in {
		o = clip(strings.TrimSpace(o), 300)
		if o == "" || seen[o] || len(out) == maxOptions {
			continue
		}
		seen[o] = true
		out = append(out, o)
	}
	return out
}

func (t *ticket) log(kind, text string) {
	t.Log = append(t.Log, logLine{At: time.Now().UTC(), Kind: kind, Text: clip(text, 2000)})
	if len(t.Log) > maxLog {
		t.Log = t.Log[len(t.Log)-maxLog:]
	}
	t.Updated = time.Now().UTC()
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

type projectStore struct {
	dir    string
	mu     sync.Mutex
	mirror *mirror
}

func newProjectStore(dataDir string) *projectStore {
	return &projectStore{dir: filepath.Join(dataDir, "projects")}
}

var errNoProject = errors.New("no such project")

// Every method takes the owner as userHash(user), so the dispatcher, which
// knows users only by their folder, can use them too.
func (s *projectStore) path(owner, id string) (string, error) {
	if !validID.MatchString(id) || !validID.MatchString(owner) {
		return "", errNoProject
	}
	return filepath.Join(s.dir, owner, id+".json"), nil
}

func (s *projectStore) read(owner, id string) (*project, error) {
	p, err := s.path(owner, id)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNoProject
	}
	if err != nil {
		return nil, err
	}
	var x project
	return &x, json.Unmarshal(b, &x)
}

func (s *projectStore) write(owner string, x *project) error {
	p, err := s.path(owner, x.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(x, "", " ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	s.mirror.mark(p)
	return nil
}

func (s *projectStore) get(owner, id string) (*project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(owner, id)
}

// update loads a project, applies f and saves it, all under the lock, so
// the Leader, the workers' events and the page never lose each other's
// changes. f returning an error saves nothing.
func (s *projectStore) update(owner, id string, f func(*project) error) (*project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.read(owner, id)
	if err != nil {
		return nil, err
	}
	if err := f(x); err != nil {
		return x, err
	}
	x.Updated = time.Now().UTC()
	return x, s.write(owner, x)
}

// projectSummary is a project in the list: no tickets or threads.
type projectSummary struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Updated time.Time      `json:"updated"`
	Waiting int            `json:"waiting"` // decisions waiting on the user
	Counts  map[string]int `json:"counts"`  // tickets by status
}

func (s *projectStore) list(owner string) ([]projectSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	names, _ := filepath.Glob(filepath.Join(s.dir, owner, "*.json"))
	out := []projectSummary{}
	for _, n := range names {
		x, err := s.read(owner, strings.TrimSuffix(filepath.Base(n), ".json"))
		if err != nil {
			continue
		}
		c := map[string]int{}
		for _, t := range x.Tickets {
			c[t.Status]++
		}
		out = append(out, projectSummary{ID: x.ID, Name: x.Name, Updated: x.Updated, Waiting: x.waiting(), Counts: c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out, nil
}

// maxProjects per user: each one has a Leader that spends Anthropic credit.
const maxProjects = 10

var errTooMany = errors.New("too many")

func (s *projectStore) create(owner, name, brief string) (*project, error) {
	name = clip(name, 80)
	if name == "" {
		return nil, errors.New("a project needs a name")
	}
	if l, _ := s.list(owner); len(l) >= maxProjects {
		return nil, errTooMany
	}
	b := make([]byte, 8)
	rand.Read(b)
	now := time.Now().UTC()
	id := hex.EncodeToString(b)
	x := &project{ID: id, Name: name, Slug: slugify(name) + "-" + id[:4], Brief: clip(brief, 4000),
		Created: now, Updated: now, Tickets: []*ticket{}, Decisions: []*decision{}, Leader: []post{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	return x, s.write(owner, x)
}

func (s *projectStore) delete(owner, id string) error {
	p, err := s.path(owner, id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(p); errors.Is(err, os.ErrNotExist) {
		return errNoProject
	} else if err != nil {
		return err
	}
	s.mirror.mark(p)
	return nil
}

// userHash names a user's folders: the same 8 bytes of SHA-256 the
// conversation store uses, so no login name appears on disk or in the bucket.
func userHash(user string) string {
	h := sha256.Sum256([]byte(user))
	return hex.EncodeToString(h[:8])
}

var slugBad = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	s = strings.Trim(slugBad.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "-")
	}
	if s == "" {
		s = "project"
	}
	return s
}
