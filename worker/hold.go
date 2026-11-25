package worker

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

// A Sprite pauses about 30 seconds after its last activity, and neither a
// service nor the work it does counts: commands, model calls and git
// traffic froze mid-ticket (a go get "timed out" because the machine was
// suspended under it), and the run went on only when something next
// touched the Sprite. The Sprite's Tasks API is the documented way to stay
// up: a named task with an expiry is a hold, and while one is live the
// Sprite runs. Hold takes one for as long as ctx lives, refreshing a short
// expiry so a crashed holder lets the Sprite sleep within minutes.
// (docs.fly.io/sprites/keeping-sprites-running)

// TaskSock is the Sprite's management socket. Off a Sprite it is missing
// and Hold does nothing.
var TaskSock = "/.sprite/api.sock"

const (
	holdExpire = "5m"
	holdEvery  = time.Minute
)

// Hold keeps the Sprite awake until ctx ends, under the task name given.
func Hold(ctx context.Context, name string) {
	if _, err := os.Stat(TaskSock); err != nil {
		return
	}
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", TaskSock)
		},
	}}
	call := func(ctx context.Context, method, path string, body []byte) error {
		req, err := http.NewRequestWithContext(ctx, method, "http://sprite"+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode >= 300 {
			return fmt.Errorf("%s %s: %s", method, path, res.Status)
		}
		return nil
	}
	body := []byte(fmt.Sprintf(`{"name":%q,"expire":%q}`, name, holdExpire))
	// POST creates the task or refreshes it; repeated, it is the heartbeat.
	call(ctx, "POST", "/v1/tasks", body)
	go func() {
		t := time.NewTicker(holdEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				call(end, "DELETE", "/v1/tasks/"+name, nil)
				cancel()
				return
			case <-t.C:
				call(ctx, "POST", "/v1/tasks", body)
			}
		}
	}()
}
