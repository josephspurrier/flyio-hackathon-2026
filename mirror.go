package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// mirror copies conversations and memory to object storage (Tigris, through
// the Sprites gateway) in the background. The local disk stays the store the
// server reads and writes, so a turn never waits on the network: a write
// marks its file dirty and returns, and a goroutine uploads dirty files about
// a second later, several writes to one file becoming one upload. At start
// it pulls down whatever the bucket has that the disk does not (a new or
// rebuilt Sprite) and pushes up whatever the disk has that the bucket lacks
// (writes that had not synced before a crash). This server is the only
// writer, so there is nothing to merge: the local copy wins.
//
// What it gives up: a write in the last second before the disk is lost.
// A delete that had not synced before a crash comes back at the next start.
type mirror struct {
	dir   string // DATA_DIR; keys are paths relative to it, with "/"
	r     remote
	mu    sync.Mutex
	dirty map[string]bool
	kick  chan struct{}
	done  chan struct{}

	// For GET /api/mirror: when the bucket last matched the disk, and the
	// last error since then.
	synced  time.Time
	lastErr string
}

// remote is the bucket. Keys are relative paths such as
// "memory/0a1b2c3d4e5f6071.json".
type remote interface {
	put(ctx context.Context, key string, b []byte) error
	get(ctx context.Context, key string) ([]byte, error)
	del(ctx context.Context, key string) error
	list(ctx context.Context, prefix string) (map[string]int64, error) // key: size
}

// mirrored is what goes to the bucket: conversations, memory, settings,
// projects and the worker list (ADR 0010), nothing else. Not session.key (a restored Sprite logging everyone in again is
// cheaper than a signing key in a second place), not the TLS files, not
// half-written .tmp files. It also keeps a key read back from the bucket
// from naming any other path.
var mirrored = regexp.MustCompile(`^((conversations|projects)/[0-9a-f]{16}/[0-9a-f]{16}|(memory|settings|workers)/[0-9a-f]{16})\.json$`)

// syncDelay batches writes: a turn writes its conversation once, but a
// memory save in the same turn and a quick next turn land in one upload.
const syncDelay = time.Second

// workers is how many uploads or downloads run at once. Each takes about
// 0.2 to 0.3 s through the gateway, so one at a time a rebuilt Sprite with
// a few hundred files would take a minute to start.
const workers = 8

// each runs f on every key, workers at a time, and returns the keys it
// failed on with the last error.
func each(keys []string, f func(string) error) ([]string, error) {
	var (
		mu     sync.Mutex
		failed []string
		last   error
		wg     sync.WaitGroup
	)
	work := make(chan string)
	for range min(workers, len(keys)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range work {
				if err := f(k); err != nil {
					mu.Lock()
					failed, last = append(failed, k), err
					mu.Unlock()
				}
			}
		}()
	}
	for _, k := range keys {
		work <- k
	}
	close(work)
	wg.Wait()
	return failed, last
}

// newMirror returns nil (mirroring off) for an empty target. "file://dir"
// mirrors to a folder, for tests and local runs; anything else is the
// bucket's URL through the gateway.
func newMirror(dataDir, target string) *mirror {
	if target == "" {
		return nil
	}
	var r remote
	if d, ok := strings.CutPrefix(target, "file://"); ok {
		r = dirRemote(d)
	} else {
		r = &s3Remote{base: strings.TrimRight(target, "/"), http: &http.Client{Timeout: 30 * time.Second}}
	}
	return &mirror{dir: dataDir, r: r, dirty: map[string]bool{}, kick: make(chan struct{}, 1), done: make(chan struct{})}
}

// mark queues a file for upload, or for deletion if it is gone by then.
// Safe on a nil mirror, so the stores call it whether mirroring is on.
func (m *mirror) mark(path string) {
	if m == nil {
		return
	}
	rel, err := filepath.Rel(m.dir, path)
	if err != nil {
		return
	}
	key := filepath.ToSlash(rel)
	if !mirrored.MatchString(key) {
		return
	}
	m.mu.Lock()
	m.dirty[key] = true
	m.mu.Unlock()
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// run uploads dirty files until ctx ends, then flushes what is left.
func (m *mirror) run(ctx context.Context) {
	defer close(m.done)
	retry := time.NewTicker(30 * time.Second)
	defer retry.Stop()
	for {
		select {
		case <-ctx.Done():
			// The service is stopping (a deploy): push the last writes.
			fctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if n, err := m.flush(fctx); err != nil {
				log.Printf("mirror: final flush: %d left: %v", n, err)
			}
			cancel()
			return
		case <-m.kick:
			select {
			case <-time.After(syncDelay):
			case <-ctx.Done():
				continue
			}
		case <-retry.C:
		}
		if n, err := m.flush(ctx); err != nil {
			log.Printf("mirror: %d not synced, retrying: %v", n, err)
		}
	}
}

// wait blocks until run has made its final flush.
func (m *mirror) wait() {
	if m != nil {
		<-m.done
	}
}

// flush syncs every dirty file. Each is read when it is sent, so it goes up
// as it is now; a failure leaves it dirty for the next try. It returns how
// many are still dirty, and the last error.
func (m *mirror) flush(ctx context.Context) (int, error) {
	m.mu.Lock()
	keys := make([]string, 0, len(m.dirty))
	for k := range m.dirty {
		keys = append(keys, k)
	}
	m.dirty = map[string]bool{}
	m.mu.Unlock()

	failed, last := each(keys, func(k string) error { return m.sync(ctx, k) })
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range failed {
		m.dirty[k] = true
	}
	if last != nil {
		m.lastErr = last.Error()
	} else if len(m.dirty) == 0 {
		m.synced, m.lastErr = time.Now(), ""
	}
	return len(failed), last
}

// mirrorStatus is what the page shows in Settings.
type mirrorStatus struct {
	On      bool       `json:"on"`
	Synced  *time.Time `json:"synced,omitempty"` // last time nothing was waiting
	Pending int        `json:"pending"`          // files not yet uploaded
	// Failing, not the error itself: a network error carries the gateway
	// URL, and with it the connection ID, which the page must not see.
	Failing bool `json:"failing,omitempty"`
}

func (m *mirror) status() mirrorStatus {
	if m == nil {
		return mirrorStatus{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := mirrorStatus{On: true, Pending: len(m.dirty), Failing: m.lastErr != ""}
	if !m.synced.IsZero() {
		t := m.synced.UTC()
		st.Synced = &t
	}
	return st
}

func (m *mirror) sync(ctx context.Context, key string) error {
	b, err := os.ReadFile(filepath.Join(m.dir, filepath.FromSlash(key)))
	if errors.Is(err, os.ErrNotExist) {
		return m.r.del(ctx, key)
	}
	if err != nil {
		return err
	}
	return m.r.put(ctx, key, b)
}

// restore makes the disk and the bucket hold the same files before the
// server starts: it downloads what only the bucket has and uploads what only
// the disk has, or what differs in size (a write that never synced).
func (m *mirror) restore(ctx context.Context) error {
	if m == nil {
		return nil
	}
	have := map[string]int64{}
	for _, p := range []string{"conversations/", "memory/", "settings/", "projects/", "workers/"} {
		got, err := m.r.list(ctx, p)
		if err != nil {
			return fmt.Errorf("list %s: %w", p, err)
		}
		for k, n := range got {
			have[k] = n
		}
	}
	local := map[string]int64{}
	filepath.WalkDir(m.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(m.dir, p)
		if key := filepath.ToSlash(rel); mirrored.MatchString(key) {
			if info, err := d.Info(); err == nil {
				local[key] = info.Size()
			}
		}
		return nil
	})

	var need []string
	for k := range have {
		if _, ok := local[k]; !ok && mirrored.MatchString(k) {
			need = append(need, k)
		}
	}
	failed, err := each(need, func(k string) error {
		b, err := m.r.get(ctx, k)
		if err != nil {
			return fmt.Errorf("get %s: %w", k, err)
		}
		p := filepath.Join(m.dir, filepath.FromSlash(k))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		// A distinct temporary name per file: several run at once.
		if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
			return err
		}
		return os.Rename(p+".tmp", p)
	})
	if err != nil {
		return fmt.Errorf("%d of %d downloads failed: %w", len(failed), len(need), err)
	}
	down, up := len(need), 0
	for k, n := range local {
		if rn, ok := have[k]; !ok || rn != n {
			m.mark(filepath.Join(m.dir, filepath.FromSlash(k)))
			up++
		}
	}
	log.Printf("mirror: %d in the bucket, %d on disk; downloaded %d, uploading %d", len(have), len(local), down, up)
	if up == 0 {
		m.mu.Lock()
		m.synced = time.Now()
		m.mu.Unlock()
	}
	return nil
}

// dirRemote is a folder standing in for the bucket.
type dirRemote string

func (d dirRemote) file(key string) string { return filepath.Join(string(d), filepath.FromSlash(key)) }

func (d dirRemote) put(_ context.Context, key string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(d.file(key)), 0o700); err != nil {
		return err
	}
	return os.WriteFile(d.file(key), b, 0o600)
}

func (d dirRemote) get(_ context.Context, key string) ([]byte, error) {
	return os.ReadFile(d.file(key))
}

func (d dirRemote) del(_ context.Context, key string) error {
	if err := os.Remove(d.file(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (d dirRemote) list(_ context.Context, prefix string) (map[string]int64, error) {
	out := map[string]int64{}
	err := filepath.WalkDir(string(d), func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if e.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(string(d), p)
		if k := filepath.ToSlash(rel); strings.HasPrefix(k, prefix) {
			info, err := e.Info()
			if err != nil {
				return err
			}
			out[k] = info.Size()
		}
		return nil
	})
	return out, err
}

// s3Remote speaks the S3 API to a bucket URL, path style
// (<base>/<key>). Through the Sprites gateway the request is unsigned: the
// gateway holds the Tigris keys and signs it.
type s3Remote struct {
	base string
	http *http.Client
}

func (s *s3Remote) do(ctx context.Context, method, u string, body []byte) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := s.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return nil, res.StatusCode, err
	}
	if res.StatusCode/100 != 2 && !(method == http.MethodDelete && res.StatusCode == http.StatusNotFound) {
		msg := string(b)
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return nil, res.StatusCode, fmt.Errorf("%s %s: %s: %s", method, u[len(s.base):], res.Status, msg)
	}
	return b, res.StatusCode, nil
}

func (s *s3Remote) url(key string) string {
	return s.base + "/" + (&url.URL{Path: key}).EscapedPath()
}

func (s *s3Remote) put(ctx context.Context, key string, b []byte) error {
	_, _, err := s.do(ctx, http.MethodPut, s.url(key), b)
	return err
}

func (s *s3Remote) get(ctx context.Context, key string) ([]byte, error) {
	b, _, err := s.do(ctx, http.MethodGet, s.url(key), nil)
	return b, err
}

func (s *s3Remote) del(ctx context.Context, key string) error {
	_, _, err := s.do(ctx, http.MethodDelete, s.url(key), nil)
	return err
}

func (s *s3Remote) list(ctx context.Context, prefix string) (map[string]int64, error) {
	out := map[string]int64{}
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		// No slash before the query: the Sprites gateway refuses "<bucket>/?".
		b, _, err := s.do(ctx, http.MethodGet, s.base+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		var r struct {
			Contents []struct {
				Key  string
				Size int64
			}
			IsTruncated           bool
			NextContinuationToken string
		}
		if err := xml.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("list: %w", err)
		}
		for _, c := range r.Contents {
			out[c.Key] = c.Size
		}
		if !r.IsTruncated || r.NextContinuationToken == "" {
			return out, nil
		}
		token = r.NextContinuationToken
	}
}
