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
- The transcript can mishear words. If something seems off, go with the most likely meaning, and ask only when you really cannot tell.`

type brain interface {
	// Reply streams the reply to history as text deltas on out, then closes
	// out. It returns the whole reply.
	Reply(ctx context.Context, history []anthropic.MessageParam, out chan<- string) (string, error)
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

func (c *claude) Reply(ctx context.Context, history []anthropic.MessageParam, out chan<- string) (string, error) {
	defer close(out)
	stream := c.client.Messages.NewStreaming(ctx, anthropic.MessageNewParams{
		Model:     anthropic.Model(c.cfg.Model),
		MaxTokens: 2048,
		System: []anthropic.TextBlockParam{{
			Text:         systemPrompt,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}},
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(c.cfg.Effort)},
		Messages:     history,
	})
	var full strings.Builder
	for stream.Next() {
		ev, ok := stream.Current().AsAny().(anthropic.ContentBlockDeltaEvent)
		if !ok {
			continue
		}
		if d, ok := ev.Delta.AsAny().(anthropic.TextDelta); ok {
			full.WriteString(d.Text)
			select {
			case out <- d.Text:
			case <-ctx.Done():
				return full.String(), ctx.Err()
			}
		}
	}
	return full.String(), stream.Err()
}

// fakeBrain answers without a network, a word at a time like a stream.
type fakeBrain struct{}

func (fakeBrain) Reply(ctx context.Context, history []anthropic.MessageParam, out chan<- string) (string, error) {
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
