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
