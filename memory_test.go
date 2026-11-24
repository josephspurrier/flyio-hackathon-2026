package main

import (
	"errors"
	"strings"
	"testing"
)

func TestMemories(t *testing.T) {
	m := newMemories(t.TempDir())
	if ms, err := m.list("ann"); err != nil || len(ms) != 0 {
		t.Fatalf("empty list = %v, %v", ms, err)
	}
	a, err := m.add("ann", "  Lives in   Denver. ")
	if err != nil || a.Text != "Lives in Denver." {
		t.Fatalf("add = %+v, %v", a, err)
	}
	if b, err := m.add("ann", "lives in denver."); b.ID != a.ID || !errors.Is(err, errDuplicate) {
		t.Fatal("a repeated fact was saved twice")
	}
	if _, err := m.add("ann", "   "); err == nil {
		t.Fatal("an empty fact was saved")
	}
	long, _ := m.add("ann", strings.Repeat("x", 500))
	if len(long.Text) != maxMemoLen {
		t.Fatalf("long fact kept %d characters", len(long.Text))
	}
	// Users do not see each other's memories.
	if ms, _ := m.list("bob"); len(ms) != 0 {
		t.Fatal("bob sees ann's memories")
	}
	if _, err := m.remove("bob", a.ID); !errors.Is(err, errNotFound) {
		t.Fatal("bob removed ann's memory")
	}
	if x, err := m.remove("ann", a.ID); err != nil || x.Text != a.Text {
		t.Fatalf("remove = %+v, %v", x, err)
	}
	if ms, _ := m.list("ann"); len(ms) != 1 || ms[0].ID != long.ID {
		t.Fatalf("after remove: %+v", ms)
	}
	m.clear("ann")
	for i := 0; i < maxMemos; i++ {
		if _, err := m.add("ann", strings.Repeat("y", i+1)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.add("ann", "one too many"); !errors.Is(err, errMemoryFull) {
		t.Fatalf("over the cap: %v", err)
	}
	if !strings.Contains(memoryPrompt([]memo{{ID: "ab12", Text: "Has a dog."}}), "- ab12: Has a dog.") {
		t.Fatal("prompt is missing the fact")
	}
}
