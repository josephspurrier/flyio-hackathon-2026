package main

import (
	"math"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

func TestUsageLimits(t *testing.T) {
	s := newUsageStore(t.TempDir())
	for i := 0; i < 2; i++ {
		if err := s.spend("o", 2, 0); err != nil {
			t.Fatalf("turn %d: %v", i, err)
		}
	}
	if err := s.spend("o", 2, 0); err == nil || !strings.Contains(err.Error(), "2 turns") {
		t.Fatalf("third turn: %v", err)
	}
	// Survives a restart: a new store over the same folder.
	s2 := &usageStore{dir: s.dir}
	if err := s2.spend("o", 2, 0); err == nil {
		t.Fatal("the count was lost")
	}
	// Another owner has their own count.
	if err := s2.spend("p", 2, 0); err != nil {
		t.Fatal(err)
	}

	// The cost limit: 1M Sonnet output tokens is $10.
	s2.addMessage("p", "chat", &anthropic.Message{Model: "claude-sonnet-5-5", Usage: anthropic.Usage{OutputTokens: 1_000_000}})
	if err := s2.spend("p", 100, 10); err == nil || !strings.Contains(err.Error(), "$10.00") {
		t.Fatalf("cost limit: %v", err)
	}
	if err := s2.spend("p", 100, 0); err != nil {
		t.Fatalf("no cost limit: %v", err)
	}
}

func TestUsageCost(t *testing.T) {
	c := tokenCount{In: 1_000_000, Out: 1_000_000, CacheRead: 1_000_000, CacheWrite: 1_000_000, Searches: 2}
	for model, want := range map[string]float64{
		"claude-haiku-5-5":           0.10 + 0.50 + 0.01 + 0.125 + 0.02,
		"claude-sonnet-5-5-20261001": 2 + 10 + 0.10 + 2.5 + 0.02,
		"fake":                       0.02,
	} {
		if got := c.cost(model); math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: $%v, want $%v", model, got, want)
		}
	}
}

func TestSettingsVoiceModelLimits(t *testing.T) {
	ok := settings{Model: "claude-haiku-5-5", Effort: "high", Voice: voices[0].ID, Speed: "1.2", DailyTurns: 5, DailyCost: 1.5}
	if err := ok.check(); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]settings{
		"model":  {Model: "gpt-4"},
		"effort": {Effort: "max"},
		"voice":  {Voice: "nobody"},
		"speed":  {Speed: "3"},
		"turns":  {DailyTurns: -1},
		"cost":   {DailyCost: math.NaN()},
	} {
		if err := s.check(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
