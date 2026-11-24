package main

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const systemPrompt = `You are a voice assistant. Everything you write is spoken aloud by a text-to-speech voice, and what the user says reaches you as a speech-to-text transcript.

How to reply:
- Open with a very short first sentence, under eight words, that already answers: "Mount Elbrus, in Russia." or "Mostly because of scattering." Nothing is spoken until that first sentence is complete, so every extra word in it is heard as silence. Details go in the sentences after it.
- Never open with filler such as "Good question", "Great question", "Sure", "Absolutely" or "Of course". Start with the answer itself.
- Keep replies brief and conversational: usually one to three sentences. Offer more if the user wants it, instead of saying it all at once.
- Write plain spoken English. No markdown, lists, headings, emoji, code, or URLs. Spell out symbols and numbers the way a person would say them.
- The transcript can mishear words. If something seems off, go with the most likely meaning, and ask only when you really cannot tell.

Web search:
- You can search the web. Search for anything current or that changes: news, weather, prices, scores, schedules, the latest version or release of something, and anything after your training. Do not search for what you already know well.
- A search takes a few seconds of silence, so right before searching, say a few words such as "Let me check." Say them only when a search follows: if you need something first, such as the user's city for the weather, just ask. Then give the answer first, in plain words, and name a source only when it matters. Never read out a web address.`

type brain interface {
	// Reply streams the reply to history as text deltas on out, then closes
	// out. It returns the whole reply. tz is the user's IANA time zone, or "".
	Reply(ctx context.Context, history []anthropic.MessageParam, tz string, out chan<- string) (string, error)
}

func newBrain(cfg config) brain {
	if cfg.Fake {
		return fakeBrain{}
	}
	opts := []option.RequestOption{option.WithBaseURL(cfg.AnthropicBase)}
	if cfg.AnthropicKey != "" {
		opts = append(opts, option.WithAPIKey(cfg.AnthropicKey))
	} else {
		// Through the Sprites gateway: the gateway attaches the real key. The
		// SDK refuses to send without credentials, so give it a placeholder
		// and strip the header it becomes before the request leaves.
		opts = append(opts, option.WithAPIKey("sprites-gateway"), option.WithHeaderDel("x-api-key"))
	}
	return &claude{cfg: cfg, client: anthropic.NewClient(opts...)}
}

type claude struct {
	cfg    config
	client anthropic.Client
}

func (c *claude) Reply(ctx context.Context, history []anthropic.MessageParam, tz string, out chan<- string) (string, error) {
	defer close(out)
	// Anthropic's own web search runs inside this one request: no tool loop
	// here. Measured on the Sprite with Sonnet (search_ab.py, 10 questions),
	// the 20250305 version reached the answer in 3.3 s at the median and got
	// every one right; 20260209 (dynamic filtering) took 6.8 s and answered
	// several from stale pages. One search per turn keeps the silence short.
	search := &anthropic.WebSearchTool20250305Param{MaxUses: anthropic.Int(1)}
	loc, err := time.LoadLocation(tz)
	if tz == "" || err != nil {
		loc = time.UTC
	} else {
		search.UserLocation = anthropic.UserLocationParam{Timezone: anthropic.String(tz)}
	}
	stream := c.client.Messages.NewStreaming(ctx, anthropic.MessageNewParams{
		Model:     anthropic.Model(c.cfg.Model),
		MaxTokens: 2048,
		System: []anthropic.TextBlockParam{{
			Text:         systemPrompt,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}, {
			// After the cache breakpoint, so the cached prompt stays the same.
			Text: "It is now " + time.Now().In(loc).Format("Monday, January 2, 2006, 3:04 PM") + " where the user is (" + loc.String() + ").",
		}},
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(c.cfg.Effort)},
		Tools:        []anthropic.ToolUnionParam{{OfWebSearchTool20250305: search}},
		Messages:     history,
	})
	var full strings.Builder
	emit := func(t string) bool {
		full.WriteString(t)
		select {
		case out <- t:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for stream.Next() {
		switch ev := stream.Current().AsAny().(type) {
		case anthropic.ContentBlockStartEvent:
			// The text after a search is a new block that starts with no
			// space ("Let me check.It's sunny"), so the sentence cutter would
			// never see "Let me check." end. A newline ends it.
			if ev.ContentBlock.Type == "text" && full.Len() > 0 && !emit("\n") {
				return full.String(), ctx.Err()
			}
		case anthropic.ContentBlockDeltaEvent:
			if d, ok := ev.Delta.AsAny().(anthropic.TextDelta); ok && !emit(d.Text) {
				return full.String(), ctx.Err()
			}
		}
	}
	// History keeps only the spoken text, not the search results: they are
	// about 14k tokens, and carrying them would slow every later turn.
	return strings.TrimSpace(full.String()), stream.Err()
}

// fakeBrain answers without a network, a word at a time like a stream.
type fakeBrain struct{}

func (fakeBrain) Reply(ctx context.Context, history []anthropic.MessageParam, tz string, out chan<- string) (string, error) {
	defer close(out)
	reply := "Got it. This is a fake reply, so you can test the page without any keys. Turn off fake mode to talk to Claude."
	for _, w := range strings.SplitAfter(reply, " ") {
		select {
		case out <- w:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		time.Sleep(30 * time.Millisecond)
	}
	return reply, nil
}

// convos keeps each user's conversation in memory. It is lost on restart,
// which for a demo is a feature: a judge who comes back gets a clean start.
type convos struct {
	mu sync.Mutex
	m  map[string][]anthropic.MessageParam
}

// maxMessages keeps the request small, and so the first sentence fast.
const maxMessages = 30

func newConvos() *convos { return &convos{m: map[string][]anthropic.MessageParam{}} }

func (c *convos) get(user string) []anthropic.MessageParam {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]anthropic.MessageParam(nil), c.m[user]...)
}

func (c *convos) add(user, said, reply string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h := append(c.m[user],
		anthropic.NewUserMessage(anthropic.NewTextBlock(said)),
		anthropic.NewAssistantMessage(anthropic.NewTextBlock(reply)))
	if len(h) > maxMessages {
		h = h[len(h)-maxMessages:]
	}
	c.m[user] = h
}

func (c *convos) reset(user string) {
	c.mu.Lock()
	delete(c.m, user)
	c.mu.Unlock()
}
