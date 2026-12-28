package speech

import (
	"strings"
	"testing"
)

func TestCutFirst(t *testing.T) {
	cases := []struct {
		name, in, head, rest string
		ok                   bool
	}{
		{"short stays whole", "Let me check the config files.", "Let me check the config files.", "", false},
		{"long cut at the first comma past the minimum",
			"I looked through the server code, and the turn handler reads the whole upload before it answers the phone.",
			"I looked through the server code,", "and the turn handler reads the whole upload before it answers the phone.", true},
		{"a comma before the minimum is skipped",
			"Yes, the server keeps one session per repo, so your follow-up questions carry over between turns nicely.",
			"Yes, the server keeps one session per repo,", "so your follow-up questions carry over between turns nicely.", true},
		{"a dash counts as a break",
			"The first clip is slow because the opening sentence is long — Kokoro has to make all of it first.",
			"The first clip is slow because the opening sentence is long —", "Kokoro has to make all of it first.", true},
		{"the earliest break wins",
			"The tests pass on my side; the browser flows, the Go tests and the integration tests all came back fine.",
			"The tests pass on my side;", "the browser flows, the Go tests and the integration tests all came back fine.", true},
		{"no break stays whole",
			"The turn handler reads the whole upload before it answers the phone and then runs the pipeline in order.",
			"The turn handler reads the whole upload before it answers the phone and then runs the pipeline in order.", "", false},
		{"a break that leaves a stub stays whole",
			"The turn handler reads the whole upload before it answers and then runs the whole pipeline, I think.",
			"The turn handler reads the whole upload before it answers and then runs the whole pipeline, I think.", "", false},
		{"a number sign after the break is no heading",
			"I looked at the open issues in the repo for a while: #123 is still broken and it needs a fix first.",
			"I looked at the open issues in the repo for a while:", "#123 is still broken and it needs a fix first.", true},
		{"a heading after the break stays whole",
			"I looked at the open issues in the repo for a while: ## Facts are still broken and need a fix.",
			"I looked at the open issues in the repo for a while: ## Facts are still broken and need a fix.", "", false},
		{"a decimal is not a break", "The first clip took 2,700 milliseconds on the mini because the first sentence was so long.",
			"The first clip took 2,700 milliseconds on the mini because the first sentence was so long.", "", false},
	}
	for _, c := range cases {
		head, rest, ok := CutFirst(c.in)
		if head != c.head || rest != c.rest || ok != c.ok {
			t.Errorf("%s:\n got  %q | %q | %v\n want %q | %q | %v", c.name, head, rest, ok, c.head, c.rest, c.ok)
		}
	}
}

// pad returns s followed by x's up to n bytes, then a full stop.
func pad(s string, n int) string { return s + strings.Repeat("x", n-len(s)-1) + "." }

func TestCutFirstThresholds(t *testing.T) {
	// The plan's numbers (perf Task 11), pinned here rather than read back.
	const FirstCutOver, FirstCutMin, FirstCutRest = 80, 25, 15
	head := strings.Repeat("a", 30) + ","
	// Exactly FirstCutOver bytes stays whole; one more is cut.
	if _, _, ok := CutFirst(pad(head+" ", FirstCutOver)); ok {
		t.Errorf("%d bytes was cut", FirstCutOver)
	}
	if h, _, ok := CutFirst(pad(head+" ", FirstCutOver+1)); !ok || h != head {
		t.Errorf("%d bytes: head %q ok %v", FirstCutOver+1, h, ok)
	}
	// A break that starts before byte FirstCutMin is skipped; one at it is taken.
	early := strings.Repeat("b", FirstCutMin-1) + ", " + strings.Repeat("c", 30) + " more words, and the rest of it here."
	if h, _, ok := CutFirst(early); !ok || len(h) <= FirstCutMin {
		t.Errorf("break before the minimum was used: %q", h)
	}
	at := strings.Repeat("b", FirstCutMin) + ", " + strings.Repeat("c", 60) + "."
	if h, _, ok := CutFirst(at); !ok || h != strings.Repeat("b", FirstCutMin)+"," {
		t.Errorf("break at the minimum: %q %v", h, ok)
	}
	// The rest must be at least FirstCutRest bytes, not counting the space.
	long := strings.Repeat("d", 80) + ", "
	if _, r, ok := CutFirst(long + strings.Repeat("e", FirstCutRest-1) + "."); !ok || len(r) != FirstCutRest {
		t.Errorf("rest of %d bytes: %q %v", FirstCutRest, r, ok)
	}
	if _, _, ok := CutFirst(long + strings.Repeat("e", FirstCutRest-2) + "."); ok {
		t.Errorf("rest of %d bytes was cut", FirstCutRest-1)
	}
}

func TestCutFirstMarksAndSpaces(t *testing.T) {
	body := " then the rest of the sentence runs on for a while longer here."
	lead := "The server reads the whole upload first"
	for _, mark := range []string{",", ";", ":", " –", " —", " -"} {
		in := lead + mark + body
		h, r, ok := CutFirst(in)
		if !ok || h != lead+mark || r != strings.TrimSpace(body) {
			t.Errorf("mark %q: %q | %q | %v", mark, h, r, ok)
		}
	}
	// The first of two commas past the minimum, on padded input.
	in := "   The server reads the whole upload, then it converts it, then it runs whisper on it.  "
	h, r, ok := CutFirst(in)
	if !ok || h != "The server reads the whole upload," || r != "then it converts it, then it runs whisper on it." {
		t.Errorf("two commas: %q | %q | %v", h, r, ok)
	}
}

// A break inside inline code or a Markdown link is skipped, and so is one
// before a list, quote or heading marker; the next usable break is taken.
func TestCutFirstSkipsSpansAndMarkers(t *testing.T) {
	cases := []struct {
		name, in, head, rest string
		ok                   bool
	}{
		{"comma inside inline code",
			"I changed the call to `ReadAll(r, n)` in the handler, so the upload is now read in one go before it answers.",
			"I changed the call to `ReadAll(r, n)` in the handler,", "so the upload is now read in one go before it answers.", true},
		{"comma inside link text",
			"I changed the code in [the handler, and its tests](https://github.com/x/y/pull/12), so the upload is read once now.",
			"I changed the code in [the handler, and its tests](https://github.com/x/y/pull/12),", "so the upload is read once now.", true},
		{"only break is inside code",
			"The slow part is the call to `ReadAll(r, n)` which reads the whole upload into memory before anything runs.",
			"The slow part is the call to `ReadAll(r, n)` which reads the whole upload into memory before anything runs.", "", false},
		{"break before a list number",
			"There are two parts to the turn handler: 1) the upload is read whole, and then the stages run in order.",
			"There are two parts to the turn handler: 1) the upload is read whole,", "and then the stages run in order.", true},
		{"break before a quote",
			"I found the line in the server notes, > 80 percent of the time goes to Claude, and the rest is speech work.",
			"I found the line in the server notes, > 80 percent of the time goes to Claude,", "and the rest is speech work.", true},
		{"dash bullet after a semicolon",
			"I checked three things in the handler; - the upload path and the stages, and they all look fine to me.",
			"I checked three things in the handler; - the upload path and the stages,", "and they all look fine to me.", true},
		{"dash bullet after a colon",
			"I checked three things in the handler: - the upload path and the stages, and they all look fine to me.",
			"I checked three things in the handler: - the upload path and the stages,", "and they all look fine to me.", true},
		{"stray backtick late: an earlier comma still cuts",
			"The slow part is in the upload handler, which reads it whole and then calls `ReadAll before it answers.",
			"The slow part is in the upload handler,", "which reads it whole and then calls `ReadAll before it answers.", true},
		{"closed pair, a comma, then an open backtick",
			"The handler calls `ReadAll(r, n)` then, after that, it calls `Close(r, n and waits for the rest to end.",
			"The handler calls `ReadAll(r, n)` then,", "after that, it calls `Close(r, n and waits for the rest to end.", true},
		// The next three pin behaviour the lineMarker rule already had.
		{"break before a dotted list number",
			"There are two parts to the turn handler: 2. the upload is read whole, and then the stages run in order.",
			"There are two parts to the turn handler: 2. the upload is read whole,", "and then the stages run in order.", true},
		{"break before a dash bullet",
			"I checked three things in the handler, - the upload path and the stages, and they all look fine to me.",
			"I checked three things in the handler, - the upload path and the stages,", "and they all look fine to me.", true},
		{"break before a star bullet",
			"I checked three things in the handler, * the upload path and the stages, and they all look fine to me.",
			"I checked three things in the handler, * the upload path and the stages,", "and they all look fine to me.", true},
		{"break before a plus bullet",
			"I checked three things in the handler, + the upload path and the stages, and they all look fine to me.",
			"I checked three things in the handler, + the upload path and the stages,", "and they all look fine to me.", true},
		{"unclosed backtick",
			"The slow part is the call to `ReadAll(r, n) which reads the whole upload, and then it waits for the rest.",
			"The slow part is the call to `ReadAll(r, n) which reads the whole upload, and then it waits for the rest.", "", false},
		{"break before a heading mark",
			"The answer is in the plan under the section: # Task 11 covers the first clip and how it gets cut early.",
			"The answer is in the plan under the section: # Task 11 covers the first clip and how it gets cut early.", "", false},
	}
	for _, c := range cases {
		head, rest, ok := CutFirst(c.in)
		if head != c.head || rest != c.rest || ok != c.ok {
			t.Errorf("%s:\n got  %q | %q | %v\n want %q | %q | %v", c.name, head, rest, ok, c.head, c.rest, c.ok)
		}
	}
}
