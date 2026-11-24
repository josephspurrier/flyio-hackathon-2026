package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMirror(t *testing.T) {
	data, bucket := t.TempDir(), t.TempDir()
	m := newMirror(data, "file://"+bucket)
	s, mem := newStore(data), newMemories(data)
	s.mirror, mem.mirror = m, m

	ctx, cancel := context.WithCancel(context.Background())
	go m.run(ctx)
	c, _ := s.create("ann")
	s.add("ann", c.ID, "hi", "hello", nil)
	mem.add("ann", "Lives in Denver.")
	gone, _ := s.create("ann")
	s.delete("ann", gone.ID)

	// Within a second or two, the bucket matches the disk.
	key := func(p string) string { r, _ := filepath.Rel(data, p); return filepath.ToSlash(r) }
	conv, _ := s.path("ann", c.ID)
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, _ := dirRemote(bucket).list(ctx, "")
		if len(got) == 2 && got[key(conv)] > 0 && got[key(mem.path("ann"))] > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("bucket holds %v", got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Stopping flushes the last write without waiting for the delay.
	s.add("ann", c.ID, "again", "still here", nil)
	cancel()
	m.wait()
	want, _ := os.ReadFile(conv)
	if got, _ := os.ReadFile(filepath.Join(bucket, key(conv))); string(got) != string(want) {
		t.Fatal("the last write was not flushed on stop")
	}

	// A new, empty Sprite gets everything back.
	fresh := t.TempDir()
	m2 := newMirror(fresh, "file://"+bucket)
	if err := m2.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c2, err := newStore(fresh).get("ann", c.ID); err != nil || len(c2.Messages) != 4 {
		t.Fatalf("restored conversation: %+v, %v", c2, err)
	}
	if ms, _ := newMemories(fresh).list("ann"); len(ms) != 1 {
		t.Fatalf("restored memory: %v", ms)
	}

	// A file written while the bucket was unreachable goes up at the next start.
	m3 := newMirror(fresh, "file://"+bucket)
	newMemories(fresh).add("ann", "Has a dog.")
	if err := m3.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n, err := m3.flush(context.Background()); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	b, _ := os.ReadFile(filepath.Join(bucket, key(mem.path("ann"))))
	if want, _ := os.ReadFile(newMemories(fresh).path("ann")); string(b) != string(want) {
		t.Fatal("the unsynced memory did not go up")
	}

	// Nothing but conversations and memory leaves the disk.
	m.mark(filepath.Join(data, "session.key"))
	m.mark(filepath.Join(data, "memory", "../../etc.json"))
	if len(m.dirty) != 0 {
		t.Fatalf("marked %v", m.dirty)
	}
	var off *mirror
	off.mark(conv) // nil: mirroring off, no panic
}

// slowRemote is a bucket where every call takes as long as one through the
// gateway would, to show the work runs side by side.
type slowRemote struct{ dirRemote }

func (s slowRemote) put(ctx context.Context, k string, b []byte) error {
	time.Sleep(20 * time.Millisecond)
	return s.dirRemote.put(ctx, k, b)
}

func (s slowRemote) get(ctx context.Context, k string) ([]byte, error) {
	time.Sleep(20 * time.Millisecond)
	return s.dirRemote.get(ctx, k)
}

func TestMirrorParallel(t *testing.T) {
	data, bucket := t.TempDir(), t.TempDir()
	m := newMirror(data, "file://"+bucket)
	m.r = slowRemote{dirRemote(bucket)}
	if st := m.status(); !st.On || st.Synced != nil {
		t.Fatalf("status before any sync: %+v", st)
	}
	s := newStore(data)
	s.mirror = m
	for i := 0; i < 50; i++ {
		s.create(fmt.Sprintf("user%d", i))
	}
	if st := m.status(); st.Pending != 50 {
		t.Fatalf("pending = %d", st.Pending)
	}
	// One at a time this is 50 x 20 ms = 1 s.
	start := time.Now()
	if n, err := m.flush(context.Background()); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("50 uploads took %v", d)
	}
	if st := m.status(); st.Pending != 0 || st.Synced == nil || st.Failing {
		t.Fatalf("status after flush: %+v", st)
	}

	fresh := t.TempDir()
	m2 := newMirror(fresh, "file://"+bucket)
	m2.r = slowRemote{dirRemote(bucket)}
	start = time.Now()
	if err := m2.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("50 downloads took %v", d)
	}
	if got, _ := dirRemote(fresh).list(context.Background(), "conversations/"); len(got) != 50 {
		t.Fatalf("restored %d", len(got))
	}
	var off *mirror
	if off.status().On {
		t.Fatal("a nil mirror says it is on")
	}
}
