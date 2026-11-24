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
