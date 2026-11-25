// Command worker runs on a worker Sprite as the service "worker" (ADR
// 0010). The hub sets it up and sets its environment; see worker/.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/josephspurrier/flyio-hackathon-2026/worker"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	home, _ := os.UserHomeDir()
	worker.Run(ctx, worker.Config{
		Dir:           env("WORK_DIR", home+"/w"),
		RepoURL:       os.Getenv("REPO_URL"),
		TokenFile:     os.Getenv("GITHUB_TOKEN_FILE"),
		AnthropicBase: env("ANTHROPIC_BASE", "https://api.anthropic.com"),
		AnthropicKey:  os.Getenv("ANTHROPIC_API_KEY"),
		Model:         env("MODEL", "claude-sonnet-5-5"),
		Effort:        os.Getenv("EFFORT"),
		Fake:          os.Getenv("FAKE") == "1",
	})
}
