package main

import (
	"reflect"
	"testing"
)

func TestSentences(t *testing.T) {
	var s sentences
	var got []string
	for _, d := range []string{"Sure. It", "'s 3.5 miles", " from Dr. Smith's office! Want", " directions?", " Okay"} {
		got = append(got, s.push(d)...)
	}
	if rest := s.flush(); rest != "" {
		got = append(got, rest)
	}
	want := []string{"Sure.", "It's 3.5 miles from Dr. Smith's office!", "Want directions?", "Okay"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestParseUsers(t *testing.T) {
	got := parseUsers("alice:one, bob:two:three\n\nbad,:x,carol:")
	want := map[string]string{"alice": "one", "bob": "two:three"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestFirstClause(t *testing.T) {
	var s sentences
	var got []string
	for _, d := range []string{"Sunlight contains all colors, and", " as it passes, blue scatters", " about 5,642 times more. Then red."} {
		got = append(got, s.push(d)...)
	}
	got = append(got, s.flush())
	want := []string{"Sunlight contains all colors,", "and as it passes, blue scatters about 5,642 times more.", "Then red."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestFirstPhrase(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		// Cut before a joining word once five words are in.
		{"Try a simple garlic chicken stir-fry with whatever you have on hand.", "Try a simple garlic chicken stir-fry"},
		// Too early for "and": keep going to the next joining word or ten words.
		{"Salt and pepper go on nearly everything you cook at home, really.", "Salt and pepper go on nearly everything you cook at"},
		// A comma still wins over a phrase cut.
		{"About 238,900 miles, on average, from here.", "About 238,900 miles, on average,"},
		// An initial is not the end of a sentence.
		{"Read The Dispossessed by Ursula K. Le Guin, a classic.", "Read The Dispossessed by Ursula K. Le Guin,"},
		// Short first sentence: no cut needed.
		{"Mount Elbrus. It is in Russia.", "Mount Elbrus."},
	} {
		var s sentences
		var got []string
		// Feed one character at a time, as the worst case of streaming.
		for _, r := range c.in {
			got = append(got, s.push(string(r))...)
		}
		if len(got) == 0 || got[0] != c.want {
			t.Errorf("%q: first chunk %q, want %q", c.in, got, c.want)
		}
	}
	// A joining word still being written is not trusted: "with" could be "without".
	if cut := firstPhrase("one two three four five with"); cut != 0 {
		t.Errorf("cut on an incomplete word at %d", cut)
	}
}
