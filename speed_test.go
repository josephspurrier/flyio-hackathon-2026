package main

import "testing"

func TestTTSSpeed(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "1.35": "1.35", "0.7": "0.7", "1.5": "1.5", "1.50": "1.5",
		"0.69": "", "1.51": "", "fast": "", "NaN": "", "1e0": "1",
	} {
		if got := ttsSpeed(in); got != want {
			t.Errorf("ttsSpeed(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTTSVoice(t *testing.T) {
	if ttsVoice("aura-2-zeus-en") != "aura-2-zeus-en" || ttsVoice("") != "" || ttsVoice("aura-2-zeus-en&x=1") != "" {
		t.Error("ttsVoice must pass listed voices only")
	}
	seen := map[string]bool{}
	for _, v := range voices {
		if seen[v.ID] {
			t.Errorf("duplicate voice %s", v.ID)
		}
		seen[v.ID] = true
	}
}
