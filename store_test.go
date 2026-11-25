package main

import (
	"strings"
	"testing"
)

func TestStore(t *testing.T) {
	s := newStore(t.TempDir())
	a, err := s.create("ann")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.create("ann")
	if _, err := s.add("ann", a.ID, "What is the tallest mountain in Europe?", "Mount Elbrus.", []string{"Remembered: Likes mountains."}); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.get("ann", a.ID); len(c.Messages) != 2 || len(c.Messages[1].Notes) != 1 || c.Messages[0].Notes != nil {
		t.Fatalf("notes not kept with the reply: %+v", c.Messages)
	}
	list, _ := s.list("ann")
	if len(list) != 2 || list[0].ID != a.ID || list[0].Title != "What is the tallest mountain in Europe" {
		t.Fatalf("list: %+v", list)
	}
	if list[0].Messages != nil {
		t.Fatal("list should not carry messages")
	}
	// Another user cannot see or touch them.
	if other, _ := s.list("bob"); len(other) != 0 {
		t.Fatalf("bob sees %+v", other)
	}
	if _, err := s.get("bob", a.ID); err != errNotFound {
		t.Fatalf("bob get: %v", err)
	}
	// An ID cannot name another file.
	for _, id := range []string{"../x", "", strings.Repeat("a", 17), "ABCDEF0123456789"} {
		if _, err := s.get("ann", id); err != errNotFound {
			t.Fatalf("id %q: %v", id, err)
		}
	}
	c, _ := s.get("ann", a.ID)
	if h := c.history(); len(h) != 2 {
		t.Fatalf("history %d", len(h))
	}
	if err := s.delete("ann", b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.delete("ann", b.ID); err != errNotFound {
		t.Fatalf("second delete: %v", err)
	}
}

func TestHistoryTrims(t *testing.T) {
	c := &conversation{}
	for i := 0; i < 40; i++ {
		c.Messages = append(c.Messages, message{Role: "user", Text: "q"}, message{Role: "assistant", Text: "a"})
	}
	h := c.history()
	if len(h) != maxMessages || h[0].OfUser == nil {
		t.Fatalf("got %d, first user %v", len(h), h[0].OfUser != nil)
	}
}

func TestTitleFrom(t *testing.T) {
	long := "Can you tell me everything about the history of the Roman Empire and its fall?"
	got := titleFrom(long)
	if len([]rune(got)) > 49 || !strings.HasSuffix(got, "…") || strings.HasSuffix(got, " …") {
		t.Fatalf("%q", got)
	}
}

func TestConversationPick(t *testing.T) {
	s := newStore(t.TempDir())
	a, _ := s.create("ann")
	if _, err := s.setPick("ann", a.ID, modelPick{"claude-haiku-5-5", "high"}); err != nil {
		t.Fatal(err)
	}
	s.add("ann", a.ID, "hi", "hello", nil)
	if c, _ := s.get("ann", a.ID); c.Model != "claude-haiku-5-5" || c.Effort != "high" || len(c.Messages) != 2 {
		t.Fatalf("pick not kept: %+v", c)
	}
	if _, err := s.setPick("bob", a.ID, modelPick{}); err == nil {
		t.Fatal("bob set ann's pick")
	}
	for _, p := range []modelPick{{"gpt-5", ""}, {"", "max"}} {
		if p.check() == nil {
			t.Errorf("%+v accepted", p)
		}
	}
}
