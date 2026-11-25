package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientErrorLogsAndLimits(t *testing.T) {
	var buf bytes.Buffer
	orig := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(orig)
	a := &app{pageErrs: newPageErrors()}
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	a.pageErrs.now = func() time.Time { return now }
	send := func(body string) int {
		w := httptest.NewRecorder()
		a.clientError(w, httptest.NewRequest("POST", "/api/clienterror", strings.NewReader(body)), "judge")
		return w.Code
	}
	if c := send(`{"message":"ReferenceError: x\nis not defined","source":"/app.js","line":7,"stack":"a\nb\nc\nd\ne\nf","page":"#/c/1"}`); c != http.StatusNoContent {
		t.Fatalf("status %d", c)
	}
	got := buf.String()
	for _, want := range []string{"judge: page error: ReferenceError: x is not defined at /app.js:7:0", `on "#/c/1"`, "stack: a | b | c | d"} {
		if !strings.Contains(got, want) {
			t.Errorf("log %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "| e") || strings.Count(got, "\n") != 1 {
		t.Errorf("expected one line with four frames: %q", got)
	}
	if c := send(`not json`); c != http.StatusBadRequest {
		t.Errorf("bad body: status %d", c)
	}
	buf.Reset()
	for i := 0; i < pageErrorsPerHour+5; i++ {
		send(`{"message":"m"}`)
	}
	if n := strings.Count(buf.String(), "page error"); n != pageErrorsPerHour-1 {
		t.Errorf("logged %d lines in the hour, want %d", n, pageErrorsPerHour-1)
	}
	now = now.Add(time.Hour + time.Second)
	buf.Reset()
	send(`{"message":"later"}`)
	if !strings.Contains(buf.String(), "later") {
		t.Error("the limit did not reset after an hour")
	}
}
