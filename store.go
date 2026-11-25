package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// store keeps each user's conversations as one JSON file apiece, under
// data/conversations/<hash of the user name>/<id>.json. Files, not a
// database: a judge has a handful of conversations, and the Sprite's disk
// persists between runs, so they survive a restart or a deploy.
type store struct {
	dir    string
	mu     sync.Mutex
	mirror *mirror // nil when mirroring is off
}

type message struct {
	Role string    `json:"role"` // "user" or "assistant"
	Text string    `json:"text"`
	At   time.Time `json:"at"`
	// Notes are what a reply did besides talking ("Remembered: Lives in
	// Denver."), shown under it again when the conversation is reopened.
	// The page only: they are not sent to Claude.
	Notes []string `json:"notes,omitempty"`
}

type conversation struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	modelPick
	Messages []message `json:"messages,omitempty"`
}

// maxMessages is how much history goes to Claude: it keeps the request
// small, and so the first sentence fast. The file keeps everything.
const maxMessages = 30

var errNotFound = errors.New("no such conversation")

// validID keeps an ID from the URL from naming any other file.
var validID = regexp.MustCompile(`^[0-9a-f]{16}$`)

func newStore(dataDir string) *store {
	return &store{dir: filepath.Join(dataDir, "conversations")}
}

func (s *store) userDir(user string) string {
	h := sha256.Sum256([]byte(user))
	return filepath.Join(s.dir, hex.EncodeToString(h[:8]))
}

func (s *store) path(user, id string) (string, error) {
	if !validID.MatchString(id) {
		return "", errNotFound
	}
	return filepath.Join(s.userDir(user), id+".json"), nil
}

func (s *store) read(user, id string) (*conversation, error) {
	p, err := s.path(user, id)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	var c conversation
	return &c, json.Unmarshal(b, &c)
}

func (s *store) write(user string, c *conversation) error {
	p, err := s.path(user, c.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	// Write then rename, so a crash mid-write cannot leave half a file.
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

// list returns the user's conversations, newest first, without messages.
func (s *store) list(user string) ([]conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	names, _ := filepath.Glob(filepath.Join(s.userDir(user), "*.json"))
	out := []conversation{}
	for _, n := range names {
		c, err := s.read(user, strings.TrimSuffix(filepath.Base(n), ".json"))
		if err != nil {
			continue
		}
		c.Messages = nil
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out, nil
}

func (s *store) get(user, id string) (*conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(user, id)
}

func (s *store) create(user string) (*conversation, error) {
	b := make([]byte, 8)
	rand.Read(b)
	now := time.Now().UTC()
	c := &conversation{ID: hex.EncodeToString(b), Title: "New conversation", Created: now, Updated: now}
	s.mu.Lock()
	defer s.mu.Unlock()
	return c, s.write(user, c)
}

func (s *store) delete(user, id string) error {
	p, err := s.path(user, id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(p); errors.Is(err, os.ErrNotExist) {
		return errNotFound
	} else if err != nil {
		return err
	}
	s.mirror.mark(p)
	return nil
}

// setPick sets the conversation's own model and effort.
func (s *store) setPick(user, id string, p modelPick) (*conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.read(user, id)
	if err != nil {
		return nil, err
	}
	c.modelPick = p
	return c, s.write(user, c)
}

// add appends one exchange. The first one also names the conversation.
func (s *store) add(user, id, said, reply string, notes []string) (*conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.read(user, id)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if len(c.Messages) == 0 {
		c.Title = titleFrom(said)
	}
	c.Messages = append(c.Messages,
		message{Role: "user", Text: said, At: now},
		message{Role: "assistant", Text: reply, At: now, Notes: notes})
	c.Updated = now
	return c, s.write(user, c)
}

// history is the conversation as Claude sees it: the last maxMessages
// messages, starting with the user's.
func (c *conversation) history() []anthropic.MessageParam {
	m := c.Messages
	if len(m) > maxMessages {
		m = m[len(m)-maxMessages:]
	}
	if len(m) > 0 && m[0].Role != "user" {
		m = m[1:]
	}
	out := make([]anthropic.MessageParam, 0, len(m)+1)
	for _, x := range m {
		if x.Role == "user" {
			out = append(out, anthropic.NewUserMessage(anthropic.NewTextBlock(x.Text)))
		} else {
			out = append(out, anthropic.NewAssistantMessage(anthropic.NewTextBlock(x.Text)))
		}
	}
	return out
}

// titleFrom makes a sidebar title from the first thing said: the first
// words, up to about 48 characters, cut at a word.
func titleFrom(said string) string {
	t := strings.Join(strings.Fields(said), " ")
	t = strings.TrimRight(t, " ?.!")
	r := []rune(t)
	if len(r) <= 48 {
		return t
	}
	head := string(r[:48])
	if i := strings.LastIndex(head, " "); i > 20 {
		return head[:i] + "…"
	}
	return head + "…"
}
