package speech

import "testing"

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
