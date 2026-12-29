package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wormholecowboy/voice-server-test/internal/speech"
)

// TestRecordedStream reads a stream recorded from a real claude (see
// docs/plan/benchmarks/two-channels-device.md) and prints what the parser made
// of it. It runs only when VOICE_STREAM_FILE is set:
//
//	VOICE_STREAM_FILE=/tmp/real-stream.jsonl go test -count=1 ./internal/agent/ -run TestRecordedStream -v
//
// A line with "PROBLEM: " names what the server does not expect of Claude, and
// one with "LOOK: " what a person must listen to.
func TestRecordedStream(t *testing.T) {
	file := os.Getenv("VOICE_STREAM_FILE")
	if file == "" {
		t.Skip("VOICE_STREAM_FILE not set")
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join("../..", file) // relative to the checkout, not this package
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := os.ReadFile(abs)
	if err != nil {
		t.Fatal(err)
	}
	// First, because a turn that broke off is the one that needs the ids.
	problems, looks := readRecording(recorded)
	for _, problem := range problems {
		t.Errorf("PROBLEM: %s (Task 4 review C1)", problem)
	}
	for _, look := range looks {
		t.Logf("LOOK: %s", look)
	}
	o, _ := streamOpts(t, abs)
	c := &capture{}
	res, err := AskStream(context.Background(), o, "t_rec", c.emit, c.speak)
	if err != nil {
		t.Fatalf("AskStream: %v", err)
	}
	for i, e := range c.evs {
		b, _ := json.Marshal(e)
		t.Logf("%3d %s", i, b)
	}
	checkPairs(t, c.evs)
	for i, s := range c.said {
		t.Logf("spoken %d (message %d): %q", i, c.saidIn[i], s)
	}
	t.Logf("reply %q", res.Reply)
	t.Logf("screen (built by the server: %v)\n%s", res.ScreenFallback, res.Screen)
	t.Logf("steps %q", res.Steps)
	t.Logf("session %q, cost %.4f, fallback %v, tools %v", res.SessionID, res.SessionCostUSD, res.SpokenFallback, res.ToolCalls)
	if res.SessionID == "" || res.ScreenSpoken == "" {
		t.Error("no session id or no answer: the result line was not found or not read")
	}
	checkNoTags(t, c, res)
	if len(c.said) == 0 {
		t.Error("nothing was spoken")
	}
	if !hasReplay(c, res) {
		t.Error("PROBLEM: no sentence of the final message was spoken, so Replay is off (Task 6 review A1)")
	}
}

// hasReplay reports whether a sentence of the final message was spoken.
func hasReplay(c *capture, res StreamResult) bool {
	return slices.ContainsFunc(c.saidIn, func(message int) bool { return slices.Contains(res.FinalTexts, message) })
}

// readRecording checks what a recording alone can tell.
func readRecording(recorded []byte) (problems, looks []string) {
	return idProblems(recorded), textLooks(recorded)
}

// recordedLines calls each with every line of a recording that is not from a subagent.
func recordedLines(recorded []byte, each func(number int, l streamLine)) {
	for i, text := range strings.Split(string(recorded), "\n") {
		var l streamLine
		if json.Unmarshal([]byte(text), &l) == nil && isNull(l.ParentToolUseID) {
			each(i+1, l)
		}
	}
}

// idProblems checks a recording for what the parser relies on when a message
// breaks off: the copy of a streamed message has the id of that message (Task 4
// review C1). A message that came with no stream events has nothing to compare.
func idProblems(recorded []byte) []string {
	var problems []string
	streaming, isOpen, compared, isWhole := "", false, 0, false
	recordedLines(recorded, func(number int, l streamLine) {
		var ev apiEvent
		if json.Unmarshal(l.Event, &ev) == nil {
			switch ev.Type {
			case "message_start":
				streaming, isOpen = "", true
				if ev.Message != nil {
					streaming = ev.Message.ID
				}
			case "message_stop":
				isOpen = false
			}
		}
		var m message
		if l.Type != "assistant" || !isOpen || json.Unmarshal(l.Message, &m) != nil {
			return
		}
		compared++
		if m.ID == "" || m.ID != streaming {
			problems = append(problems, fmt.Sprintf("line %d: the copy of a message has the id %q, but %q was streaming", number, m.ID, streaming))
		}
	})
	// A turn that was stopped or failed can end before the first copy. Its result
	// line is an error.
	for _, line := range strings.Split(string(recorded), "\n") {
		var result struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			IsError bool   `json:"is_error"`
		}
		if json.Unmarshal([]byte(line), &result) == nil && result.Type == "result" {
			isWhole = result.Subtype == "success" && !result.IsError
		}
	}
	if compared == 0 && isWhole {
		problems = append(problems, "no message with a copy: the ids could not be compared")
	}
	return problems
}

// textLooks names the voice blocks that can sound wrong: with a line break in
// them (Task 5 review B1), or cut by the hard stop (D2). It also names a block
// that does not count, so its text is on a screen of the server's or only in the
// debug tab, and a tag that the voice names.
func textLooks(recorded []byte) []string {
	var looks []string
	recordedLines(recorded, func(_ int, l streamLine) {
		var m message
		var items []contentBlock
		if l.Type != "assistant" || json.Unmarshal(l.Message, &m) != nil || json.Unmarshal(m.Content, &items) != nil {
			return
		}
		for _, item := range items {
			if item.Type != "text" {
				continue
			}
			parts := speech.SplitReply(item.Text, false)
			if spoken := strings.TrimSpace(parts.Spoken); strings.Contains(spoken, "\n") {
				looks = append(looks, fmt.Sprintf("the voice has a line break, listen for a missing pause: %q", spoken))
			}
			if rest := strings.TrimSpace(parts.Rest); rest != "" {
				looks = append(looks, fmt.Sprintf("the server stopped the voice, and this went to the screen: %q", rest))
			}
			if blockTag.MatchString(codeText.ReplaceAllString(parts.Spoken, "")) {
				looks = append(looks, fmt.Sprintf("the voice has a tag in it, listen to what it reads there: %q", strings.TrimSpace(parts.Spoken)))
			}
			if other := strings.TrimSpace(parts.Other); hasTag(other) {
				looks = append(looks, fmt.Sprintf("a block does not count, look where the app shows this: %q", other))
			}
		}
	})
	return looks
}

func TestRecordingChecks(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		recorded, err := os.ReadFile(testdata(name))
		if err != nil {
			t.Fatal(err)
		}
		return string(recorded)
	}
	good := read("claude-stream-screen-tool.jsonl")
	copyOf := func(message, id, text string) string {
		return fmt.Sprintf(`{"type":"assistant","message":{"id":%q,"content":[{"type":"text","text":%q}]},"parent_tool_use_id":%s}`+"\n", id, text, message)
	}
	for _, c := range []struct {
		name, recorded string
		problem, look  string // a part of the only line; "" for none
	}{
		{"good", good, "", ""},
		{"another id", strings.Replace(good, `"type":"assistant","message":{"id":"msg_3"`, `"type":"assistant","message":{"id":"msg_4"`, 1), `"msg_4", but "msg_3"`, ""},
		{"no id", strings.Replace(good, `"type":"assistant","message":{"id":"msg_3"`, `"type":"assistant","message":{"id":""`, 1), `"", but "msg_3"`, ""},
		{"a subagent in between", strings.Replace(good, `{"type":"assistant"`, copyOf(`"toolu_9"`, "msg_9", "<spoken>a\nb</spoken>")+`{"type":"assistant"`, 1), "", ""},
		{"a message with no stream events", good + copyOf("null", "msg_9", "<spoken>All is well.</spoken>"), "", ""},
		{"stopped early", copyOf("null", "msg_9", "<spoken>All is well.</spoken>"), "", ""},
		{"stopped early, with a result line", copyOf("null", "msg_9", "<spoken>All is well.</spoken>") + `{"type":"result","subtype":"error_during_execution"}`, "", ""},
		{"a usage limit", copyOf("null", "msg_9", "Usage limit reached") + `{"type":"result","subtype":"success","is_error":true}`, "", ""},
		{"a tag in the voice", good + copyOf("null", "msg_9", "<spoken>The names are on screen <screen> two tests fail.</spoken>"), "", "the voice has a tag in it"},
		{"a tag in code in the voice", good + copyOf("null", "msg_9", "<spoken>The app reads `<screen>` as a tag.</spoken>"), "", ""},
		{"nothing to compare", copyOf("null", "msg_9", "<spoken>All is well.</spoken>") + `{"type":"result","subtype":"success"}`, "could not be compared", ""},
		{"a line break", good + copyOf("null", "msg_9", "<spoken>\nTwo tests fail\nThe names are on screen.\n</spoken>"), "", `line break, listen for a missing pause: "Two tests fail\nThe`},
		{"a second screen", good + copyOf("null", "msg_9", "<spoken>Two tests fail.</spoken><screen>[failed] 2 of 40</screen><screen>- a</screen>"), "", `does not count, look where the app shows this: "<screen>- a</screen>"`},
		{"other text", good + copyOf("null", "msg_9", "Let me look."), "", ""},
		{"a voice that was cut", good + copyOf("null", "msg_9", "<spoken>Two tests fail. [failed] 2 of 40</spoken>"), "", `this went to the screen: "[failed] 2 of 40"`},
	} {
		wantOne := func(what string, got []string, part string) {
			t.Helper()
			if part == "" && len(got) > 0 || part != "" && (len(got) != 1 || !strings.Contains(got[0], part)) {
				t.Errorf("%s: %s %q, want %q", c.name, what, got, part)
			}
		}
		problems, looks := readRecording([]byte(c.recorded))
		wantOne("problems", problems, c.problem)
		wantOne("looks", looks, c.look)
	}

	said := &capture{saidIn: []int{0, 2}}
	if !hasReplay(said, StreamResult{FinalTexts: []int{1, 2}}) || hasReplay(said, StreamResult{FinalTexts: []int{1, 3}}) {
		t.Error("Replay depends on a spoken sentence of the final message")
	}
}
