package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/wormholecowboy/voice-server-test/internal/agent"
	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/turnlog"
)

// answerOf is what the server writes in the log for a reply of Claude.
func answerOf(raw string) agui.TurnResult {
	ans := agent.SplitReply(raw, false)
	spoken := agent.OneLine(ans.Spoken)
	return agui.TurnResult{SessionID: "s", Transcript: "Do the tests pass?", Reply: ans.Other, Spoken: spoken, SpokenFallback: ans.SpokenFallback,
		Screen: ans.Screen, ScreenFallback: ans.ScreenFallback, ScreenSpoken: spoken, ScreenAudio: "t_1.wav"}
}

const (
	voice = "<spoken>Two tests fail. The names are on screen.</spoken>\n\n"
	// A real answer from Gate 0 (docs/plan/benchmarks/two-channels-device.md).
	realQuestion = `<spoken>I have three questions. I'll ask them one at a time. The first one matters most: does only you use the notes on one computer, or do other people or devices need them too? Pick a number on screen.</spoken>

<screen>
[needs-you] I need 3 answers before I pick a database. This is the first.

## Facts
- ~ This answer decides between a local file database and a database server.
- ~ Later questions: Q2 asks about extra fields (dates, tags, search). Q3 asks about moving the 4 existing notes.
- ✓ I changed no files.

## Question
**Q1/3 🟠 (Important):** Who uses the notes, and where?
1. Only me, on this computer.
2. Only me, on more than one device.
3. Other people too, at the same time?

## Next
After your answer, I ask Q2.
</screen>`
)

func TestProblems(t *testing.T) {
	bullets := func(n int) string { return strings.Repeat("- ✓ a fact\n", n) }
	for _, c := range []struct {
		name, raw string
		want      []string // the start of each problem
	}{
		{"good", voice + "<screen>[failed] 2 of 40 tests fail\n\n## Facts\n- ✓ `TestJoin` fails</screen>", nil},
		{"a real answer", realQuestion, nil},
		{"no blocks", "Two tests fail. The names are here.", []string{"no <spoken>", "no <screen>"}},
		{"no screen", voice, []string{"no <screen>"}},
		{"a screen with no tag", "<spoken>Two tests fail.\n[failed] 2 of 40 tests", []string{"no <screen>"}},
		{"no voice", "<screen>[failed] 2 of 40 tests fail</screen>", []string{"no <spoken>"}},
		{"no status", voice + "<screen>## Facts\n- ✓ a fact</screen>", []string{"no Status"}},
		{"status not first", voice + "<screen>Tests:\n[failed] 2 of 40</screen>", []string{"no Status"}},
		{"8 bullets", voice + "<screen>[failed] 2 of 40\n" + bullets(8) + "</screen>", nil},
		{"9 bullets", voice + "<screen>[failed] 2 of 40\n" + bullets(9) + "</screen>", []string{"9 bullets, at most 8"}},
		{"bullets of all kinds", voice + "<screen>[info] x\n" + strings.Repeat("* a\n+ b\n  - c\n• d\n", 3) + "</screen>", []string{"12 bullets"}},
		{"numbered lines and code are no bullets", voice + "<screen>[info] x\n" + strings.Repeat("1. a\n", 9) + "```\n" + strings.Repeat("- a\n", 9) + "```\n-5 degrees\n</screen>", nil},
		{"4 columns", voice + "<screen>[info] x\n\n| a | b | c | d |\n|---|---|---|---|\n| 1 | 2 | 3 | 4 |</screen>", nil},
		{"5 columns", voice + "<screen>[info] x\n\na | b | c | d | e\n--- | --- | --- | --- | ---\n1 | 2 | 3 | 4 | 5</screen>", []string{"5 table columns, at most 4"}},
		{"an escaped pipe", voice + "<screen>[info] x\n\n| a | b | c | d |\n|---|---|---|---|\n| 1 | 2 | 3 | 4 \\| 5 |</screen>", nil},
		{"the same sentence in the status", voice + "<screen>[failed] Two tests fail</screen>", []string{`voice and screen both say "Two tests fail."`}},
		{"in a bullet, with marks", voice + "<screen>[info] x\n- ✗ **The names** are on `screen`. More.</screen>", []string{`voice and screen both say "The names are on screen."`}},
		{"in a table", voice + "<screen>[info] x\n\n| a | b |\n|---|---|\n| 1 | two tests fail! |</screen>", []string{`voice and screen both say "Two tests fail."`}},
		{"only a part of a sentence", voice + "<screen>[failed] Two tests fail in wav.go</screen>", nil},
		{"a very short sentence", "<spoken>Yes. It works now, look at the screen.</spoken><screen>[done] Yes.</screen>", nil},
		{"text before the first tag", "Here it is.\n" + voice + "<screen>[info] x</screen>", []string{"no <spoken>", "no <screen>", "text before"}},
		{"the wrong order", "<screen>[info] x</screen>\n" + voice, []string{"no <spoken>", "text before"}},
	} {
		got := shapeOf(answerOf(c.raw)).problems()
		isSame := len(got) == len(c.want)
		for i := 0; isSame && i < len(got); i++ {
			isSame = strings.HasPrefix(got[i], c.want[i])
		}
		if !isSame {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
}

func TestInformation(t *testing.T) {
	got := shapeOf(answerOf(realQuestion))
	want := shape{hasSpoken: true, hasScreen: true, hasStatus: true, bullets: 3, words: 39, sentences: 4, questions: 1, nextLines: 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	got = shapeOf(answerOf(voice + "<screen>[needs-you] x\n## Question\nQ1: A or B?\nQ2: C or D?\n## Next\nOne.\n\nTwo.\n</screen>"))
	if got.questions != 2 || got.nextLines != 2 {
		t.Errorf("two questions and two lines: %+v", got)
	}
}

func TestCheck(t *testing.T) {
	const good, bad = voice + "<screen>[failed] 2 of 40</screen>", "No blocks at all here."
	report := func(t *testing.T, replies ...string) string {
		t.Helper()
		dir := t.TempDir()
		write := func(ev agui.Event) {
			if err := turnlog.Append(dir, "ernie", ev); err != nil {
				t.Fatal(err)
			}
		}
		finished := func(result agui.TurnResult) agui.Event {
			return agui.Event{Type: agui.RunFinished, ThreadID: "ernie", RunID: turnlog.NewTurnID(), Result: &result}
		}
		for i, raw := range replies {
			switch raw {
			case "failed":
				write(agui.Event{Type: agui.RunError, Message: "timed out", Metadata: &agui.ErrorMetadata{ThreadID: "ernie"}})
				continue
			case "old":
				write(finished(agui.TurnResult{Reply: "An answer from before screens existed."}))
				continue
			}
			result := answerOf(raw)
			result.Transcript = fmt.Sprintf("Question %d", i+1)
			result.Spoken = "Let me look. " + result.Spoken
			if raw == bad {
				result.ScreenAudio = ""
			}
			write(finished(result))
			// None of these is an answer to check.
			write(finished(agui.TurnResult{Reply: "I didn't catch that.", Note: agui.NoteNoSpeech}))
			write(finished(agui.TurnResult{Spoken: "Port 8080.", FollowUp: true}))
		}
		var out strings.Builder
		if err := check(&out, dir, "ernie"); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	repeat := func(n int, raw string) []string {
		var out []string
		for range n {
			out = append(out, raw)
		}
		return out
	}
	wantText := func(t *testing.T, report string, parts ...string) {
		t.Helper()
		var squeezed strings.Builder // the table without its padding
		for _, line := range strings.Split(report, "\n") {
			squeezed.WriteString(strings.Join(strings.Fields(line), " ") + "\n")
		}
		for _, part := range parts {
			if !strings.Contains(report, part) && !strings.Contains(squeezed.String(), part) {
				t.Errorf("no %q in the report:\n%s", part, report)
			}
		}
	}

	t.Run("nine good ones", func(t *testing.T) {
		got := report(t, append(repeat(9, good), bad)...)
		wantText(t, got, "SHAPE: PASS. 9 of 10 are good.", "== 1. Question 1 (", "== 10. Question 10 (", "BAD: no <screen> block",
			"| words sentences questions next replay\n1 good yes yes 0 0 0 ok | 8 2 0 0 yes\n", "\n10 BAD NO yes 0 0 0 ok | 5 1 0 0 NO\n",
			"Voice before a tool: Let me look.\nVoice: Two tests fail. The names are on screen.\n    | [failed] 2 of 40\n")
		if strings.Contains(got, "left out") || strings.Contains(got, "Port 8080") || strings.Contains(got, "didn't catch") {
			t.Errorf("other lines in the report:\n%s", got)
		}
	})
	t.Run("eight good ones", func(t *testing.T) {
		wantText(t, report(t, append(repeat(8, good), bad, bad)...), "SHAPE: NOT PASSED. 8 of 10 are good")
	})
	t.Run("too few", func(t *testing.T) {
		wantText(t, report(t, append(repeat(8, good), "failed", good, "old")...), "SHAPE: NOT DONE. 9 of 9 are good", "1 failed turn(s)", "1 old answer(s)")
	})
	t.Run("only the last ten", func(t *testing.T) {
		got := report(t, append(append(repeat(3, bad), "old", "failed"), repeat(10, good)...)...)
		wantText(t, got, "SHAPE: PASS. 10 of 10 are good.", "== 1. Question 6 (")
		if strings.Contains(got, "left out") {
			t.Errorf("older lines count:\n%s", got)
		}
	})
	t.Run("nothing to check", func(t *testing.T) {
		dir := t.TempDir()
		if err := check(&strings.Builder{}, dir, "ernie"); err == nil {
			t.Error("no error for a log that does not exist")
		}
		if err := turnlog.ResetSession(dir, "ernie"); err != nil {
			t.Fatal(err)
		}
		if err := check(&strings.Builder{}, dir, "ernie"); err == nil || !strings.Contains(err.Error(), "no answer with a screen") {
			t.Errorf("a log with no answers: %v", err)
		}
	})
}
