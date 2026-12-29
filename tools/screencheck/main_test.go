package main

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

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
		{"choices and code are no bullets", voice + "<screen>[info] x\n## Questions\n" + strings.Repeat("1. a\n", 9) + "  ```\n" + strings.Repeat("- a\n", 9) + "  ```\n-5 degrees\n</screen>", nil},
		{"numbered facts", voice + "<screen>[info] x\n## Facts\n" + strings.Repeat("1. a\n", 9) + "</screen>", []string{"9 bullets, at most 8"}},
		{"choices under a heading of their own", voice + "<screen>[info] x\n" + bullets(6) + "## Question\n### Q1 (Important): Which database?\n1. a\n2. b\n3. c\n</screen>", nil},
		{"a handle in place of the question heading", voice + "<screen>[info] x\n" + bullets(6) + "## **Q1 (Important):** Which one?\n1. a\n2. b\n3. c\n</screen>", nil},
		{"a heading about a quarter", voice + "<screen>[info] x\n## Q4 results\n" + strings.Repeat("1. a\n", 9) + "</screen>", []string{"9 bullets, at most 8"}},
		{"a heading with a q", voice + "<screen>[info] x\n## Quick facts\n" + strings.Repeat("1. a\n", 9) + "</screen>", []string{"9 bullets, at most 8"}},
		{"in a question heading", voice + "<screen>[info] x\n## Question\n### Q1: Two tests fail.</screen>", []string{`voice and screen both say "Two tests fail."`}},
		{"facts under a deeper heading", voice + "<screen>[info] x\n## Question\nQ1: a?\n### Facts\n" + strings.Repeat("1. a\n", 9) + "</screen>", []string{"9 bullets, at most 8"}},
		{"facts after the question", voice + "<screen>[info] x\n### Question\n1. a\n## Facts\n" + strings.Repeat("1. a\n", 9) + "</screen>", []string{"9 bullets, at most 8"}},
		{"bullets under the question", voice + "<screen>[info] x\n## Question\n" + bullets(9) + "</screen>", []string{"9 bullets, at most 8"}},
		{"code on one line", voice + "<screen>[info] x\n```make test```\n" + bullets(9) + "</screen>", []string{"9 bullets, at most 8", "a </screen> is on the screen"}},
		{"code that never closes", voice + "<screen>[info] x\n```\nmake test\n" + bullets(9) + "</screen>", []string{"a </screen> is on the screen", "a code block on the screen never closes"}},
		{"code on one line that hides the end", voice + "<screen>[info] x\n```make test```\n- a\n</screen>\nMore text.", []string{"a </screen> is on the screen"}},
		{"text right after code that hides the end", voice + "<screen>[info] x\n```make test```</screen>\nMore text.", []string{"a </screen> is on the screen"}},
		{"an end tag after a heading", voice + "<screen>[info] x\n```make test```\n## Next</screen>\nMore.", []string{"a </screen> is on the screen"}},
		{"a named end tag", voice + "<screen>[info] x\n- The parser stops at `</screen>` here.</screen>", nil},
		{"a table on the first line", voice + "<screen>| a | b | c | d | e |\n|---|---|---|---|---|\n| 1 | 2 | 3 | 4 | 5 |</screen>", []string{"no Status", "5 table columns, at most 4"}},
		{"code between two tables", voice + "<screen>[info] x\n| a | b |\n|---|---|\n| 1 | 2 |\n```\nx\n```\n| a | b | c | d | e |\n|---|---|---|---|---|\n| 1 | 2 | 3 | 4 | 5 |</screen>", []string{"5 table columns, at most 4"}},
		{"4 columns", voice + "<screen>[info] x\n\n| a | b | c | d |\n|---|---|---|---|\n| 1 | 2 | 3 | 4 |</screen>", nil},
		{"5 columns", voice + "<screen>[info] x\n\na | b | c | d | e\n--- | --- | --- | --- | ---\n1 | 2 | 3 | 4 | 5</screen>", []string{"5 table columns, at most 4"}},
		{"a wide table before a narrow one", voice + "<screen>[info] x\n\n| a | b | c | d | e |\n|---|---|---|---|---|\n| 1 | 2 | 3 | 4 | 5 |\n\n| a | b |\n|---|---|\n| 1 | 2 |</screen>", []string{"5 table columns, at most 4"}},
		{"a pipe in code", voice + "<screen>[info] x\n\n| a | b | c |\n|---|---|---|\n| 1 | `ls | sort | uniq` | 3 |</screen>", nil},
		{"an escaped pipe", voice + "<screen>[info] x\n\n| a | b | c | d \\| e |\n|---|---|---|---|\n| 1 | 2 | 3 | 4 |</screen>", nil},
		{"the same sentence in the status", voice + "<screen>[failed] Two tests fail</screen>", []string{`voice and screen both say "Two tests fail."`}},
		{"in a bullet, with marks", voice + "<screen>[info] x\n- ✗ **The names** are on `screen`. More.</screen>", []string{`voice and screen both say "The names are on screen."`}},
		{"in a table", voice + "<screen>[info] x\n\n| a | b |\n|---|---|\n| 1 | two tests fail! |</screen>", []string{`voice and screen both say "Two tests fail."`}},
		{"only a part of a sentence", voice + "<screen>[failed] Two tests fail in wav.go</screen>", nil},
		{"after a handle", "<spoken>I need one decision. Which database should I use?</spoken><screen>[needs-you] One choice\n\n## Question\n**Q1 (Important):** Which database should I use?\n1. SQLite\n2. Postgres</screen>",
			[]string{`voice and screen both say "Which database should I use?"`}},
		{"behind the same label", "<spoken>On the mini: all the tests pass.</spoken><screen>[info] x\n- ✓ **On the mini:** all the tests pass.</screen>", []string{`voice and screen both say "On the mini: all`}},
		{"behind two labels of its own", "<spoken>On the laptop: all the tests pass.</spoken><screen>[info] x\n- ✓ On the mini: all the tests pass.</screen>", nil},
		{"behind a label on the screen only", "<spoken>All the tests pass.</spoken><screen>[info] x\n- ✓ On the mini: all the tests pass.</screen>", []string{`voice and screen both say "All the tests pass."`}},
		{"behind a label in the voice only", "<spoken>On the mini: all the tests pass.</spoken><screen>[info] x\n- ✓ All the tests pass.</screen>", []string{`voice and screen both say "On the mini: all`}},
		{"behind a file name", "<spoken>All the tests pass.</spoken><screen>[info] x\n- `wav.go`: all the tests pass.</screen>", []string{`voice and screen both say "All the tests pass."`}},
		{"a long start is no label", "<spoken>All the tests pass.</spoken><screen>[info] x\n- What I saw when I ran them on the old mini: all the tests pass.</screen>", nil},
		{"a longer label", "<spoken>All the tests pass.</spoken><screen>[info] x\n- On the old laptop: all the tests pass.</screen>", []string{`voice and screen both say "All the tests pass."`}},
		{"a time is no label", "<spoken>30 in the morning.</spoken><screen>[info] x\n- At 10:30 in the morning.</screen>", nil},
		{"in a heading", voice + "<screen>[info] x\n## Two tests fail\n- a</screen>", []string{`voice and screen both say "Two tests fail."`}},
		{"second on its line, with a link", voice + "<screen>[info] x\n- Look. [The names](http://a.b) are on screen, 2 of them.\n- Look here. The [names](http://a.b) are on screen.</screen>", []string{`voice and screen both say "The names are on screen."`}},
		{"other numbers", "<spoken>There are 2 broken tests.</spoken><screen>[info] There are 3 broken tests.</screen>", nil},
		{"two words", "<spoken>It works. Look at the screen for the rest.</spoken><screen>[done] It works.</screen>", nil},
		{"a very short sentence", "<spoken>Yes. It works now, look at the screen.</spoken><screen>[done] Yes.</screen>", nil},
		{"text before the first tag", "Here it is.\n" + voice + "<screen>[info] x</screen>", []string{"no <spoken>", "no <screen>", "a block does not count"}},
		{"text between the blocks", voice + "Here is more.\n<screen>[info] x</screen>", []string{"no <screen>", "a block does not count"}},
		{"text and a screen on one line", voice + "Here is more. <screen>[info] x</screen>", []string{"no <screen>", "a block does not count"}},
		{"a second screen", voice + "<screen>[failed] 2 of 40</screen><screen>## Facts\n- a</screen>", []string{"a block does not count"}},
		{"both blocks twice", voice + "<screen>[failed] 2 of 40</screen>" + strings.TrimSpace(voice) + "<screen>[info] x</screen>", []string{"a block does not count"}},
		{"two voices and no screen", voice + "More. " + voice, []string{"no <screen>", "a block does not count"}},
		{"a second screen after text", voice + "<screen>[failed] 2 of 40</screen>\nMore. <screen>[info] x</screen>", []string{"a block does not count"}},
		{"a screen tag in code", voice + "<screen>[failed] 2 of 40</screen>The prompt has this:\n```\n<screen>\n```\nand `<screen>` too.", nil},
		{"a second screen that starts with bold", voice + "<screen>[failed] 2 of 40</screen>\nMore.\n<screen>**Facts** two are lost</screen>", []string{"a block does not count"}},
		{"a second screen that starts with a word", voice + "<screen>[failed] 2 of 40</screen>\nMore. <screen> One is lost</screen>", []string{"a block does not count"}},
		{"both tags named", voice + "<screen>[failed] 2 of 40</screen>It reads <spoken>/<screen> tags, and [<screen>], and <screen>", nil},
		{"only the screen in a code block", voice + "```\n<screen>[info] x</screen>\n```", []string{"no <screen>", "a block does not count"}},
		{"the whole reply in a code block", "```\n" + voice + "<screen>[info] x</screen>\n```", []string{"no <spoken>", "no <screen>", "a block does not count"}},
		{"a screen tag before a full stop", voice + "<screen>[failed] 2 of 40</screen>I fixed how the app reads <screen>.", nil},
		{"a screen tag in marks", voice + "<screen>[failed] 2 of 40</screen>Two tags (<screen>), **<screen>** and \"<screen>\", work.", nil},
		{"a screen tag in the other text", voice + "<screen>[failed] 2 of 40</screen>The app reads <screen> as a tag.", nil},
		{"no words for the voice", "<screen>[done]</screen>", []string{"no <spoken>"}},
		{"only a screen tag, after text", "Here it is.\n<screen>[info] x</screen>", []string{"no <spoken>", "no <screen>", "a block does not count"}},
		{"the wrong order", "<screen>[info] x</screen>\n" + voice, []string{"no <spoken>", "a block does not count"}},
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

// The other text of a stream turn holds the messages before a tool too.
func TestTagInAnEarlierMessage(t *testing.T) {
	answer := answerOf(voice + "<screen>[failed] 2 of 40</screen>")
	answer.Reply = "Let me look.\n\n<spoken>I am reading the parser.</spoken>"
	if got := shapeOf(answer).problems(); len(got) > 0 {
		t.Errorf("a good answer: %q", got)
	}
}

func TestInformation(t *testing.T) {
	got := shapeOf(answerOf(realQuestion))
	want := shape{hasSpoken: true, hasScreen: true, hasStatus: true, bullets: 3, words: 39, sentences: 4, questions: 1, nextLines: 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	got = shapeOf(answerOf(voice + "<screen>[needs-you] x\nReally?\n## **Questions:**\nQ1: A or B?\n### Q2: C or D?\n1. E?\n### Q3 (Minor)\n## Next\nOne.\n\nTwo.\n</screen>"))
	if got.questions != 2 || got.nextLines != 2 {
		t.Errorf("two questions and two lines: %+v", got)
	}
}

func TestCheck(t *testing.T) {
	const good, bad = voice + "<screen>[failed] 2 of 40</screen>", "No blocks at all here."
	asked := time.Date(2026, 3, 4, 15, 6, 0, 0, time.Local)
	report := func(t *testing.T, replies ...string) string {
		t.Helper()
		dir := t.TempDir()
		write := func(ev agui.Event) {
			if err := turnlog.Append(dir, "ernie", ev); err != nil {
				t.Fatal(err)
			}
		}
		finished := func(result agui.TurnResult) agui.Event {
			return agui.Event{Type: agui.RunFinished, Timestamp: asked.UnixMilli(), ThreadID: "ernie", RunID: turnlog.NewTurnID(), Result: &result}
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
			result.Note = "no audio: x"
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
		wantText(t, got, "SHAPE: PASS. 9 of 10 are good, and the check needs 9.", "== 1. Question 1 (", "== 10. Question 10 (", "BAD: no <screen> block",
			"| words sentences questions next replay\n1 good yes yes 0 0 0 ok | 8 2 0 0 yes\n", "\n10 BAD NO - 0 0 0 ok | 5 1 0 0 NO\n",
			"Said before the answer: Let me look.\nVoice: Two tests fail. The names are on screen.\n    | [failed] 2 of 40\n")
		if strings.Contains(got, "left out") || strings.Contains(got, "Port 8080") || strings.Contains(got, "didn't catch") {
			t.Errorf("other lines in the report:\n%s", got)
		}
	})
	// Each column has a number of its own, and each line of a report shows.
	t.Run("one full row", func(t *testing.T) {
		messy := "<spoken>One thing is broken. The names are on screen. Which one first? Tell me now please.</spoken><screen>Tests\n\n" +
			"| a | b | c | d | e | f |\n|---|---|---|---|---|---|\n| 1 | 2 | 3 | 4 | 5 | One thing is broken |\n" + strings.Repeat("- x\n", 9) +
			"## Question\nQ1: Which one first?\nOr both?\nOr none?\n## Next\n" + strings.Repeat("Go.\n", 5) + "</screen>\nMore   text."
		got := report(t, messy, "Here it is.\n"+good, voice+"<screen>[info] x\n```make```\n</screen>", voice+"<screen>[info] x\n```\nmake")
		wantText(t, got, "\n1 BAD yes NO 9 6 2 ok | 16 4 3 5 yes\n", "\n2 BAD NO - 0 0 0 BAD | ", "\n3 BAD yes yes 0 0 0 BAD | ", "\n4 BAD yes yes 0 0 0 BAD | ", "BAD: 9 bullets", "BAD: 6 table columns",
			`BAD: voice and screen both say "One thing is broken."`, "\nOutside the blocks: More text.\n", "\nNote: no audio: x\n", " (Mar 4 15:06)\n")
	})
	t.Run("eight good ones", func(t *testing.T) {
		wantText(t, report(t, append(repeat(8, good), bad, bad)...), "SHAPE: NOT PASSED. 8 of 10 are good")
	})
	t.Run("too few", func(t *testing.T) {
		wantText(t, report(t, append(repeat(8, good), "failed", good, "old")...), "SHAPE: NOT DONE. 9 of 9 are good", "1 failed turn(s)", "1 old answer(s)")
	})
	t.Run("only the last ten", func(t *testing.T) {
		got := report(t, append(append(repeat(3, bad), "old", "failed"), repeat(10, good)...)...)
		wantText(t, got, "SHAPE: PASS. 10 of 10 are good, and", "== 1. Question 6 (")
		if strings.Contains(got, "left out") {
			t.Errorf("older lines count:\n%s", got)
		}
	})
	t.Run("nothing to check", func(t *testing.T) {
		dir := t.TempDir()
		if err := check(&strings.Builder{}, dir, "ernie"); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a log that does not exist: %v", err)
		}
		if err := turnlog.ResetSession(dir, "ernie"); err != nil {
			t.Fatal(err)
		}
		if err := check(&strings.Builder{}, dir, "ernie"); err == nil || !strings.Contains(err.Error(), "no answer with a screen") {
			t.Errorf("a log with no answers: %v", err)
		}
	})
}
