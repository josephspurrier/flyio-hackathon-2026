package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/josephspurrier/flyio-hackathon-2026/worker"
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
- A search takes a few seconds of silence, so right before searching, say a few words such as "Let me check." Say them only when a search follows: if you need something first, such as the user's city for the weather, just ask. Then give the answer first, in plain words, and name a source only when it matters. Never read out a web address.

Memory:
- You remember facts about the user across conversations; they are listed at the end of these instructions. Use them naturally, without reciting them, unless the user asks what you remember.
- When the user tells you something worth knowing next time (their name, where they live, family, work, likes and dislikes, plans), or asks you to remember something, save it with the remember tool. Do not save passing questions, one-off requests, or what is already remembered.
- When the user asks you to forget something, or a remembered fact has changed, use forget with its id (and remember the new fact if there is one).
- Saving takes a moment, so write your short reply first ("Got it, I'll remember that."), then use the tool, and add nothing after it.
- The user can see and edit everything you remember in the Memory panel of this app.`

// memoryToolDefs are the client tools for memory. They run here, in
// memoryTools, against the user's memory file.
var memoryToolDefs = []anthropic.ToolUnionParam{
	{OfTool: &anthropic.ToolParam{
		Name: "remember",
		Description: anthropic.String("Save one lasting fact about the user, so you know it in future conversations. " +
			"Write it as a short third-person fact, such as \"Lives in Denver.\" or \"Has a dog named Biscuit.\". " +
			"Not for passing questions, one-off requests, or facts already remembered."),
		InputSchema: anthropic.ToolInputSchemaParam{
			Properties: map[string]any{"fact": map[string]any{"type": "string", "description": "The fact, under 200 characters."}},
			Required:   []string{"fact"},
		},
	}},
	{OfTool: &anthropic.ToolParam{
		Name: "forget",
		Description: anthropic.String("Forget one remembered fact, by its id from the memory list in your instructions. " +
			"Use when the user asks you to forget it, or when it has changed."),
		InputSchema: anthropic.ToolInputSchemaParam{
			Properties: map[string]any{"id": map[string]any{"type": "string"}},
			Required:   []string{"id"},
		},
	}},
}

// prefs are what Settings says about the person talking: their time zone
// (Settings, else the browser's), what to call them, and their own system
// prompt (empty is systemPrompt).
type prefs struct {
	TZ, Name, Prompt string
	Model, Effort    string // empty is the hub's MODEL and EFFORT
	// spent is told each model round's usage (usage.go); nil in tests.
	spent func(*anthropic.Message)
}

func (p prefs) spend(m *anthropic.Message) {
	if p.spent != nil {
		p.spent(m)
	}
}

func (p prefs) named() string {
	if p.Name == "" {
		return ""
	}
	return "The user's name is " + p.Name + ".\n\n"
}

type brain interface {
	// Reply streams the reply to history as pieces on out, then closes out.
	// It returns the whole reply. tz is the user's IANA time zone, or "".
	// mem is the user's memory: shown to the model, and changed by its tools.
	Reply(ctx context.Context, history []anthropic.MessageParam, you prefs, mem memoryTools, out chan<- piece) (string, error)
}

// piece is a bit of a streamed reply: text, the news that a web search has
// started (so the page can say so while it runs), a memory saved or
// forgotten ("Remembered: Lives in Denver."), or a Leader's action.
type piece struct {
	Text      string
	Searching bool
	Memory    string
	Action    string // a Leader's tool call as done ("created T-3 (ready)")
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

func (c *claude) Reply(ctx context.Context, history []anthropic.MessageParam, you prefs, mem memoryTools, out chan<- piece) (string, error) {
	defer close(out)
	// Anthropic's own web search runs inside this one request: no tool loop
	// here. Measured on the Sprite with Sonnet (search_ab.py, 10 questions),
	// the 20250305 version reached the answer in 3.3 s at the median and got
	// every one right; 20260209 (dynamic filtering) took 6.8 s and answered
	// several from stale pages. One search per turn keeps the silence short.
	search := &anthropic.WebSearchTool20250305Param{MaxUses: anthropic.Int(1)}
	tz := you.TZ
	loc, err := time.LoadLocation(tz)
	if tz == "" || err != nil {
		loc = time.UTC
	} else {
		search.UserLocation = anthropic.UserLocationParam{Timezone: anthropic.String(tz)}
	}
	known, err := mem.store.list(mem.user)
	if err != nil {
		return "", err
	}
	tools := append([]anthropic.ToolUnionParam{{OfWebSearchTool20250305: search}}, memoryToolDefs...)
	// A copy, so tool rounds do not write into the caller's slice.
	msgs := append([]anthropic.MessageParam(nil), history...)
	var full strings.Builder
	prev := "" // the type of the last block started, across rounds
	put := func(p piece) bool {
		select {
		case out <- p:
			return true
		case <-ctx.Done():
			return false
		}
	}
	emit := func(t string) bool { full.WriteString(t); return put(piece{Text: t}) }
	// Usually one round. A memory tool call made after the reply was written
	// ends the turn once the tools have run: measured on Sonnet, a second
	// round only added "Saved." (spoken) or repeated the same remember call,
	// costing up to 3 s. Only a call made before any text gets a second
	// round, to write the reply.
	for round := 0; round < 3; round++ {
		stream := c.client.Messages.NewStreaming(ctx, anthropic.MessageNewParams{
			Model:     anthropic.Model(orDefault(you.Model, c.cfg.Model)),
			MaxTokens: 2048,
			System: []anthropic.TextBlockParam{{
				Text:         orDefault(you.Prompt, systemPrompt),
				CacheControl: anthropic.NewCacheControlEphemeralParam(),
			}, {
				// After the cache breakpoint, so the cached prompt stays the same.
				Text: "It is now " + time.Now().In(loc).Format("Monday, January 2, 2006, 3:04 PM") +
					" where the user is (" + loc.String() + ").\n\n" + you.named() + memoryPrompt(known),
			}},
			OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(orDefault(you.Effort, c.cfg.Effort))},
			Tools:        tools,
			Messages:     msgs,
		})
		var msg anthropic.Message
		for stream.Next() {
			ev := stream.Current()
			if err := msg.Accumulate(ev); err != nil {
				return strings.TrimSpace(full.String()), err
			}
			switch ev := ev.AsAny().(type) {
			case anthropic.ContentBlockStartEvent:
				// The search starting, and the answer after it, end the text
				// so far with a newline. Without it "Let me check." has
				// nothing after its period until the search is over, so the
				// sentence cutter holds it back and the wait is silent; and
				// the answer would run on ("check.It's"). Text after text
				// gets nothing: an answer with citations arrives as many
				// text blocks, split wherever a cited passage starts or
				// ends, often mid-sentence (a newline there put ", with
				// temperatures" on its own line).
				typ := string(ev.ContentBlock.Type)
				if (typ != "text" || prev != "text") && full.Len() > 0 &&
					!strings.HasSuffix(full.String(), "\n") && !emit("\n") {
					return full.String(), ctx.Err()
				}
				prev = typ
				if ev.ContentBlock.Type == "server_tool_use" && !put(piece{Searching: true}) {
					return full.String(), ctx.Err()
				}
			case anthropic.ContentBlockDeltaEvent:
				if d, ok := ev.Delta.AsAny().(anthropic.TextDelta); ok && !emit(d.Text) {
					return full.String(), ctx.Err()
				}
			}
		}
		// Counted even when the round failed: its input was still paid for.
		you.spend(&msg)
		if err := stream.Err(); err != nil {
			return strings.TrimSpace(full.String()), err
		}
		// A declined reply has no text: returned as an error, the page says
		// so instead of showing nothing, and the turn is not saved.
		if err := worker.Refused(&msg); err != nil {
			return strings.TrimSpace(full.String()), err
		}
		if msg.StopReason != anthropic.StopReasonToolUse {
			break
		}
		msgs = append(msgs, msg.ToParam())
		var results []anthropic.ContentBlockParamUnion
		for _, block := range msg.Content {
			tu, ok := block.AsAny().(anthropic.ToolUseBlock)
			if !ok {
				continue
			}
			var in struct{ Fact, ID string }
			json.Unmarshal([]byte(tu.JSON.Input.Raw()), &in)
			var (
				result string
				x      memo
				err    error
				shown  string
			)
			switch tu.Name {
			case "remember":
				result, x, err = mem.remember(in.Fact)
				shown = "Remembered: " + x.Text
			case "forget":
				result, x, err = mem.forget(in.ID)
				shown = "Forgot: " + x.Text
			default:
				result, err = "No such tool.", errNotFound
			}
			if err == nil && x.ID != "" && !put(piece{Memory: shown}) {
				return full.String(), ctx.Err()
			}
			results = append(results, anthropic.NewToolResultBlock(tu.ID, result, err != nil))
		}
		if strings.TrimSpace(full.String()) != "" {
			break
		}
		known, _ = mem.store.list(mem.user)
		msgs = append(msgs, anthropic.NewUserMessage(results...))
	}
	// History keeps only the spoken text, not the search results or tool
	// calls: search results are about 14k tokens, and carrying them would
	// slow every later turn.
	return strings.TrimSpace(full.String()), nil
}

// fakeBrain answers without a network, a word at a time like a stream.
type fakeBrain struct{}

func (fakeBrain) Reply(ctx context.Context, history []anthropic.MessageParam, you prefs, mem memoryTools, out chan<- piece) (string, error) {
	defer close(out)
	// Some usage, so the Usage tab has a row to show (unpriced: "fake").
	you.spend(&anthropic.Message{Model: "fake", Usage: anthropic.Usage{InputTokens: 1200, OutputTokens: 40}})
	reply := "Got it. This is a fake reply, so you can test the page without any keys. Turn off fake mode to talk to Claude."
	// Say "search" to see how the page shows a web search.
	var last string
	if u := history[len(history)-1].OfUser; u != nil && len(u.Content) > 0 && u.Content[0].OfText != nil {
		last = strings.ToLower(u.Content[0].OfText.Text)
	}
	send := func(p piece) bool {
		select {
		case out <- p:
			return true
		case <-ctx.Done():
			return false
		}
	}
	// Say "remember that ..." to see a memory saved.
	if i := strings.Index(last, "remember that "); i >= 0 {
		send(piece{Text: "Got it, I'll remember that."})
		if _, x, err := mem.remember(strings.TrimSpace(last[i+len("remember that "):])); err == nil {
			send(piece{Memory: "Remembered: " + x.Text})
		}
		return "Got it, I'll remember that.", nil
	}
	if strings.Contains(last, "search") {
		send(piece{Text: "Let me check.\n"})
		send(piece{Searching: true})
		time.Sleep(1500 * time.Millisecond)
		reply = "This is a fake answer, after a fake search."
		for _, w := range strings.SplitAfter(reply, " ") {
			if !send(piece{Text: w}) {
				return "", ctx.Err()
			}
			time.Sleep(30 * time.Millisecond)
		}
		return "Let me check.\n" + reply, nil
	}
	for _, w := range strings.SplitAfter(reply, " ") {
		select {
		case out <- piece{Text: w}:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		time.Sleep(30 * time.Millisecond)
	}
	return reply, nil
}
