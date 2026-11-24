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
		if cut := firstClause(rest); cut > 0 {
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

// flush returns whatever is left once the reply is complete.
func (s *sentences) flush() string {
	t := strings.TrimSpace(s.buf.String())
	s.buf.Reset()
	return t
}

func endsWithAbbreviation(s string) bool {
	i := strings.LastIndexFunc(s, unicode.IsSpace)
	return abbreviations[strings.ToLower(s[i+1:])]
}
