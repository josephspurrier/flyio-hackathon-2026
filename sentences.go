package main

import (
	"strings"
	"unicode"
)

// sentences cuts streamed text into sentences as soon as each one ends, so
// the first can be spoken while the rest is still being written.
type sentences struct {
	buf  strings.Builder
	sent int // chunks returned so far
}

// firstClauseWords is how many words the first chunk needs before it may be
// cut at a comma instead of waiting for the sentence to end. Nothing is heard
// until the first chunk is written and synthesized, and models often open
// with a long sentence, so the first clause is spoken on its own.
const firstClauseWords = 4

// abbreviations end in a period but do not end a sentence.
var abbreviations = map[string]bool{
	"mr.": true, "mrs.": true, "ms.": true, "dr.": true, "st.": true, "vs.": true,
	"e.g.": true, "i.e.": true, "etc.": true, "jr.": true, "sr.": true, "no.": true,
}

// push adds a delta and returns any sentences it completed.
func (s *sentences) push(delta string) []string {
	s.buf.WriteString(delta)
	text := s.buf.String()
	var out []string
	start := 0
	for i := 0; i < len(text)-1; i++ {
		c := text[i]
		if c != '.' && c != '!' && c != '?' && c != '\n' {
			continue
		}
		// A sentence ends at the mark only when whitespace follows: "3.5"
		// and "U.S.A" are not ends, and the last mark in the buffer waits
		// for the next delta to say which it is.
		if c != '\n' && !unicode.IsSpace(rune(text[i+1])) {
			continue
		}
		cand := strings.TrimSpace(text[start : i+1])
		if c == '.' && endsWithAbbreviation(cand) {
			continue
		}
		if cand != "" {
			out = append(out, cand)
		}
		start = i + 1
	}
	rest := text[start:]
	if s.sent == 0 && len(out) == 0 {
		cut := firstClause(rest)
		if cut == 0 {
			cut = firstPhrase(rest)
		}
		if cut > 0 {
			out = append(out, strings.TrimSpace(rest[:cut]))
			rest = rest[cut:]
		}
	}
	s.sent += len(out)
	s.buf.Reset()
	s.buf.WriteString(rest)
	return out
}

// firstClause returns where to cut text after its first comma, semicolon or
// colon that has at least firstClauseWords words before it and a space after
// it (so "5,642" is not cut), or 0.
func firstClause(text string) int {
	for i := 0; i < len(text)-1; i++ {
		c := text[i]
		if (c == ',' || c == ';' || c == ':') && text[i+1] == ' ' &&
			len(strings.Fields(text[:i])) >= firstClauseWords {
			return i + 1
		}
	}
	return 0
}

// Without a comma, a long opening sentence ("Try a simple garlic chicken
// stir-fry with whatever vegetables you have on hand.") would be silent until
// its last word. firstPhrase cuts it before a joining word ("with", "and",
// "because") once phraseMinWords words are in, so the cut falls where a
// speaker could pause; with no joining word it cuts after phraseMaxWords.
const (
	phraseMinWords = 5
	phraseMaxWords = 10
)

var joiningWords = map[string]bool{
	"with": true, "and": true, "but": true, "or": true, "so": true, "because": true,
	"which": true, "while": true, "since": true, "until": true, "unless": true,
	"if": true, "when": true, "where": true, "though": true, "although": true,
	"for": true, "from": true, "about": true, "like": true, "then": true,
}

// firstPhrase returns where to cut text before a joining word, or after
// phraseMaxWords words, counting only words already followed by a space (the
// last one may still be growing), or 0.
func firstPhrase(text string) int {
	words := 0
	for i := 0; i < len(text); i++ {
		if text[i] != ' ' || i == 0 || text[i-1] == ' ' {
			continue
		}
		words++ // a word ends at i
		if words == phraseMaxWords {
			return i
		}
		if words < phraseMinWords {
			continue
		}
		// Peek at the next word, only once it is complete.
		j := i + 1
		for j < len(text) && text[j] != ' ' {
			j++
		}
		if j == len(text) {
			return 0
		}
		if joiningWords[strings.ToLower(text[i+1:j])] {
			return i
		}
	}
	return 0
}

// flush returns whatever is left once the reply is complete.
func (s *sentences) flush() string {
	t := strings.TrimSpace(s.buf.String())
	s.buf.Reset()
	return t
}

func endsWithAbbreviation(s string) bool {
	i := strings.LastIndexFunc(s, unicode.IsSpace)
	w := s[i+1:]
	// A lone capital is an initial ("Ursula K. Le Guin"), not an ending.
	if len(w) == 2 && w[0] >= 'A' && w[0] <= 'Z' {
		return true
	}
	return abbreviations[strings.ToLower(w)]
}
