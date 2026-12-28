package speech

import (
	"regexp"
	"sort"
	"strings"
)

// A first sentence longer than FirstCutOver bytes is cut in two for TTS
// (perf plan Task 11, F7): Kokoro takes about 0.24 s per second of audio
// on the mini, so a 150-character opener keeps Brian waiting 2-3 s for the
// first sound, and a short one about 0.5 s. The cut goes at the first
// clause break at least FirstCutMin bytes in, and leaves at least
// FirstCutRest bytes after it, so neither part is a stub.
const (
	FirstCutOver = 80
	FirstCutMin  = 25
	FirstCutRest = 15
)

// clauseBreaks are where a spoken sentence may be cut, each with the space
// after it. The mark stays with the first part, so Kokoro reads it as a
// pause, not as the end of a sentence.
var clauseBreaks = []string{", ", "; ", ": ", " – ", " — ", " - "}

// Spans a cut must not split: SpeechText removes their Markdown marks only
// while each pair is whole, so a cut inside one would make Kokoro read
// backticks or a link's address aloud (code review A2).
var (
	inlineCodeSpan = regexp.MustCompile("`[^`]*`")
	linkSpan       = regexp.MustCompile(`\[[^\]]+\]\([^)]*\)`)
	// A rest that starts like a list item, quote or heading would lose
	// that start to SpeechText's line-start rules (code review A3).
	lineMarker = regexp.MustCompile(`^(?:\d+[.)]\s|[-*+]\s|>|#(?:[#\s]|$))`)
)

// CutFirst cuts a long first sentence at its first clause break that is
// not inside inline code or a Markdown link and is not followed by a list,
// quote or heading marker. ok is false, and s comes back trimmed but
// uncut, when s is short, has no such break in range, or the rest after it
// would be under FirstCutRest. Lengths are in bytes of the raw text.
func CutFirst(s string) (head, rest string, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) <= FirstCutOver {
		return s, "", false
	}
	var spans [][]int
	spans = append(spans, inlineCodeSpan.FindAllStringIndex(s, -1)...)
	spans = append(spans, linkSpan.FindAllStringIndex(s, -1)...)
	// An odd backtick count leaves the last one open; everything after it
	// may be code, so no cut goes there (code review A8).
	if strings.Count(s, "`")%2 == 1 {
		spans = append(spans, []int{strings.LastIndex(s, "`"), len(s)})
	}
	inSpan := func(i int) bool {
		for _, sp := range spans {
			if i >= sp[0] && i < sp[1] {
				return true
			}
		}
		return false
	}
	// Every break at or past FirstCutMin, by where it starts. No two
	// breaks start at the same byte, so that order is total.
	type cand struct{ at, end int }
	var cands []cand
	for _, b := range clauseBreaks {
		for from := FirstCutMin; from < len(s); {
			i := strings.Index(s[from:], b)
			if i < 0 {
				break
			}
			at := from + i
			cands = append(cands, cand{at, at + len(strings.TrimRight(b, " "))})
			from = at + 1
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].at < cands[j].at })
	for _, c := range cands {
		if inSpan(c.at) {
			continue
		}
		// A dash right after a comma, semicolon or colon is a list bullet,
		// not a clause break: ", - item" (code review T2).
		if c.at > 0 && s[c.at] == ' ' && strings.ContainsRune(",;:", rune(s[c.at-1])) {
			continue
		}
		h, r := strings.TrimSpace(s[:c.end]), strings.TrimSpace(s[c.end:])
		if lineMarker.MatchString(r) {
			continue
		}
		if len(r) < FirstCutRest {
			// Every later break leaves an even shorter rest.
			return s, "", false
		}
		return h, r, true
	}
	return s, "", false
}
