// Package speech picks the spoken part out of Claude's replies and cuts
// it into sentences for TTS, both while the reply streams in.
package speech

import "strings"

const (
	openTag  = "<spoken>"
	closeTag = "</spoken>"
	// maxLead is how far into a message the opening tag may end.
	maxLead = 40
)

type spokenState int

const (
	stStart   spokenState = iota // not yet known whether the message has a block
	stIn                         // inside <spoken>…</spoken>
	stAfter                      // just after </spoken>; leading whitespace is dropped
	stDisplay                    // everything else is display text
)

// Spoken splits one text message into its spoken block and its display
// text as the message streams in. A message has at most one block, and
// only at its start: <spoken> counts only if it comes first, after
// leading whitespace, within the first 40 characters. A later <spoken>
// (in a code block, say) is display text. The zero value is ready to use.
type Spoken struct {
	state spokenState
	held  string // bytes not yet known to be spoken or display
}

// Write takes the next chunk and returns what is now known to be spoken
// and what is display text. The tags themselves are never returned.
func (s *Spoken) Write(chunk string) (spoken, display string) {
	var sp, disp strings.Builder
	s.held += chunk
	for s.held != "" {
		switch s.state {
		case stStart:
			rest := strings.TrimLeft(s.held, " \t\r\n")
			lead := len(s.held) - len(rest)
			switch {
			case lead+len(openTag) > maxLead:
				s.state = stDisplay
			case strings.HasPrefix(rest, openTag):
				s.held = rest[len(openTag):]
				s.state = stIn
			case strings.HasPrefix(openTag, rest):
				return sp.String(), disp.String() // could still be the tag
			default:
				s.state = stDisplay
			}
		case stIn:
			if i := strings.Index(s.held, closeTag); i >= 0 {
				sp.WriteString(s.held[:i])
				s.held = s.held[i+len(closeTag):]
				s.state = stAfter
				continue
			}
			keep := partialSuffix(s.held, closeTag)
			sp.WriteString(s.held[:len(s.held)-keep])
			s.held = s.held[len(s.held)-keep:]
			return sp.String(), disp.String()
		case stAfter:
			s.held = strings.TrimLeft(s.held, " \t\r\n")
			if s.held == "" {
				return sp.String(), disp.String()
			}
			s.state = stDisplay
		case stDisplay:
			disp.WriteString(s.held)
			s.held = ""
		}
	}
	return sp.String(), disp.String()
}

// Close ends the message and returns what was still held back. An
// unclosed block ends here.
func (s *Spoken) Close() (spoken, display string) {
	h := s.held
	s.held = ""
	st := s.state
	s.state = stDisplay
	switch st {
	case stIn:
		return h, ""
	case stAfter:
		return "", ""
	default:
		return "", h
	}
}

// InBlock reports whether the parser is inside the spoken block, so more
// spoken text may follow.
func (s *Spoken) InBlock() bool { return s.state == stIn }

// Split splits a whole reply. It is Write(text) followed by Close().
func Split(text string) (spoken, display string) {
	var s Spoken
	a, b := s.Write(text)
	c, d := s.Close()
	return a + c, b + d
}

// partialSuffix returns the length of the longest proper suffix of s that
// is a prefix of tag.
func partialSuffix(s, tag string) int {
	for n := min(len(tag)-1, len(s)); n > 0; n-- {
		if strings.HasSuffix(s, tag[:n]) {
			return n
		}
	}
	return 0
}
