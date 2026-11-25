package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/josephspurrier/flyio-hackathon-2026/worker"
)

func TestSettingsCheck(t *testing.T) {
	ok := settings{Name: "  Joe ", Timezone: "America/Denver", Theme: "system", Accent: "#2563EB"}
	ok.Prompts.Leader = leaderPrompt // unchanged: stored as the default
	ok.Prompts.Chat = "Be terse."
	if err := ok.check(); err != nil {
		t.Fatal(err)
	}
	if ok.Name != "Joe" || ok.Theme != "" || ok.Accent != "#2563eb" || ok.Prompts.Leader != "" || ok.Prompts.Chat != "Be terse." {
		t.Fatalf("normalized wrong: %+v", ok)
	}
	for _, bad := range []settings{{Timezone: "Mars/Olympus"}, {Timezone: "Local"}, {Theme: "pink"}, {Accent: "purple"}} {
		if err := bad.check(); err == nil {
			t.Errorf("%+v passed", bad)
		}
	}
}

// TestWorkerPrompt: the owner's prompts ride on what is sent to a worker,
// the chat one on a chat and the ticket one on the rest.
func TestWorkerPrompt(t *testing.T) {
	dir := t.TempDir()
	d := newDrivers(config{Fake: true, DataDir: dir}, newProjectStore(dir), nil)
	d.settings = newSettingsStore(dir)
	var s settings
	s.Prompts.Ticket, s.Prompts.WorkerChat = "ticket prompt", "chat prompt"
	if err := d.settings.put("owner1", s); err != nil {
		t.Fatal(err)
	}
	ls := d.api.(*localSprites)
	ctx := context.Background()
	for _, m := range []worker.Message{{Kind: "chat", Chat: "c-1"}, {Kind: "ticket", Ticket: "T-1"}} {
		if err := d.send(ctx, "owner1", "w1", m); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{"c-1": "chat prompt", "T-1": "ticket prompt"}
	for id, p := range want {
		fs, _ := filepath.Glob(ls.file("w1", wDir+"/inbox/*-"+id+".json"))
		if len(fs) != 1 {
			t.Fatalf("%s: %d files", id, len(fs))
		}
		b, _ := os.ReadFile(fs[0])
		var m worker.Message
		json.Unmarshal(b, &m)
		if m.System != p {
			t.Errorf("%s: system %q, want %q", id, m.System, p)
		}
	}
	// Another owner gets the built-in ones (empty).
	d.send(ctx, "owner2", "w2", worker.Message{Kind: "chat", Chat: "c-2"})
	fs, _ := filepath.Glob(ls.file("w2", wDir+"/inbox/*-c-2.json"))
	b, _ := os.ReadFile(fs[0])
	var m worker.Message
	json.Unmarshal(b, &m)
	if m.System != "" {
		t.Errorf("owner2 got %q", m.System)
	}
}

// TestRemoveWhileSettingUp: a worker removed before its Sprite is made
// must not leave the Sprite behind once setup finishes.
func TestRemoveWhileSettingUp(t *testing.T) {
	dir := t.TempDir()
	projects := newProjectStore(dir)
	d := newDrivers(config{Fake: true, DataDir: dir}, projects, nil)
	o := userHash("judge")
	p, _ := projects.create(o, "P", "")
	w, err := d.add(o, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	d.remove(o, w.Name)
	ls := d.api.(*localSprites)
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(ls.root, w.Name)); err == nil {
		t.Fatal("the Sprite outlived its worker")
	}
	if len(d.list(o)) != 0 {
		t.Fatal("the worker came back")
	}
}
