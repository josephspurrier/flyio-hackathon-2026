package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"time"
)

type transcriber interface {
	// Transcribe returns the words in a WAV clip, or "" for none.
	Transcribe(ctx context.Context, wav []byte) (string, error)
}

type synthesizer interface {
	// Synthesize returns spoken audio for text and its MIME type. Empty
	// fields of v mean the configured TTS_VOICE and TTS_SPEED.
	Synthesize(ctx context.Context, text string, v voiceChoice) ([]byte, string, error)
}

// voiceChoice is the voice and speaking rate (0.7 to 1.5) picked in the
// page, already checked by ttsVoice and ttsSpeed.
type voiceChoice struct {
	Voice, Speed string
}

func newSpeech(cfg config) (transcriber, synthesizer) {
	if cfg.Fake {
		return fakeSpeech{}, fakeSpeech{}
	}
	d := &deepgram{cfg: cfg, http: &http.Client{Timeout: 60 * time.Second}}
	return d, d
}

// deepgram uses the two endpoints the Sprites connector forwards: /v1/listen
// for a recorded clip and /v1/speak for HTTP synthesis. Neither streams
// through the gateway, so a turn is one request each way.
type deepgram struct {
	cfg  config
	http *http.Client
}

func (d *deepgram) do(ctx context.Context, path string, q url.Values, ctype string, body []byte) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", d.cfg.DeepgramBase+path+"?"+q.Encode(), bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", ctype)
	// Through the gateway no key is sent: the gateway attaches it.
	if d.cfg.DeepgramKey != "" {
		req.Header.Set("Authorization", "Token "+d.cfg.DeepgramKey)
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != 200 {
		return nil, "", fmt.Errorf("deepgram %s: %s: %.300s", path, resp.Status, b)
	}
	return b, resp.Header.Get("Content-Type"), nil
}

func (d *deepgram) Transcribe(ctx context.Context, wav []byte) (string, error) {
	// No smart_format: its punctuation and number formatting only help a human
	// reader. Measured on the Sprite through the gateway (stt_ab.py, 40 calls
	// per arm, interleaved), it costs about 110 ms at the median: p50 454 ms
	// with it, 343 ms without; p90 1033 against 835.
	q := url.Values{"model": {d.cfg.STTModel}, "language": {"en"}}
	b, _, err := d.do(ctx, "/v1/listen", q, "audio/wav", wav)
	if err != nil {
		return "", err
	}
	var r struct {
		Results struct {
			Channels []struct {
				Alternatives []struct {
					Transcript string `json:"transcript"`
				} `json:"alternatives"`
			} `json:"channels"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return "", fmt.Errorf("deepgram listen: %w", err)
	}
	if len(r.Results.Channels) == 0 || len(r.Results.Channels[0].Alternatives) == 0 {
		return "", nil
	}
	return r.Results.Channels[0].Alternatives[0].Transcript, nil
}

func (d *deepgram) Synthesize(ctx context.Context, text string, v voiceChoice) ([]byte, string, error) {
	// MP3: every browser decodes it, including Safari on iOS, and it is a
	// tenth the size of WAV over a phone connection.
	model, speed := v.Voice, v.Speed
	if model == "" {
		model = d.cfg.TTSVoice
	}
	q := url.Values{"model": {model}, "encoding": {"mp3"}}
	if speed == "" {
		speed = d.cfg.TTSSpeed
	}
	if speed != "" && speed != "1" && speed != "1.0" {
		q.Set("speed", speed)
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	b, ctype, err := d.do(ctx, "/v1/speak", q, "application/json", body)
	if ctype == "" {
		ctype = "audio/mpeg"
	}
	return b, ctype, err
}

// fakeSpeech stands in for Deepgram offline: every clip "says" the same
// thing, and every sentence is a short tone whose length tracks the text.
type fakeSpeech struct{}

func (fakeSpeech) Transcribe(ctx context.Context, wav []byte) (string, error) {
	time.Sleep(150 * time.Millisecond)
	secs := float64(len(wav)-44) / 32000
	return fmt.Sprintf("This is a fake transcript of %.1f seconds of audio.", secs), nil
}

func (fakeSpeech) Synthesize(ctx context.Context, text string, v voiceChoice) ([]byte, string, error) {
	time.Sleep(100 * time.Millisecond)
	return tone(440, 0.04*float64(len(text))), "audio/wav", nil
}

func tone(freq, secs float64) []byte {
	const rate = 16000
	n := int(secs * rate)
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	w(uint32(36 + n*2))
	b.WriteString("WAVEfmt ")
	w(uint32(16))
	w(uint16(1))
	w(uint16(1))
	w(uint32(rate))
	w(uint32(rate * 2))
	w(uint16(2))
	w(uint16(16))
	b.WriteString("data")
	w(uint32(n * 2))
	for i := 0; i < n; i++ {
		w(int16(math.Sin(2*math.Pi*freq*float64(i)/rate) * 4000))
	}
	return b.Bytes()
}
