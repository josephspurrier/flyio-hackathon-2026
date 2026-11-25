package worker

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

// A Sprite pauses about 30 seconds after its last activity, and neither a
// service nor the work it does counts: commands, model calls and git
// traffic froze mid-ticket (a go get "timed out" because the machine was
// suspended under it), and the run went on only when something next
// touched the Sprite. The Sprite's Tasks API is the documented way to stay
// up: a named task with an expiry is a hold, and while one is live the
// Sprite runs. Hold takes one for as long as ctx lives, refreshing a short
// expiry so a crashed holder lets the Sprite sleep within a minute.
// (docs.fly.io/sprites/keeping-sprites-running)
//
// A live process is not a working one: a model call that hangs would keep
// refreshing, and the Sprite awake and billed, for as long as it hung. So
// a refresh also asks alive (when given), which the worker answers from
// its progress (Progress, Busy); a run that has gone quiet lets its task
// lapse, and one that picks up again takes it back at the next tick.

// TaskSock is the Sprite's management socket. Off a Sprite it is missing
// and Hold does nothing.
var TaskSock = "/.sprite/api.sock"

// holdEvery is well inside holdExpire, so two refreshes can fail before a
// working run's task lapses.
const (
	holdExpire = "1m"
	holdEvery  = 20 * time.Second
)

// quiet is how long a run may go without an event or a running command
// before its hold lapses. Above a slow model call (one long answer), well
// below what a hang would cost.
const quiet = 3 * time.Minute

var (
	lastProgress atomic.Int64 // unix nanoseconds of the last sign of work
	busy         atomic.Int32 // commands and model calls running, each under its own time limit
)

// Progress marks a sign of work: an event, a model answer.
func Progress() { lastProgress.Store(time.Now().UnixNano()) }

// Busy marks a command running until the returned func is called.
func Busy() func() {
	busy.Add(1)
	return func() { busy.Add(-1); Progress() }
}

// Working reports whether the run is making progress: a command is
// running, or there was a sign of work within quiet.
func Working() bool {
	return busy.Load() > 0 || time.Since(time.Unix(0, lastProgress.Load())) < quiet
}

// Hold keeps the Sprite awake until ctx ends, under the task name given,
// refreshing only while alive (nil: always) says so.
func Hold(ctx context.Context, name string, alive func() bool) {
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
				if alive == nil || alive() {
					call(ctx, "POST", "/v1/tasks", body)
				}
			}
		}
	}()
}
