package speech

import "strings"

// MinSentence is the shortest sentence sent on its own; a shorter one is
// joined to the next, so Kokoro is not called for "Sure."
const MinSentence = 20

// abbreviations never end a sentence (compared without the final dot, lower case).
var abbreviations = map[string]bool{"e.g": true, "i.e": true, "vs": true, "etc": true, "mr": true, "dr": true}

// closers may follow the end mark before the whitespace: "Done." or (Done.)
var closers = []string{`"`, `'`, ")", "]", "”", "’"}

// Splitter cuts streaming text into sentences. A sentence ends at ., ?
// or ! (optionally followed by a closing quote or bracket) followed by
// whitespace, at a line break, or at Flush. A . followed directly by a
// non-space character never ends one (3.5, main.go, v1.0). The zero value
// is ready to use.
type Splitter struct {
	// KeepShort gives a sentence under MinSentence on its own too.
	KeepShort bool

	buf   string
	scan  int    // where to look next in buf
	short string // a sentence too short to send alone, waiting for the next
}

// Write adds text and returns the sentences that are now complete.
func (s *Splitter) Write(text string) []string {
	s.buf += text
	var out []string
	for s.scan < len(s.buf) {
		c := s.buf[s.scan]
		if c == '\n' {
			out = s.emit(out, s.buf[:s.scan])
			s.buf = s.buf[s.scan+1:]
			s.scan = 0
			continue
		}
		if c != '.' && c != '?' && c != '!' {
			s.scan++
			continue
		}
		end, more := sentenceEnd(s.buf, s.scan)
		if more {
			break // wait for the next chunk to decide
		}
		if end < 0 || (c == '.' && abbreviations[strings.ToLower(lastWord(s.buf[:s.scan]))]) {
			s.scan++
			continue
		}
		out = s.emit(out, s.buf[:end])
		s.buf = s.buf[end:]
		s.scan = 0
	}
	return out
}

// Flush returns everything left, a short sentence included, and resets.
func (s *Splitter) Flush() []string {
	rest := strings.TrimSpace(s.buf)
	if s.short != "" {
		rest = strings.TrimSpace(s.short + " " + rest)
	}
	*s = Splitter{KeepShort: s.KeepShort}
	if rest == "" {
		return nil
	}
	return []string{rest}
}

func (s *Splitter) emit(out []string, sentence string) []string {
	sentence = strings.TrimSpace(sentence)
	if sentence == "" {
		return out
	}
	if s.short != "" {
		sentence = s.short + " " + sentence
		s.short = ""
	}
	if len(sentence) < MinSentence && !s.KeepShort {
		s.short = sentence
		return out
	}
	return append(out, sentence)
}

// sentenceEnd looks past the end mark at i and any closers. It returns
// the index just past them when whitespace follows, -1 when something
// else follows, and more=true when the text so far cannot tell.
func sentenceEnd(buf string, i int) (end int, more bool) {
	j := i + 1
	for {
		rest := buf[j:]
		if rest == "" {
			return 0, true
		}
		matched := false
		for _, c := range closers {
			if strings.HasPrefix(rest, c) {
				j += len(c)
				matched = true
				break
			}
			if len(rest) < len(c) && strings.HasPrefix(c, rest) {
				return 0, true // a closer cut in the middle of its bytes
			}
		}
		if !matched {
			break
		}
	}
	switch buf[j] {
	case ' ', '\t', '\n', '\r':
		return j, false
	}
	return -1, false
}

// lastWord returns the text after the last whitespace in s.
func lastWord(s string) string {
	if i := strings.LastIndexAny(s, " \t\n\r("); i >= 0 {
		return s[i+1:]
	}
	return s
}
