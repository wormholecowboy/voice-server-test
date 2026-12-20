package speech

import "strings"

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

// CutFirst cuts a long first sentence at its first clause break. ok is
// false, and s comes back trimmed but uncut, when s is short or has no
// break in range. Lengths are in bytes of the raw text.
func CutFirst(s string) (head, rest string, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) <= FirstCutOver {
		return s, "", false
	}
	cut := -1
	for _, b := range clauseBreaks {
		i := strings.Index(s[FirstCutMin:], b)
		if i < 0 {
			continue
		}
		end := FirstCutMin + i + len(strings.TrimRight(b, " "))
		if cut < 0 || end < cut {
			cut = end
		}
	}
	if cut < 0 {
		return s, "", false
	}
	head, rest = strings.TrimSpace(s[:cut]), strings.TrimSpace(s[cut:])
	if len(rest) < FirstCutRest {
		return s, "", false
	}
	return head, rest, true
}
