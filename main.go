// Command voice serves Sprite Agent, a browser voice and chat agent: the page listens with Silero VAD,
// posts each finished utterance here as a WAV, and this server transcribes it
// (Deepgram), writes a reply (Claude), and speaks it (Deepgram) sentence by
// sentence. On a Fly.io Sprite, Deepgram and Claude are reached through the
// Sprites connector gateway, so this process never holds either API key.
package main

import (
	"context"
	"crypto/tls"
	"embed"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

//go:embed web
var webFS embed.FS

func main() {
	cfg := loadConfig()

	stt, tts := newSpeech(cfg)
	brain := newBrain(cfg)
	auth := newAuth(cfg)
	app := &app{cfg: cfg, auth: auth, stt: stt, tts: tts, brain: brain, store: newStore(cfg.DataDir), mem: newMemories(cfg.DataDir), pageErrs: newPageErrors()}

	// MIRROR_URL copies conversations and memory to a bucket in the
	// background (see mirror.go). It is pulled from before serving, so a
	// rebuilt Sprite starts with everyone's data.
	mirror := newMirror(cfg.DataDir, os.Getenv("MIRROR_URL"))
	// A failed pull still serves: the judges reaching the page matters more,
	// and uploads only add or replace files, so the bucket keeps what it had.
	if err := mirror.restore(context.Background()); err != nil {
		log.Printf("mirror: restore failed, serving from disk: %v", err)
	}
	app.store.mirror, app.mem.mirror = mirror, mirror
	app.projects = newProjectStore(cfg.DataDir)
	app.projects.mirror = mirror
	ld := newLeader(cfg, app.projects)
	app.leader = ld
	if app.workers = newDrivers(cfg, app.projects, ld); app.workers != nil {
		app.workers.mirror, ld.workers = mirror, app.workers
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           app.routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if mirror != nil {
		go mirror.run(ctx)
		defer mirror.wait()
	}
	if app.workers != nil {
		go app.workers.run(ctx)
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()

	// TLS=self serves HTTPS with a self-signed certificate, for testing from
	// another computer on the network (the mic needs a secure origin).
	var err error
	if os.Getenv("TLS") == "self" {
		cert, cerr := selfSignedCert(cfg.DataDir)
		if cerr != nil {
			log.Fatalf("self-signed certificate: %v", cerr)
		}
		srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
		log.Printf("listening on https://%s (self-signed; fake=%v, model=%s, users=%d)", cfg.Addr, cfg.Fake, cfg.Model, len(cfg.Users))
		err = srv.ListenAndServeTLS("", "")
	} else {
		log.Printf("listening on %s (fake=%v, model=%s, users=%d)", cfg.Addr, cfg.Fake, cfg.Model, len(cfg.Users))
		err = srv.ListenAndServe()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
