package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/josephspurrier/flyio-hackathon-2026/worker"
)

// spritesAPI is what the hub needs from the Sprites API to run workers
// (ADR 0010). spritesHTTP is the real one; localSprites runs workers as
// goroutines over folders, for FAKE=1 and the tests.
type spritesAPI interface {
	create(ctx context.Context, name string) error
	destroy(ctx context.Context, name string) error
	// upload writes a file of any size (the worker binary). write is for
	// small files and is atomic: the reader never sees half of one.
	upload(ctx context.Context, name, path string, data []byte, mode string) error
	write(ctx context.Context, name, path string, data []byte, mode string) error
	// read returns the file from byte offset on; nothing if it is missing
	// or no longer than offset.
	read(ctx context.Context, name, path string, offset int64) ([]byte, error)
	service(ctx context.Context, name string, s serviceSpec) error
	start(ctx context.Context, name, svc string) error
	stop(ctx context.Context, name, svc string) error
}

type serviceSpec struct {
	Name string            `json:"-"`
	Cmd  string            `json:"cmd"`
	Args []string          `json:"args"`
	Dir  string            `json:"dir,omitempty"`
	Env  map[string]string `json:"env,omitempty"`
	// Needs is required by the API even when empty.
	Needs []string `json:"needs"`
}

type spritesHTTP struct {
	base  string
	token string
	http  *http.Client
}

func newSpritesHTTP(tokenFile string) (*spritesHTTP, error) {
	b, err := os.ReadFile(tokenFile)
	if err != nil {
		return nil, err
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return nil, errors.New("empty Sprites token file")
	}
	return &spritesHTTP{base: "https://api.sprites.dev/v1/sprites", token: t, http: &http.Client{}}, nil
}

// do sends a request and returns the body. Routes that stream (service
// start and stop, exec) answer with their status at once and then keep
// the body open, so stream returns after the headers.
func (s *spritesHTTP) do(ctx context.Context, method, u string, body io.Reader, ctype string, hdr map[string]string, stream bool) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if stream && resp.StatusCode < 300 {
		// Read what is there already (the first events), then let go.
		b := make([]byte, 4096)
		n, _ := resp.Body.Read(b)
		return b[:n], resp.StatusCode, nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	return b, resp.StatusCode, err
}

func check(b []byte, code int, err error, what string, ok ...int) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	for _, c := range ok {
		if code == c {
			return nil
		}
	}
	return fmt.Errorf("%s: HTTP %d: %s", what, code, clipBytes(b, 200))
}

func clipBytes(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return strings.TrimSpace(string(b))
}

func (s *spritesHTTP) create(ctx context.Context, name string) error {
	body, _ := json.Marshal(map[string]string{"name": name})
	b, code, err := s.do(ctx, "POST", s.base, bytes.NewReader(body), "application/json", nil, false)
	return check(b, code, err, "create "+name, 200, 201, 409)
}

func (s *spritesHTTP) destroy(ctx context.Context, name string) error {
	b, code, err := s.do(ctx, "DELETE", s.base+"/"+name, nil, "", nil, false)
	return check(b, code, err, "delete "+name, 200, 204, 404)
}

// upload goes through exec with the file on stdin: fs/write refuses bodies
// over about 1.5 MB (413), and the worker binary is about 10 MB. Measured
// 2026-11-24: 9 MB through exec in 0.11 s.
func (s *spritesHTTP) upload(ctx context.Context, name, path string, data []byte, mode string) error {
	q := url.Values{}
	script := fmt.Sprintf(`mkdir -p "$(dirname %[1]s)" && cat > %[1]s.part && chmod %[2]s %[1]s.part && mv %[1]s.part %[1]s`, shq(path), mode)
	for _, a := range []string{"sh", "-c", script} {
		q.Add("cmd", a)
	}
	q.Set("stdin", "true")
	b, code, err := s.do(ctx, "POST", s.base+"/"+name+"/exec?"+q.Encode(), bytes.NewReader(data), "application/octet-stream", nil, false)
	if err := check(b, code, err, "upload "+path, 200); err != nil {
		return err
	}
	// exec answers 200 whatever the command did: check the size landed.
	got, err := s.read(ctx, name, path, int64(len(data)-1))
	if err != nil || len(got) != 1 {
		return fmt.Errorf("upload %s: the file is not all there (%v)", path, err)
	}
	return nil
}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (s *spritesHTTP) write(ctx context.Context, name, path string, data []byte, mode string) error {
	tmp := path + ".tmp"
	q := url.Values{"path": {tmp}, "mkdir": {"true"}, "mode": {mode}}
	b, code, err := s.do(ctx, "PUT", s.base+"/"+name+"/fs/write?"+q.Encode(), bytes.NewReader(data), "application/octet-stream", nil, false)
	if err := check(b, code, err, "write "+path, 200, 201); err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"source": tmp, "dest": path})
	b, code, err = s.do(ctx, "POST", s.base+"/"+name+"/fs/rename", bytes.NewReader(body), "application/json", nil, false)
	return check(b, code, err, "rename "+path, 200, 201, 204)
}

func (s *spritesHTTP) read(ctx context.Context, name, path string, offset int64) ([]byte, error) {
	q := url.Values{"path": {path}}
	hdr := map[string]string{}
	if offset > 0 {
		hdr["Range"] = fmt.Sprintf("bytes=%d-", offset)
	}
	b, code, err := s.do(ctx, "GET", s.base+"/"+name+"/fs/read?"+q.Encode(), nil, "", hdr, false)
	if err != nil {
		return nil, err
	}
	switch {
	case code == 404 || code == 416:
		return nil, nil
	case code == 200 && offset > 0:
		// A server that ignored the range sent the whole file.
		if int64(len(b)) <= offset {
			return nil, nil
		}
		return b[offset:], nil
	case code == 200 || code == 206:
		return b, nil
	}
	return nil, fmt.Errorf("read %s: HTTP %d: %s", path, code, clipBytes(b, 200))
}

func (s *spritesHTTP) service(ctx context.Context, name string, svc serviceSpec) error {
	body, _ := json.Marshal(svc)
	b, code, err := s.do(ctx, "PUT", s.base+"/"+name+"/services/"+svc.Name, bytes.NewReader(body), "application/json", nil, true)
	return check(b, code, err, "service "+svc.Name, 200, 201)
}

func (s *spritesHTTP) start(ctx context.Context, name, svc string) error {
	b, code, err := s.do(ctx, "POST", s.base+"/"+name+"/services/"+svc+"/start", nil, "", nil, true)
	return check(b, code, err, "start "+svc, 200, 201, 204)
}

func (s *spritesHTTP) stop(ctx context.Context, name, svc string) error {
	b, code, err := s.do(ctx, "POST", s.base+"/"+name+"/services/"+svc+"/stop", nil, "", nil, true)
	return check(b, code, err, "stop "+svc, 200, 201, 204, 404)
}

// localSprites keeps each "Sprite" as a folder and runs its worker service
// as a goroutine with the scripted model. Paths map under the folder, so
// /home/sprite/w is <root>/<name>/home/sprite/w.
type localSprites struct {
	root string
	mu   sync.Mutex
	svcs map[string]serviceSpec
	run  map[string]context.CancelFunc
	done map[string]chan struct{}
}

func newLocalSprites(root string) *localSprites {
	return &localSprites{root: root, svcs: map[string]serviceSpec{}, run: map[string]context.CancelFunc{}, done: map[string]chan struct{}{}}
}

func (l *localSprites) file(name, p string) string {
	return filepath.Join(l.root, name, filepath.FromSlash(p))
}

func (l *localSprites) create(_ context.Context, name string) error {
	return os.MkdirAll(filepath.Join(l.root, name), 0o700)
}

func (l *localSprites) destroy(ctx context.Context, name string) error {
	l.stop(ctx, name, "worker")
	return os.RemoveAll(filepath.Join(l.root, name))
}

func (l *localSprites) upload(ctx context.Context, name, p string, data []byte, mode string) error {
	return l.write(ctx, name, p, data, mode)
}

func (l *localSprites) write(_ context.Context, name, p string, data []byte, _ string) error {
	f := l.file(name, p)
	os.MkdirAll(filepath.Dir(f), 0o700)
	if err := os.WriteFile(f+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(f+".tmp", f)
}

func (l *localSprites) read(_ context.Context, name, p string, offset int64) ([]byte, error) {
	b, err := os.ReadFile(l.file(name, p))
	if errors.Is(err, os.ErrNotExist) || int64(len(b)) <= offset {
		return nil, nil
	}
	return b[offset:], err
}

func (l *localSprites) service(ctx context.Context, name string, s serviceSpec) error {
	l.mu.Lock()
	l.svcs[name] = s
	l.mu.Unlock()
	return l.start(ctx, name, s.Name)
}

func (l *localSprites) start(_ context.Context, name, _ string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.svcs[name]
	if !ok {
		return errors.New("no such service")
	}
	if l.run[name] != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	l.run[name], l.done[name] = cancel, done
	cfg := worker.Config{Dir: l.file(name, s.Env["WORK_DIR"]), RepoURL: s.Env["REPO_URL"], Fake: true, Out: io.Discard, Poll: 200 * time.Millisecond}
	go func() { worker.Run(ctx, cfg); close(done) }()
	return nil
}

func (l *localSprites) stop(_ context.Context, name, _ string) error {
	l.mu.Lock()
	cancel, done := l.run[name], l.done[name]
	delete(l.run, name)
	l.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	return nil
}
