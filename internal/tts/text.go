package tts

import (
	"regexp"
	"strings"
)

// MaxSpeechChars caps how much of a reply is spoken. Phase 3 replaces this
// with the spoken block.
const MaxSpeechChars = 1200

var (
	codeFence  = regexp.MustCompile("(?s)```.*?(```|$)")
	inlineCode = regexp.MustCompile("`([^`]*)`")
	mdLink     = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	heading    = regexp.MustCompile(`(?m)^\s{0,3}(?:#{2,6}\s*|#(?:\s+|$))`)
	bullet     = regexp.MustCompile(`(?m)^\s*(?:[-*+]|\d+[.)])\s+`)
	quote      = regexp.MustCompile(`(?m)^\s*>\s?`)
	emphasis   = regexp.MustCompile(`\*\*|__|\*|~~`)
	tableRule  = regexp.MustCompile(`(?m)^\s*\|?[\s:|-]+\|[\s:|-]*$`)
	whitespace = regexp.MustCompile(`\s+`)
)

// SpeechText turns a Markdown reply into plain text that reads well aloud:
// code fences become "code block omitted", Markdown marks are removed,
// whitespace is collapsed and the result is capped near MaxSpeechChars.
func SpeechText(s string) string {
	s = codeFence.ReplaceAllString(s, "\nCode block omitted.\n")
	s = inlineCode.ReplaceAllString(s, "$1")
	s = mdLink.ReplaceAllString(s, "$1")
	s = tableRule.ReplaceAllString(s, "")
	s = heading.ReplaceAllString(s, "")
	s = bullet.ReplaceAllString(s, "")
	s = quote.ReplaceAllString(s, "")
	s = emphasis.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "|", ", ")
	// End lines without punctuation with a pause, so list items don't run
	// together. A dash after a space counts as punctuation: a first clip cut
	// at a dash (speech.CutFirst) must keep its pause, not get a full stop.
	// Other dash endings (---, --, <-) still get one.
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		l = strings.TrimSpace(l)
		if l != "" && !strings.ContainsAny(l[len(l)-1:], ".!?:;,") && !spacedDash(l) {
			l += "."
		}
		lines[i] = l
	}
	s = whitespace.ReplaceAllString(strings.Join(lines, " "), " ")
	s = strings.TrimSpace(s)
	return capText(s, MaxSpeechChars)
}

// spacedDash reports whether l ends in a dash after a space, the only
// dash ending speech.CutFirst makes.
func spacedDash(l string) bool {
	return strings.HasSuffix(l, " -") || strings.HasSuffix(l, " –") || strings.HasSuffix(l, " —")
}

// capText cuts s to at most max bytes, at the last sentence end in the
// second half if there is one, else at the last space.
func capText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := s[:max]
	if i := strings.LastIndexAny(cut, ".!?"); i >= max/2 {
		return cut[:i+1]
	}
	if i := strings.LastIndex(cut, " "); i > 0 {
		return cut[:i] + "."
	}
	return strings.ToValidUTF8(cut, "")
}
