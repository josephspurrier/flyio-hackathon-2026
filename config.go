package main

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type config struct {
	Addr string

	// Fake swaps Deepgram and Claude for local stand-ins, so the page, login
	// and audio path can be worked on with no keys and no network.
	Fake bool

	// DeepgramBase is https://api.deepgram.com locally, or the connector's
	// gateway base URL on a Sprite. DeepgramKey is only needed locally: the
	// gateway adds the credential itself and the Sprite never sees it.
	DeepgramBase string
	DeepgramKey  string
	STTModel     string
	TTSVoice     string
	// TTSSpeed is Deepgram's speaking rate (0.7 to 1.5). Faster speech keeps
	// replies short to listen to; pitch stays natural, unlike speeding up
	// playback in the browser.
	TTSSpeed string

	// AnthropicBase and AnthropicKey follow the same rule as Deepgram's.
	AnthropicBase string
	AnthropicKey  string
	Model         string
	Effort        string

	// Users are the judges' logins, "name:password" pairs separated by commas
	// or newlines. Kept in an environment variable or a file outside the
	// repo, never committed.
	Users map[string]string

	// SessionKey signs login cookies. Persisted to DataDir so a Sprite that
	// cold-boots (which restarts this process) does not log everyone out.
	SessionKey []byte

	// Workers (ADR 0010). Without SPRITES_TOKEN_FILE (and not FAKE) the
	// projects board works but no workers can be added.
	SpritesTokenFile string
	GithubTokenFile  string
	WorkerRepo       string
	WorkerBin        string
	WorkerModel      string
	WorkerEffort     string
	DataDir          string

	// TurnLimit caps turns per user per day: every turn spends Deepgram and
	// Anthropic credit, and the link is handed to people outside the account.
	TurnLimit int
}

func loadConfig() config {
	c := config{
		Addr:          env("ADDR", ":8080"),
		Fake:          env("FAKE", "") == "1",
		DeepgramBase:  strings.TrimRight(env("DEEPGRAM_BASE", "https://api.deepgram.com"), "/"),
		DeepgramKey:   os.Getenv("DEEPGRAM_API_KEY"),
		STTModel:      env("STT_MODEL", "nova-3"),
		TTSVoice:      env("TTS_VOICE", "aura-2-thalia-en"),
		TTSSpeed:      env("TTS_SPEED", "1.35"),
		AnthropicBase: strings.TrimRight(env("ANTHROPIC_BASE", "https://api.anthropic.com"), "/"),
		AnthropicKey:  os.Getenv("ANTHROPIC_API_KEY"),
		// Sonnet by default, at low effort: a voice turn waits on the first
		// sentence, so time to first text is most of the latency. Measured on
		// the Sprite, Opus 5.5 at low effort took 4.7 to 5 s to first audio,
		// Haiku about 2. MODEL=claude-haiku-5-5 is the faster choice.
		Model:     env("MODEL", "claude-sonnet-5-5"),
		Effort:    env("EFFORT", "low"),
		DataDir:   env("DATA_DIR", "data"),
		TurnLimit: envInt("TURN_LIMIT", 200),

		SpritesTokenFile: os.Getenv("SPRITES_TOKEN_FILE"),
		GithubTokenFile:  os.Getenv("GITHUB_TOKEN_FILE"),
		WorkerRepo:       env("WORKER_REPO", "josephspurrier/flyio-hackathon-worker-repo"),
		WorkerBin:        env("WORKER_BIN", "worker"),
		// Sonnet at medium: a worker writes code unattended, where getting
		// it right matters more than the seconds a voice turn counts.
		WorkerModel:  env("WORKER_MODEL", "claude-sonnet-5-5"),
		WorkerEffort: env("WORKER_EFFORT", "medium"),
	}

	users := os.Getenv("USERS")
	if f := os.Getenv("USERS_FILE"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			log.Fatalf("USERS_FILE: %v", err)
		}
		users = string(b)
	}
	c.Users = parseUsers(users)
	if len(c.Users) == 0 {
		log.Fatal("no logins: set USERS=\"name:password,...\" or USERS_FILE")
	}

	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		log.Fatal(err)
	}
	c.SessionKey = sessionKey(c.DataDir)
	return c
}

func parseUsers(s string) map[string]string {
	out := map[string]string{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }) {
		name, pass, ok := strings.Cut(strings.TrimSpace(f), ":")
		if ok && name != "" && pass != "" {
			out[name] = pass
		}
	}
	return out
}

func sessionKey(dir string) []byte {
	if k := os.Getenv("SESSION_KEY"); k != "" {
		return []byte(k)
	}
	path := filepath.Join(dir, "session.key")
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		return b
	}
	b := make([]byte, 32)
	rand.Read(b)
	key := []byte(hex.EncodeToString(b))
	if err := os.WriteFile(path, key, 0o600); err != nil {
		log.Fatalf("session key: %v", err)
	}
	return key
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return def
}
