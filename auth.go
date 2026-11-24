package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cookieName  = "session"
	sessionLife = 14 * 24 * time.Hour

	// Failed logins allowed per client address per window, so a shared
	// password handed to judges cannot be guessed by hammering the form.
	maxFailures   = 10
	failureWindow = 15 * time.Minute
)

type auth struct {
	cfg config

	mu       sync.Mutex
	failures map[string][]time.Time
	turns    map[string]dayCount
}

type dayCount struct {
	day string
	n   int
}

func newAuth(cfg config) *auth {
	return &auth{cfg: cfg, failures: map[string][]time.Time{}, turns: map[string]dayCount{}}
}

// check compares against every login in constant time per entry, so timing
// does not reveal which names exist.
func (a *auth) check(name, pass string) bool {
	ok := false
	for n, p := range a.cfg.Users {
		nm := subtle.ConstantTimeCompare([]byte(n), []byte(name))
		pm := subtle.ConstantTimeCompare([]byte(p), []byte(pass))
		if nm&pm == 1 {
			ok = true
		}
	}
	return ok
}

func (a *auth) sign(payload string) string {
	m := hmac.New(sha256.New, a.cfg.SessionKey)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// The cookie is "name|expiry|signature". Nothing is stored server-side, so a
// restart keeps everyone logged in as long as the session key survives.
func (a *auth) issue(w http.ResponseWriter, r *http.Request, name string) {
	payload := name + "|" + strconv.FormatInt(time.Now().Add(sessionLife).Unix(), 10)
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + a.sign(payload),
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPS(r),
		// Strict: the API is only ever called by this page, so no cross-site
		// request needs the cookie, and that closes off CSRF on /api/*.
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionLife.Seconds()),
	})
}

func (a *auth) user(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	enc, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return ""
	}
	payload := string(raw)
	if !hmac.Equal([]byte(sig), []byte(a.sign(payload))) {
		return ""
	}
	name, exp, ok := strings.Cut(payload, "|")
	if !ok {
		return ""
	}
	t, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || time.Now().Unix() > t {
		return ""
	}
	// A login removed from USERS stops working at once, cookie or not.
	if _, ok := a.cfg.Users[name]; !ok {
		return ""
	}
	return name
}

func (a *auth) clear(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: isHTTPS(r)})
}

func (a *auth) blocked(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cut := time.Now().Add(-failureWindow)
	kept := a.failures[ip][:0]
	for _, t := range a.failures[ip] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	a.failures[ip] = kept
	return len(kept) >= maxFailures
}

func (a *auth) fail(ip string) {
	a.mu.Lock()
	a.failures[ip] = append(a.failures[ip], time.Now())
	a.mu.Unlock()
}

// spend counts one turn against the user's daily limit.
func (a *auth) spend(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	day := time.Now().UTC().Format("2006-01-02")
	c := a.turns[name]
	if c.day != day {
		c = dayCount{day: day}
	}
	if c.n >= a.cfg.TurnLimit {
		return false
	}
	c.n++
	a.turns[name] = c
	return true
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func clientIP(r *http.Request) string {
	// The last entry is the one the Sprite proxy appended; earlier ones come
	// from the client and could be anything, which would dodge the login
	// failure limit.
	if f := r.Header.Get("X-Forwarded-For"); f != "" {
		parts := strings.Split(f, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
