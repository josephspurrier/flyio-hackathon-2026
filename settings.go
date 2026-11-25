package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/josephspurrier/flyio-hackathon-2026/worker"
)

// settings are what a user set on the Settings page, one JSON file per user
// at data/settings/<hash of the user name>.json, mirrored like memory. An
// empty field means the default: the sign-in name, the browser's time zone,
// the system's light or dark, purple, and the built-in prompts. Defaults are
// never written into the file, so a better built-in prompt reaches everyone
// who has not replaced it.
type settings struct {
	Name     string `json:"name,omitempty"`
	Timezone string `json:"timezone,omitempty"`
	Theme    string `json:"theme,omitempty"`  // system (empty), light or dark
	Accent   string `json:"accent,omitempty"` // #rrggbb; empty is purple
	// Conversations' model and effort; empty is the hub's MODEL and EFFORT.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// The voice and its speed, for every reply read aloud; empty is the
	// hub's TTS_VOICE and TTS_SPEED.
	Voice string `json:"voice,omitempty"`
	Speed string `json:"speed,omitempty"`
	// Daily limits the user set: turns (0 is the hub's TURN_LIMIT, and
	// never above it) and estimated dollars (0 is no limit).
	DailyTurns int     `json:"daily_turns,omitempty"`
	DailyCost  float64 `json:"daily_cost,omitempty"`
	Prompts    struct {
		Chat       string `json:"chat,omitempty"`        // conversations (brain.go)
		Leader     string `json:"leader,omitempty"`      // the Leader (leader.go)
		Ticket     string `json:"ticket,omitempty"`      // a worker on a ticket
		WorkerChat string `json:"worker_chat,omitempty"` // a worker chat
	} `json:"prompts"`
}

const (
	maxNameLen   = 60
	maxPromptLen = 20000 // about 5k tokens: more than four times the longest built-in
)

// chatModels are the models a user may pick for conversations. Effort is
// capped at high: above it some of these 400 without thinking settings
// this code does not send.
var chatModels = map[string]bool{"claude-haiku-5-5": true, "claude-sonnet-5-5": true, "claude-opus-5-5": true}

// modelPick is a model and effort chosen for one conversation, project
// (its Leader) or worker; empty fields fall back to the user's Settings
// (conversations) or the hub's MODEL and EFFORT.
type modelPick struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

func (p modelPick) check() error {
	if p.Model != "" && !chatModels[p.Model] {
		return fmt.Errorf("unknown model %q", p.Model)
	}
	switch p.Effort {
	case "", "low", "medium", "high":
		return nil
	}
	return fmt.Errorf("effort must be low, medium or high")
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (s *settings) check() error {
	s.Name = strings.TrimSpace(s.Name)
	if len([]rune(s.Name)) > maxNameLen {
		return fmt.Errorf("the name is longer than %d characters", maxNameLen)
	}
	if s.Timezone != "" {
		if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "Local" {
			return fmt.Errorf("unknown time zone %q", s.Timezone)
		}
	}
	switch s.Theme {
	case "", "system":
		s.Theme = ""
	case "light", "dark":
	default:
		return fmt.Errorf("theme must be system, light or dark")
	}
	if s.Accent != "" && !hexColor.MatchString(s.Accent) {
		return fmt.Errorf("the color must look like #6d4aff")
	}
	s.Accent = strings.ToLower(s.Accent)
	if err := (modelPick{s.Model, s.Effort}).check(); err != nil {
		return err
	}
	if s.Voice != "" && ttsVoice(s.Voice) == "" {
		return fmt.Errorf("unknown voice %q", s.Voice)
	}
	if s.Speed != "" {
		if s.Speed = ttsSpeed(s.Speed); s.Speed == "" {
			return fmt.Errorf("the speed must be from 0.7 to 1.5")
		}
	}
	if s.DailyTurns < 0 || s.DailyTurns > 100000 {
		return fmt.Errorf("the daily turn limit must be 0 (the hub's) or more")
	}
	if !(s.DailyCost >= 0 && s.DailyCost <= 10000) { // also rejects NaN
		return fmt.Errorf("the daily spend limit must be 0 (none) or more")
	}
	for _, p := range []*string{&s.Prompts.Chat, &s.Prompts.Leader, &s.Prompts.Ticket, &s.Prompts.WorkerChat} {
		*p = strings.TrimSpace(*p)
		if len(*p) > maxPromptLen {
			return fmt.Errorf("a prompt is longer than %d characters", maxPromptLen)
		}
	}
	// A prompt saved unchanged is the default: store nothing, so it follows
	// the built-in one when that improves.
	for _, p := range []struct {
		v   *string
		def string
	}{{&s.Prompts.Chat, systemPrompt}, {&s.Prompts.Leader, leaderPrompt},
		{&s.Prompts.Ticket, worker.TicketPrompt}, {&s.Prompts.WorkerChat, worker.ChatPrompt}} {
		if *p.v == strings.TrimSpace(p.def) {
			*p.v = ""
		}
	}
	return nil
}

type settingsStore struct {
	dir    string
	mu     sync.Mutex
	mirror *mirror // nil when mirroring is off
}

func newSettingsStore(dataDir string) *settingsStore {
	return &settingsStore{dir: filepath.Join(dataDir, "settings")}
}

// Keyed by userHash, the owner key projects and workers already use, so
// the Leader and the workers' driver can look settings up by owner.
func (s *settingsStore) path(owner string) string {
	return filepath.Join(s.dir, filepath.Base(owner)+".json")
}

// get never fails the caller: settings that cannot be read are the defaults.
// A nil store (tests that do not set one up) is the defaults too.
func (s *settingsStore) get(owner string) settings {
	var out settings
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, err := os.ReadFile(s.path(owner)); err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

func (s *settingsStore) put(owner string, v settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p := s.path(owner)
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		return err
	}
	s.mirror.mark(p)
	return nil
}

// orDefault picks the user's prompt, or the built-in one.
func orDefault(mine, def string) string {
	if mine != "" {
		return mine
	}
	return def
}

func (a *app) getSettings(w http.ResponseWriter, r *http.Request, user string) {
	writeJSON(w, map[string]any{
		"settings": a.settings.get(userHash(user)),
		"login":    user,
		"model":    a.cfg.Model, "effort": a.cfg.Effort,
		"voice": a.cfg.TTSVoice, "speed": a.cfg.TTSSpeed, "voices": voices,
		"turn_limit": a.cfg.TurnLimit,
		"defaults": map[string]string{
			"chat": systemPrompt, "leader": leaderPrompt,
			"ticket": worker.TicketPrompt, "worker_chat": worker.ChatPrompt,
		},
	})
}

// saveSettings replaces the user's settings with the page's: the page always
// sends all of them.
func (a *app) saveSettings(w http.ResponseWriter, r *http.Request, user string) {
	var v settings
	if err := json.NewDecoder(io.LimitReader(r.Body, 5*maxPromptLen)).Decode(&v); err != nil {
		http.Error(w, "bad settings", http.StatusBadRequest)
		return
	}
	if err := v.check(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := a.settings.put(userHash(user), v); err != nil {
		http.Error(w, "couldn't save", http.StatusInternalServerError)
		return
	}
	writeJSON(w, v)
}
