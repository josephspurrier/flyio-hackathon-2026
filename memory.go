package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// memories are what the agent remembers about a user across conversations:
// short facts ("Lives in Denver", "Prefers metric units"), one JSON file per
// user at data/memory/<hash of the user name>.json. All of them go into the
// system prompt of every turn, so reading them costs no tool call and no
// time; only saving or forgetting one does. The user sees and edits them in
// the page's Memory panel.
type memories struct {
	dir    string
	mu     sync.Mutex
	mirror *mirror // nil when mirroring is off
}

type memo struct {
	ID      string    `json:"id"`
	Text    string    `json:"text"`
	Created time.Time `json:"created"`
}

const (
	// maxMemos and maxMemoLen keep the prompt small: 100 facts of 200
	// characters is about 5k tokens at the very most.
	maxMemos   = 100
	maxMemoLen = 200
)

var (
	errMemoryFull = errors.New("memory is full")
	// errDuplicate comes with the fact already saved.
	errDuplicate = errors.New("already remembered")
)

func newMemories(dataDir string) *memories {
	return &memories{dir: filepath.Join(dataDir, "memory")}
}

func (m *memories) path(user string) string {
	// The same hash names the user's conversations folder.
	return filepath.Join(m.dir, filepath.Base(newStore("").userDir(user))+".json")
}

func (m *memories) read(user string) ([]memo, error) {
	b, err := os.ReadFile(m.path(user))
	if errors.Is(err, os.ErrNotExist) {
		return []memo{}, nil
	}
	if err != nil {
		return nil, err
	}
	var out []memo
	return out, json.Unmarshal(b, &out)
}

func (m *memories) write(user string, ms []memo) error {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(ms)
	if err != nil {
		return err
	}
	p := m.path(user)
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		return err
	}
	m.mirror.mark(p)
	return nil
}

// list returns the user's memories, oldest first.
func (m *memories) list(user string) ([]memo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.read(user)
}

// add saves a fact. The same fact twice is kept once: the second add
// returns the first with errDuplicate.
func (m *memories) add(user, text string) (memo, error) {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > maxMemoLen {
		text = string(r[:maxMemoLen])
	}
	if text == "" {
		return memo{}, errors.New("empty memory")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, err := m.read(user)
	if err != nil {
		return memo{}, err
	}
	for _, x := range ms {
		if strings.EqualFold(x.Text, text) {
			return x, errDuplicate
		}
	}
	if len(ms) >= maxMemos {
		return memo{}, errMemoryFull
	}
	b := make([]byte, 4)
	rand.Read(b)
	x := memo{ID: hex.EncodeToString(b), Text: text, Created: time.Now().UTC()}
	return x, m.write(user, append(ms, x))
}

// remove forgets one fact by ID and returns it.
func (m *memories) remove(user, id string) (memo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, err := m.read(user)
	if err != nil {
		return memo{}, err
	}
	for i, x := range ms {
		if x.ID == id {
			return x, m.write(user, append(ms[:i:i], ms[i+1:]...))
		}
	}
	return memo{}, errNotFound
}

// clear forgets everything.
func (m *memories) clear(user string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.write(user, []memo{})
}

// prompt is the memory section of the system prompt.
func memoryPrompt(ms []memo) string {
	if len(ms) == 0 {
		return "You remember nothing about this user yet."
	}
	var b strings.Builder
	b.WriteString("What you remember about this user, from earlier conversations (id: fact):\n")
	for _, x := range ms {
		b.WriteString("- " + x.ID + ": " + x.Text + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// memoryTools is how a reply saves and forgets facts for the user it is
// answering, and tells the page it did.
type memoryTools struct {
	user  string
	store *memories
}

func (t memoryTools) remember(fact string) (string, memo, error) {
	x, err := t.store.add(t.user, fact)
	if errors.Is(err, errDuplicate) {
		// No chip on the page for it: nothing changed.
		return "Already remembered.", memo{}, nil
	}
	if errors.Is(err, errMemoryFull) {
		return "Memory is full (100 facts). Tell the user to remove some in the Memory panel.", x, err
	}
	if err != nil {
		return "Could not save that.", x, err
	}
	return "Saved as " + x.ID + ". The user already heard your reply: end your turn now, without more text.", x, nil
}

func (t memoryTools) forget(id string) (string, memo, error) {
	x, err := t.store.remove(t.user, strings.TrimSpace(id))
	if err != nil {
		return "No memory has that id.", x, err
	}
	return "Forgotten. The user already heard your reply: end your turn now, without more text.", x, nil
}
