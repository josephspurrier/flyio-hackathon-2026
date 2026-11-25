package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// usage is what each user spent, per UTC day: turns (what the daily limit
// counts) and tokens per source and model, kept in
// data/usage/<owner>.json and mirrored. It replaced the in-memory turn
// count, which a restart reset to zero.
type usageStore struct {
	dir    string
	mu     sync.Mutex
	mirror *mirror
}

type usageFile struct {
	Days map[string]*usageDay `json:"days"` // "2006-01-02", UTC
}

type usageDay struct {
	Turns int `json:"turns"`
	// Keyed "source/model": source is chat, leader or worker.
	Tokens map[string]*tokenCount `json:"tokens,omitempty"`
}

// tokenCount is one source and model's tokens. A worker reports only its
// output tokens (worker.Event.Tokens), so its other fields stay zero.
type tokenCount struct {
	In         int64 `json:"in,omitempty"`
	Out        int64 `json:"out,omitempty"`
	CacheRead  int64 `json:"cache_read,omitempty"`
	CacheWrite int64 `json:"cache_write,omitempty"`
	Searches   int64 `json:"searches,omitempty"`
}

const keepUsageDays = 31

func newUsageStore(dataDir string) *usageStore {
	return &usageStore{dir: filepath.Join(dataDir, "usage")}
}

func today() string { return time.Now().UTC().Format("2006-01-02") }

func (s *usageStore) path(owner string) string {
	return filepath.Join(s.dir, filepath.Base(owner)+".json")
}

func (s *usageStore) load(owner string) usageFile {
	f := usageFile{Days: map[string]*usageDay{}}
	if b, err := os.ReadFile(s.path(owner)); err == nil {
		json.Unmarshal(b, &f)
	}
	if f.Days == nil {
		f.Days = map[string]*usageDay{}
	}
	return f
}

func (s *usageStore) save(owner string, f usageFile) {
	cut := time.Now().UTC().AddDate(0, 0, -keepUsageDays).Format("2006-01-02")
	for d := range f.Days {
		if d < cut {
			delete(f.Days, d)
		}
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return
	}
	b, _ := json.Marshal(f)
	p := s.path(owner)
	if os.WriteFile(p+".tmp", b, 0o600) == nil && os.Rename(p+".tmp", p) == nil {
		s.mirror.mark(p)
	}
}

func (f usageFile) day(d string) *usageDay {
	u := f.Days[d]
	if u == nil {
		u = &usageDay{}
		f.Days[d] = u
	}
	if u.Tokens == nil {
		u.Tokens = map[string]*tokenCount{}
	}
	return u
}

// spend counts one turn, unless the day's turns or estimated cost are at
// a limit; then it says which. A nil store (tests) always allows.
func (s *usageStore) spend(owner string, turnLimit int, costLimit float64) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.load(owner)
	u := f.day(today())
	if u.Turns >= turnLimit {
		return fmt.Errorf("daily limit of %d turns reached; it resets at midnight UTC", turnLimit)
	}
	if costLimit > 0 && u.cost() >= costLimit {
		return fmt.Errorf("daily spend limit of $%.2f reached; it resets at midnight UTC", costLimit)
	}
	u.Turns++
	s.save(owner, f)
	return nil
}

// add records one model round's tokens.
func (s *usageStore) add(owner, source, model string, t tokenCount) {
	if s == nil || owner == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.load(owner)
	u := f.day(today())
	key := source + "/" + model
	c := u.Tokens[key]
	if c == nil {
		c = &tokenCount{}
		u.Tokens[key] = c
	}
	c.In += t.In
	c.Out += t.Out
	c.CacheRead += t.CacheRead
	c.CacheWrite += t.CacheWrite
	c.Searches += t.Searches
	s.save(owner, f)
}

// addMessage records an API reply's usage.
func (s *usageStore) addMessage(owner, source string, m *anthropic.Message) {
	if m == nil {
		return
	}
	u := m.Usage
	s.add(owner, source, string(m.Model), tokenCount{In: u.InputTokens, Out: u.OutputTokens,
		CacheRead: u.CacheReadInputTokens, CacheWrite: u.CacheCreationInputTokens,
		Searches: u.ServerToolUse.WebSearchRequests})
}

// prices are dollars per million tokens: input, output, cache read, cache
// write (5 minute), from Anthropic's list prices on 2026-11-25. Cost on the
// Usage tab is an estimate from these, not a bill.
var prices = map[string][4]float64{
	"claude-haiku-5-5":  {0.10, 0.50, 0.01, 0.125},
	"claude-sonnet-5-5": {2, 10, 0.10, 2.5},
	"claude-opus-5-5":   {4, 20, 0.20, 5},
}

const searchPrice = 10.0 / 1000 // dollars per web search

// price finds a model's prices, also for a dated id ("claude-sonnet-5-5-20261001").
func price(model string) ([4]float64, bool) {
	best := ""
	for k := range prices {
		if strings.HasPrefix(model, k) && len(k) > len(best) {
			best = k
		}
	}
	p, ok := prices[best]
	return p, ok
}

func (t tokenCount) cost(model string) float64 {
	p, _ := price(model)
	return (float64(t.In)*p[0]+float64(t.Out)*p[1]+float64(t.CacheRead)*p[2]+float64(t.CacheWrite)*p[3])/1e6 +
		float64(t.Searches)*searchPrice
}

func splitKey(k string) (source, model string) {
	source, model, _ = strings.Cut(k, "/")
	return source, model
}

func (u *usageDay) cost() float64 {
	var c float64
	for k, t := range u.Tokens {
		_, model := splitKey(k)
		c += t.cost(model)
	}
	return c
}

// limits are the user's daily turn and cost limits: the hub's TURN_LIMIT,
// lowered by Settings, and Settings' cost limit (0 is none).
func (a *app) limits(owner string) (turns int, cost float64) {
	s := a.settings.get(owner)
	turns = a.cfg.TurnLimit
	if s.DailyTurns > 0 && s.DailyTurns < turns {
		turns = s.DailyTurns
	}
	return turns, s.DailyCost
}

// spend counts a turn the user started, or answers 429 and returns false.
func (a *app) spend(w http.ResponseWriter, user string) bool {
	owner := userHash(user)
	turns, cost := a.limits(owner)
	if err := a.usage.spend(owner, turns, cost); err != nil {
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return false
	}
	return true
}

type usageRow struct {
	Source     string  `json:"source"`
	Model      string  `json:"model"`
	In         int64   `json:"in"`
	Out        int64   `json:"out"`
	CacheRead  int64   `json:"cache_read"`
	CacheWrite int64   `json:"cache_write"`
	Searches   int64   `json:"searches"`
	Cost       float64 `json:"cost"`
	Priced     bool    `json:"priced"`
}

type usageDayOut struct {
	Day   string     `json:"day"`
	Turns int        `json:"turns"`
	Cost  float64    `json:"cost"`
	Rows  []usageRow `json:"rows"`
}

// getUsage answers the Usage tab: the last 7 days, newest first, and the
// limits that apply.
func (a *app) getUsage(w http.ResponseWriter, r *http.Request, user string) {
	owner := userHash(user)
	a.usage.mu.Lock()
	f := a.usage.load(owner)
	a.usage.mu.Unlock()
	var days []usageDayOut
	now := time.Now().UTC()
	for i := 0; i < 7; i++ {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		out := usageDayOut{Day: d, Rows: []usageRow{}}
		if u := f.Days[d]; u != nil {
			out.Turns = u.Turns
			for k, t := range u.Tokens {
				src, model := splitKey(k)
				_, ok := price(model)
				out.Rows = append(out.Rows, usageRow{Source: src, Model: model, In: t.In, Out: t.Out,
					CacheRead: t.CacheRead, CacheWrite: t.CacheWrite, Searches: t.Searches, Cost: t.cost(model), Priced: ok})
			}
			out.Cost = u.cost()
			order := map[string]int{"chat": 0, "leader": 1, "worker": 2}
			sort.Slice(out.Rows, func(i, j int) bool {
				if out.Rows[i].Source != out.Rows[j].Source {
					return order[out.Rows[i].Source] < order[out.Rows[j].Source]
				}
				return out.Rows[i].Model < out.Rows[j].Model
			})
		}
		days = append(days, out)
	}
	turns, cost := a.limits(owner)
	writeJSON(w, map[string]any{
		"days":       days,
		"turn_limit": turns, "hub_turn_limit": a.cfg.TurnLimit, "cost_limit": cost,
		"resets": time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC),
	})
}
