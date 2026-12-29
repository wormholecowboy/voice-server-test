package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/speech"
	"github.com/wormholecowboy/voice-server-test/internal/stage"
)

func testdata(name string) string {
	p, _ := filepath.Abs(filepath.Join("../../testdata", name))
	return p
}

type capture struct {
	evs    []agui.Event
	said   []string
	saidIn []int // the message index of each sentence in said
}

func (c *capture) emit(ev agui.Event) { c.evs = append(c.evs, ev) }
func (c *capture) speak(message int, s string) {
	c.said = append(c.said, s)
	c.saidIn = append(c.saidIn, message)
}

func (c *capture) types() []string {
	var out []string
	for _, e := range c.evs {
		out = append(out, e.Type)
	}
	return out
}

// text joins the content deltas of one message.
func (c *capture) text(id string) string {
	var b strings.Builder
	for _, e := range c.evs {
		if e.Type == agui.TextMessageContent && e.MessageID == id {
			b.WriteString(e.Delta)
		}
	}
	return b.String()
}

// screen joins the voice.screen deltas of one message.
func (c *capture) screen(id string) string {
	var b strings.Builder
	for _, e := range c.evs {
		var v agui.ScreenValue
		if e.Name == agui.Screen && json.Unmarshal(e.Value, &v) == nil && v.MessageID == id {
			b.WriteString(v.Delta)
		}
	}
	return b.String()
}

// steps are the texts of the voice.step events, in order.
func (c *capture) steps() []string {
	var out []string
	for _, e := range c.evs {
		var v agui.StepValue
		if e.Name == agui.Step && json.Unmarshal(e.Value, &v) == nil {
			out = append(out, v.Text)
		}
	}
	return out
}

// checkNoTags checks that no block tag got into the voice or a screen, streamed
// or final. The other text and the tool arguments may hold tags.
func checkNoTags(t *testing.T, c *capture, res StreamResult) {
	t.Helper()
	texts := append([]string{res.Screen, res.ScreenSpoken, res.Spoken}, c.said...)
	for _, e := range c.evs {
		if e.Type == agui.TextMessageStart {
			texts = append(texts, c.screen(e.MessageID))
		}
	}
	for _, text := range texts {
		if blockTag.MatchString(text) {
			t.Errorf("a tag is left in %q", text)
		}
	}
}

// checkPairs checks AG-UI's rules: every START has one END with the same
// id after it, content, screen text and args sit between them, no delta is
// empty, and each finished tool call has one voice.step right after it (a call
// that was cut has none).
func checkPairs(t *testing.T, evs []agui.Event) {
	t.Helper()
	open := map[string]bool{}
	ended := map[string]bool{}
	for i, e := range evs {
		if e.Name == agui.Screen {
			var v agui.ScreenValue
			if json.Unmarshal(e.Value, &v) != nil || !open["m"+v.MessageID] || v.Delta == "" {
				t.Errorf("event %d: voice.screen outside its message or empty: %s", i, e.Value)
			}
		}
		if e.Name == agui.Step {
			var v agui.StepValue
			afterTool := i > 0 && evs[i-1].Type == agui.ToolCallEnd
			if !afterTool || json.Unmarshal(e.Value, &v) != nil || v.ToolCallID != evs[i-1].ToolCallID || v.Text == "" {
				t.Errorf("event %d: voice.step %s is not right after its TOOL_CALL_END", i, e.Value)
			}
		}
		switch e.Type {
		case agui.TextMessageStart:
			open["m"+e.MessageID] = true
		case agui.TextMessageContent:
			if !open["m"+e.MessageID] || e.Delta == "" {
				t.Errorf("event %d: content outside its message or empty: %+v", i, e)
			}
		case agui.TextMessageEnd:
			if !open["m"+e.MessageID] {
				t.Errorf("event %d: END without START: %+v", i, e)
			}
			delete(open, "m"+e.MessageID)
			ended["m"+e.MessageID] = true
		case agui.ToolCallStart:
			open["t"+e.ToolCallID] = true
		case agui.ToolCallArgs:
			if !open["t"+e.ToolCallID] || e.Delta == "" {
				t.Errorf("event %d: args outside the call or empty: %+v", i, e)
			}
		case agui.ToolCallEnd:
			if !open["t"+e.ToolCallID] {
				t.Errorf("event %d: TOOL_CALL_END without START: %+v", i, e)
			}
			delete(open, "t"+e.ToolCallID)
		}
	}
	if len(open) != 0 {
		t.Errorf("not closed: %v", open)
	}
}

// parse feeds lines to a parser directly, without a process.
func parse(lines ...string) (*streamParser, *capture) { return parseTurn(false, lines...) }

func parseTurn(followUp bool, lines ...string) (*streamParser, *capture) {
	c := &capture{}
	p := newStreamParser("t_x", followUp, c.emit, c.speak)
	for _, l := range lines {
		p.line([]byte(l))
	}
	p.closeAll()
	return p, c
}

func se(ev string) string {
	return `{"type":"stream_event","event":` + ev + `,"parent_tool_use_id":null,"session_id":"s"}`
}

func textDelta(i int, s string) string {
	b, _ := json.Marshal(s)
	return se(`{"type":"content_block_delta","index":` + itoa(i) + `,"delta":{"type":"text_delta","text":` + string(b) + `}}`)
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func resultLine(text string) string {
	b, _ := json.Marshal(text)
	return `{"type":"result","subtype":"success","is_error":false,"result":` + string(b) + `,"session_id":"s","total_cost_usd":0.5}`
}

var (
	msgStart  = se(`{"type":"message_start","message":{"id":"m","content":[]}}`)
	msgStop   = se(`{"type":"message_stop"}`)
	textStart = func(i int) string {
		return se(`{"type":"content_block_start","index":` + itoa(i) + `,"content_block":{"type":"text","text":""}}`)
	}
	blockStop = func(i int) string { return se(`{"type":"content_block_stop","index":` + itoa(i) + `}`) }
	toolStart = func(i int, id, name string) string {
		return se(`{"type":"content_block_start","index":` + itoa(i) + `,"content_block":{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":{}}}`)
	}
)

func streamOpts(t *testing.T, file string) (Opts, string) {
	o, argsFile := setup(t)
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", file)
	t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0")
	return o, argsFile
}

func TestStreamTextTurn(t *testing.T) {
	o, argsFile := streamOpts(t, testdata("claude-stream-text.jsonl"))
	c := &capture{}
	res, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	if err != nil {
		t.Fatal(err)
	}
	checkPairs(t, c.evs)
	if got := c.types(); got[0] != agui.TextMessageStart || got[len(got)-1] != agui.TextMessageEnd {
		t.Errorf("types %v", got)
	}
	// Deltas in order, tags removed, the assistant copy not doubled.
	if got := c.text("t_1_m0"); got != "Here is the **full answer** with `main.go` in it." {
		t.Errorf("display %q", got)
	}
	if !reflect.DeepEqual(c.said, []string{"Hello from the fake stream.", "It has two spoken sentences."}) {
		t.Errorf("said %q", c.said)
	}
	if res.Reply != "Here is the **full answer** with `main.go` in it." || strings.Contains(res.Reply, "spoken>") {
		t.Errorf("reply %q", res.Reply)
	}
	if res.Spoken != "Hello from the fake stream. It has two spoken sentences." || res.SpokenFallback {
		t.Errorf("spoken %q fallback %v", res.Spoken, res.SpokenFallback)
	}
	if res.SessionID != "sess-fake-1" || res.SessionCostUSD != 0.03 || res.Usage == nil || res.Usage.CachedInputTokens != 1000 {
		t.Errorf("result fields %+v", res.Result)
	}
	args := calls(t, argsFile)[0]
	if v, _ := flag(args, "--output-format"); v != "stream-json" {
		t.Errorf("--output-format = %q", v)
	}
	for _, f := range []string{"--verbose", "--include-partial-messages"} {
		if !contains(args, f) {
			t.Errorf("%s missing: %q", f, args)
		}
	}
	if v, _ := flag(args, "--permission-prompts"); v != "none" {
		t.Errorf("--permission-prompts = %q", v)
	}
	if v, _ := flag(args, "--append-system-prompt"); v != SystemPrompt {
		t.Errorf("--append-system-prompt = %q", v)
	}
	if in := stdinOf(args); in != "what changed?" {
		t.Errorf("stdin = %q", in)
	}
}

func contains(args []string, s string) bool {
	for _, a := range args {
		if a == s {
			return true
		}
	}
	return false
}

func TestStreamToolTurn(t *testing.T) {
	o, _ := streamOpts(t, testdata("claude-stream-tool.jsonl"))
	c := &capture{}
	res, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	if err != nil {
		t.Fatal(err)
	}
	checkPairs(t, c.evs)
	want := []string{
		agui.TextMessageStart, agui.TextMessageEnd,
		agui.ToolCallStart, agui.ToolCallArgs, agui.ToolCallArgs, agui.ToolCallEnd, agui.Custom,
		agui.ToolCallResult,
		agui.TextMessageStart,
	}
	if got := c.types(); !reflect.DeepEqual(got[:len(want)], want) || got[len(got)-1] != agui.TextMessageEnd {
		t.Errorf("types %v", got)
	}
	var start, result agui.Event
	var args string
	for _, e := range c.evs {
		switch e.Type {
		case agui.ToolCallStart:
			start = e
		case agui.ToolCallArgs:
			args += e.Delta
		case agui.ToolCallResult:
			result = e
		}
	}
	if start.ToolCallID != "toolu_01" || start.ToolCallName != "Read" || start.ParentMessageID != "t_1_m0" {
		t.Errorf("start %+v", start)
	}
	if args != `{"file_path": "/repo/config.json"}` {
		t.Errorf("args %q", args)
	}
	if result.ToolCallID != "toolu_01" || result.MessageID != "t_1_tr0" || result.Role != "tool" || !strings.Contains(result.Content, "8080") {
		t.Errorf("result %+v", result)
	}
	// The pre-tool cue is spoken first, and is no text for the debug tab.
	if len(c.said) < 2 || c.said[0] != "Let me check the config files." {
		t.Errorf("said %q", c.said)
	}
	if c.text("t_1_m0") != "" {
		t.Errorf("cue sent as text too: %q", c.text("t_1_m0"))
	}
	if !strings.HasPrefix(c.text("t_1_m1"), "The config sets") || res.Reply != c.text("t_1_m1") {
		t.Errorf("answer %q reply %q", c.text("t_1_m1"), res.Reply)
	}
	if !reflect.DeepEqual(res.ToolCalls, []string{"Read"}) || res.SpokenFallback {
		t.Errorf("tools %v fallback %v", res.ToolCalls, res.SpokenFallback)
	}
}

func TestStreamBlockWithoutDeltasUsesAssistantCopy(t *testing.T) {
	text := "<spoken>All good on the server side.</spoken> Done here."
	copyLine := `{"type":"assistant","message":{"content":[{"type":"text","text":` + quote(text) + `}]},"parent_tool_use_id":null}`
	p, c := parse(msgStart, textStart(0), copyLine, blockStop(0), msgStop, resultLine(text))
	checkPairs(t, c.evs)
	if got := c.text("t_x_m0"); got != "Done here." {
		t.Errorf("display %q", got)
	}
	if !reflect.DeepEqual(c.said, []string{"All good on the server side."}) {
		t.Errorf("said %q", c.said)
	}
	if res := p.finish(); res.Reply != "Done here." || res.SpokenFallback {
		t.Errorf("res %+v", res)
	}
}

func TestStreamWholeMessageWithoutStreamEvents(t *testing.T) {
	text := "<spoken>A whole message at once.</spoken> Body."
	_, c := parse(`{"type":"assistant","message":{"content":[{"type":"text","text":`+quote(text)+`}]},"parent_tool_use_id":null}`, resultLine(text))
	checkPairs(t, c.evs)
	if got := c.types(); !reflect.DeepEqual(got, []string{agui.TextMessageStart, agui.TextMessageContent, agui.TextMessageEnd}) {
		t.Errorf("types %v", got)
	}
	if len(c.said) != 1 {
		t.Errorf("said %q", c.said)
	}
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestStreamSkipsSubagentsAndThinking(t *testing.T) {
	sub := `{"type":"assistant","message":{"content":[{"type":"text","text":"<spoken>Subagent talking.</spoken>"},{"type":"tool_use","id":"toolu_sub","name":"Bash","input":{"command":"ls"}}]},"parent_tool_use_id":"toolu_task"}`
	subResult := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_sub","content":"files"}]},"parent_tool_use_id":"toolu_task"}`
	subDelta := `{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"x"}},"parent_tool_use_id":"toolu_task"}`
	thinking := se(`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`)
	thinkDelta := se(`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hmm"}}`)
	p, c := parse(msgStart, thinking, thinkDelta, blockStop(0), textStart(1), textDelta(1, "Plain answer."), sub, subResult, subDelta, blockStop(1), msgStop,
		`not json at all`, `{"type":"system","subtype":"api_retry","attempt":1}`, resultLine("Plain answer."))
	checkPairs(t, c.evs)
	for _, e := range c.evs {
		if strings.HasPrefix(e.Type, "TOOL_CALL") {
			t.Errorf("subagent tool event: %+v", e)
		}
	}
	if got := c.text("t_x_m0"); got != "Plain answer." {
		t.Errorf("display %q", got)
	}
	res := p.finish()
	if len(res.ToolCalls) != 0 {
		t.Errorf("tools %v", res.ToolCalls)
	}
	// No spoken block anywhere: the fallback speaks the reply.
	if !res.SpokenFallback || !reflect.DeepEqual(c.said, []string{"Plain answer."}) {
		t.Errorf("fallback %v said %q", res.SpokenFallback, c.said)
	}
}

func TestStreamCutAfterToolStartEndsTheCall(t *testing.T) {
	_, c := parse(msgStart, textStart(0), textDelta(0, "Checking."), blockStop(0), toolStart(1, "toolu_9", "Edit"), msgStop)
	checkPairs(t, c.evs)
	if got := c.types(); got[len(got)-2] != agui.ToolCallEnd {
		t.Errorf("types %v", got)
	}
	// No message_stop at all: the end of the run closes it.
	_, c = parse(msgStart, textStart(0), textDelta(0, "<spoken>Starting the edit now, hold on."), toolStart(1, "toolu_9", "Edit"))
	checkPairs(t, c.evs)
	if !reflect.DeepEqual(c.said, []string{"Starting the edit now, hold on."}) {
		t.Errorf("said %q", c.said)
	}
}

func TestStreamToolArgsCapped(t *testing.T) {
	big := "x" + strings.Repeat("é", 3000) // the cap falls inside a character
	d := se(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + quote(big) + `}}`)
	small := se(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"y"}}`)
	_, c := parse(msgStart, toolStart(0, "toolu_w", "Write"), d, small, d, blockStop(0), msgStop)
	checkPairs(t, c.evs)
	n := 0
	for _, e := range c.evs {
		if e.Type == agui.ToolCallArgs {
			n += len(e.Delta)
			if !strings.HasSuffix(e.Delta, "é") {
				t.Error("args cut inside a character")
			}
		}
	}
	if n != MaxToolText-1 {
		t.Errorf("args bytes %d", n)
	}
	if got := c.types(); got[len(got)-2] != agui.ToolCallEnd {
		t.Errorf("types %v", got)
	}
}

func TestStreamToolResultListAndCap(t *testing.T) {
	long := strings.Repeat("x", 5000)
	tr := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"a"},{"type":"text","text":` + quote(long) + `}],"is_error":false}]},"parent_tool_use_id":null}`
	_, c := parse(tr, `{"type":"user","message":{"content":"plain prompt"},"parent_tool_use_id":null}`)
	if len(c.evs) != 1 || c.evs[0].Type != agui.ToolCallResult || len(c.evs[0].Content) != MaxToolText || !strings.HasPrefix(c.evs[0].Content, "a\nx") {
		t.Errorf("events %+v", c.evs)
	}
}

func TestStreamSpokenBeforeToolIsSpokenAtOnce(t *testing.T) {
	c := &capture{}
	p := newStreamParser("t_x", false, c.emit, c.speak)
	for _, l := range []string{msgStart, textStart(0), textDelta(0, "<spoken>Let me look at the config files.</spoken>")} {
		p.line([]byte(l))
	}
	// Spoken before the block even closed or the tool started.
	if !reflect.DeepEqual(c.said, []string{"Let me look at the config files."}) {
		t.Fatalf("said %q", c.said)
	}
	// Untagged text before a tool call is not spoken.
	for _, l := range []string{blockStop(0), toolStart(1, "t1", "Read"), blockStop(1), msgStop,
		msgStart, textStart(0), textDelta(0, "I will read one more file first."), blockStop(0), toolStart(1, "t2", "Read"), blockStop(1), msgStop,
		msgStart, textStart(0), textDelta(0, "The answer has no spoken block. It goes on."), blockStop(0), msgStop,
		resultLine("The answer has no spoken block. It goes on.")} {
		p.line([]byte(l))
	}
	if len(c.said) != 1 {
		t.Fatalf("untagged text spoken: %q", c.said)
	}
	// The only spoken line came before a tool call, so the answer uses the fallback.
	res := p.finish()
	if !res.SpokenFallback || !reflect.DeepEqual(c.said, []string{"Let me look at the config files.", "The answer has no spoken block.", "It goes on."}) {
		t.Errorf("fallback %v said %q", res.SpokenFallback, c.said)
	}
	if !reflect.DeepEqual(res.ToolCalls, []string{"Read", "Read"}) {
		t.Errorf("tools %v", res.ToolCalls)
	}
}

// A message that never got its message_stop (an API retry starts a new
// one) still ends its blocks, and its spoken text is still spoken.
func TestStreamMessageStartClosesOpenBlocks(t *testing.T) {
	_, c := parse(msgStart, textStart(0), textDelta(0, "<spoken>Cut short here, it seems"), toolStart(1, "t1", "Read"),
		msgStart, textStart(0), textDelta(0, "Second try."), blockStop(0), msgStop)
	checkPairs(t, c.evs)
	if !reflect.DeepEqual(c.said, []string{"Cut short here, it seems"}) {
		t.Errorf("said %q", c.said)
	}
	if got := c.types(); got[0] != agui.TextMessageStart || got[len(got)-1] != agui.TextMessageEnd {
		t.Errorf("types %v", got)
	}
}

func TestStreamLastResultWins(t *testing.T) {
	p, _ := parse(resultLine("first"), resultLine("<spoken>Second one wins here.</spoken> second"))
	if res := p.finish(); res.Reply != "second" {
		t.Errorf("reply %q", res.Reply)
	}
}

func TestStreamResumeRetry(t *testing.T) {
	o, argsFile := streamOpts(t, testdata("claude-stream-text.jsonl"))
	t.Setenv("FAKE_CLAUDE_MODE", "resume_fail")
	o.SessionID = "gone"
	c := &capture{}
	res, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	if err != nil {
		t.Fatal(err)
	}
	if res.Note != NoteNewSession || res.SessionID != "sess-fake-1" {
		t.Errorf("res %+v", res.Result)
	}
	cs := calls(t, argsFile)
	if len(cs) != 2 {
		t.Fatalf("calls %d", len(cs))
	}
	if _, ok := flag(cs[1], "--resume"); ok {
		t.Error("retry still passed --resume")
	}
	if in := stdinOf(cs[1]); in != "what changed?" {
		t.Errorf("stdin %q", in)
	}
}

// Once Claude has said something, the turn does not run again: Brian would
// hear it twice, and an edit could be made twice.
func TestStreamNoRetryAfterText(t *testing.T) {
	o, argsFile := streamOpts(t, testdata("claude-stream-text.jsonl"))
	t.Setenv("FAKE_CLAUDE_MODE", "resume_fail_late")
	o.SessionID = "gone"
	c := &capture{}
	_, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	if stage.Of(err) != stage.Claude || !strings.Contains(err.Error(), "No conversation found") {
		t.Fatalf("err = %v", err)
	}
	if n := len(calls(t, argsFile)); n != 1 {
		t.Errorf("claude ran %d times, want 1", n)
	}
	if !reflect.DeepEqual(c.said, []string{"Hello from the fake stream.", "It has two spoken sentences."}) {
		t.Errorf("said %q", c.said)
	}
}

func TestStreamErrorResult(t *testing.T) {
	o, _ := streamOpts(t, testdata("claude-stream-text.jsonl"))
	t.Setenv("FAKE_CLAUDE_MODE", "error")
	c := &capture{}
	_, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	if stage.Of(err) != stage.Claude || !strings.Contains(err.Error(), "Not logged in") {
		t.Fatalf("err = %v", err)
	}
	// No result line at all is an error too.
	f := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(f, []byte(msgStart+"\n"+msgStop+"\n"), 0o600)
	t.Setenv("FAKE_CLAUDE_MODE", "")
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", f)
	if _, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak); err == nil || !strings.Contains(err.Error(), "no result") {
		t.Errorf("err = %v", err)
	}
	// It keeps the steps and the times, as each failed turn does.
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", writeStream(t, append([]string{`{"type":"system","subtype":"init","session_id":"s"}`},
		messageLines("<spoken>Let me look at that file now.</spoken>", "toolu_1")...)...))
	res, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	if err == nil || !reflect.DeepEqual(res.Steps, []string{"Using Read"}) || res.FirstLineMS < 1 || res.FirstSpokenMS < 1 {
		t.Errorf("no result line: err %v, steps %q, first line %d ms, first spoken %d ms", err, res.Steps, res.FirstLineMS, res.FirstSpokenMS)
	}
}

// TestRecordedStream reads a stream recorded from a real claude (see
// docs/plan/benchmarks/phase3-device.md) and prints what the parser made
// of it. It runs only when VOICE_STREAM_FILE is set:
//
//	VOICE_STREAM_FILE=/tmp/real-stream.jsonl go test ./internal/agent/ -run TestRecordedStream -v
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
	if _, err := os.Stat(abs); err != nil {
		t.Fatal(err)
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
	recorded, err := os.ReadFile(abs)
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range idProblems(recorded) {
		t.Errorf("PROBLEM: %s (Task 4 review C1)", problem)
	}
	if last := res.FinalTexts[len(res.FinalTexts)-1]; !slices.ContainsFunc(c.evs, func(ev agui.Event) bool {
		return ev.Type == agui.TextMessageStart && ev.MessageID == fmt.Sprintf("t_rec_m%d", last)
	}) {
		t.Error("PROBLEM: the result line repeats no text of the stream, so Replay is off (Task 6 review A1)")
	}
	var result output
	json.Unmarshal(LastJSONLine(recorded), &result)
	if spoken := strings.TrimSpace(speech.SplitReply(result.Result, false).Spoken); strings.Contains(spoken, "\n") {
		t.Logf("LOOK: the voice has a line break. Listen for a missing pause there (Task 5 review B1): %q", spoken)
	}
}

// idProblems checks a recorded stream for what the parser relies on when a
// message breaks off: a whole assistant message has the id of the message that
// was streaming (Task 4 review C1).
func idProblems(recorded []byte) []string {
	var problems []string
	streaming := ""
	for n, text := range strings.Split(string(recorded), "\n") {
		var l streamLine
		if json.Unmarshal([]byte(text), &l) != nil || !isNull(l.ParentToolUseID) {
			continue
		}
		var ev apiEvent
		var m message
		if json.Unmarshal(l.Event, &ev) == nil && ev.Type == "message_start" && ev.Message != nil {
			streaming = ev.Message.ID
		}
		if l.Type == "assistant" && json.Unmarshal(l.Message, &m) == nil && (m.ID == "" || m.ID != streaming) {
			problems = append(problems, fmt.Sprintf("line %d: the assistant message has the id %q, but %q was streaming", n+1, m.ID, streaming))
		}
	}
	return problems
}

func TestIDProblems(t *testing.T) {
	recorded, err := os.ReadFile(testdata("claude-stream-screen-tool.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if got := idProblems(recorded); len(got) > 0 {
		t.Errorf("a good recording: %q", got)
	}
	other := strings.Replace(string(recorded), `"type":"assistant","message":{"id":"msg_3"`, `"type":"assistant","message":{"id":"msg_4"`, 1)
	if got := idProblems([]byte(other)); len(got) != 1 || !strings.Contains(got[0], `"msg_4", but "msg_3"`) {
		t.Errorf("one id changed: %q", got)
	}
}

// writeStream writes lines as a fake claude stream file.
func writeStream(t *testing.T, lines ...string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "stream.jsonl")
	if err := os.WriteFile(f, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestStreamFirstTimings(t *testing.T) {
	text, err := os.ReadFile(testdata("claude-stream-text.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	// A hook line first, then the recorded stream, a line every 0.15 s: the
	// hook must not count as Claude Code's first line.
	f := writeStream(t, append([]string{"hook: warming up"}, strings.Split(strings.TrimSpace(string(text)), "\n")...)...)
	o, _ := streamOpts(t, f)
	t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0.15")
	t.Setenv("FAKE_CLAUDE_SLEEP", "0.2")
	c := &capture{}
	t0 := time.Now()
	res, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	elapsed := time.Since(t0).Milliseconds()
	if err != nil {
		t.Fatal(err)
	}
	// The first sentence is spoken from the stream, not at the end: more
	// than three lines (0.45 s) come after it.
	if res.FirstSpokenMS > elapsed-450 {
		t.Errorf("FirstSpokenMS %d of %d ms: marked at the end, not when it was said", res.FirstSpokenMS, elapsed)
	}
	if res.FirstLineMS < 350 {
		t.Errorf("FirstLineMS %d, want at least the sleep plus one line delay (350)", res.FirstLineMS)
	}
	if res.FirstTextMS <= res.FirstLineMS || res.FirstSpokenMS < res.FirstTextMS {
		t.Errorf("order: line %d text %d spoken %d", res.FirstLineMS, res.FirstTextMS, res.FirstSpokenMS)
	}
}

func TestStreamFirstTimingsZeroWhenNothingCame(t *testing.T) {
	f := writeStream(t, resultLine("no stream events at all"))
	o, _ := streamOpts(t, f)
	c := &capture{}
	res, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	if err != nil {
		t.Fatal(err)
	}
	if res.FirstLineMS != 0 || res.FirstTextMS != 0 {
		t.Errorf("line %d text %d, want 0 for events that never came", res.FirstLineMS, res.FirstTextMS)
	}
	// The fallback sentences are spoken at the end, so FirstSpoken is set.
	if res.FirstSpokenMS < 1 {
		t.Errorf("FirstSpokenMS %d", res.FirstSpokenMS)
	}
}

func TestStreamFirstTimingsFromTheRetrySpawn(t *testing.T) {
	o, _ := streamOpts(t, testdata("claude-stream-text.jsonl"))
	t.Setenv("FAKE_CLAUDE_MODE", "resume_fail")
	t.Setenv("FAKE_CLAUDE_SLEEP", "0.5") // both spawns sleep
	o.SessionID = "gone"
	c := &capture{}
	t0 := time.Now()
	res, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	elapsed := time.Since(t0).Milliseconds()
	if err != nil {
		t.Fatal(err)
	}
	// From the second spawn: at least its own sleep, and at most the time
	// left after the first spawn's sleep (the bound grows with machine load).
	if res.FirstLineMS < 500 || res.FirstLineMS > elapsed-450 {
		t.Errorf("FirstLineMS %d of %d ms, want it timed from the second spawn", res.FirstLineMS, elapsed)
	}
}

// A run that fails after Claude has started still returns how far it got.
func TestStreamFirstTimingsKeptOnError(t *testing.T) {
	f := writeStream(t,
		`{"type":"system","subtype":"init","session_id":"s"}`,
		msgStart, textStart(0), textDelta(0, "<spoken>Let me look at that file now.</spoken> Working."),
		`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"boom","session_id":"s"}`)
	o, _ := streamOpts(t, f)
	t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0.05")
	c := &capture{}
	res, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err %v, want the failed result", err)
	}
	if res.FirstLineMS < 1 || res.FirstTextMS <= res.FirstLineMS || res.FirstSpokenMS < res.FirstTextMS {
		t.Errorf("timings on error: line %d text %d spoken %d", res.FirstLineMS, res.FirstTextMS, res.FirstSpokenMS)
	}
	if res.Reply != "" || res.SessionID != "" {
		t.Errorf("a failed run returns only its timings: %+v", res.Result)
	}
}

func askFixture(t *testing.T, name string, followUp bool) (StreamResult, *capture) {
	t.Helper()
	o, _ := streamOpts(t, testdata(name))
	o.FollowUp = followUp
	c := &capture{}
	res, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	if err != nil {
		t.Fatal(err)
	}
	checkPairs(t, c.evs)
	return res, c
}

func TestStreamScreenTurn(t *testing.T) {
	res, c := askFixture(t, "claude-stream-screen.jsonl", false)
	checkNoTags(t, c, res)
	screen := "[info] It listens on port 8080\n\n## Facts\n- ✓ `listen` is `127.0.0.1:8080`\n- ~ Tailscale Serve sits in front"
	if res.Screen != screen || res.ScreenFallback {
		t.Errorf("screen %q, built %v", res.Screen, res.ScreenFallback)
	}
	if got := strings.TrimSpace(c.screen("t_1_m0")); got != screen {
		t.Errorf("streamed screen %q", got)
	}
	if res.Reply != "" || c.text("t_1_m0") != "" {
		t.Errorf("reply %q, text %q: want none outside the blocks", res.Reply, c.text("t_1_m0"))
	}
	spoken := []string{"The server listens on port 8080.", "The details are on screen."}
	if !reflect.DeepEqual(c.said, spoken) || res.ScreenSpoken != strings.Join(spoken, " ") || res.SpokenFallback {
		t.Errorf("said %q, screenSpoken %q, fallback %v", c.said, res.ScreenSpoken, res.SpokenFallback)
	}
	// The app fills the screen line by line, so its text comes in pieces.
	pieces := 0
	for _, e := range c.evs {
		if e.Name == agui.Screen {
			pieces++
		}
	}
	if pieces < 3 {
		t.Errorf("%d voice.screen events, want the screen in pieces", pieces)
	}
}

func TestStreamScreenToolTurn(t *testing.T) {
	res, c := askFixture(t, "claude-stream-screen-tool.jsonl", false)
	checkNoTags(t, c, res)
	if !strings.HasPrefix(res.Screen, "[failed] 2 of 40 tests fail\n") || res.ScreenFallback || strings.TrimSpace(c.screen("t_1_m1")) != res.Screen {
		t.Errorf("screen %q, built %v, streamed %q", res.Screen, res.ScreenFallback, c.screen("t_1_m1"))
	}
	if want := []string{"Run the tests", "Reading wav.go"}; !reflect.DeepEqual(res.Steps, want) || !reflect.DeepEqual(c.steps(), want) {
		t.Errorf("steps %q, sent %q", res.Steps, c.steps())
	}
	if want := []int{0, 1, 1}; !reflect.DeepEqual(c.saidIn, want) || !reflect.DeepEqual(res.FinalTexts, []int{1}) {
		t.Errorf("said %q in messages %v, final %v", c.said, c.saidIn, res.FinalTexts)
	}
	// Only the final message's voice belongs to the screen.
	if res.ScreenSpoken != "Two of forty tests fail. Their names are on screen." || res.Spoken != "Let me run the tests first. "+res.ScreenSpoken {
		t.Errorf("spoken %q, screenSpoken %q", res.Spoken, res.ScreenSpoken)
	}
}

func TestStreamBuildsTheMissingScreen(t *testing.T) {
	res, c := askFixture(t, "claude-stream-noscreen.jsonl", false)
	want := "[info]\nNothing changed since yesterday.\n\nThe last commit is `59ce2f6`. The work tree is clean."
	if res.Screen != want || !res.ScreenFallback || res.SpokenFallback {
		t.Errorf("screen %q, built %v, spoken fallback %v", res.Screen, res.ScreenFallback, res.SpokenFallback)
	}
	if c.screen("t_1_m0") != "" {
		t.Errorf("streamed a screen that Claude did not send: %q", c.screen("t_1_m0"))
	}
}

// A follow-up never has a screen, whatever Claude writes.
func TestStreamFollowUpHasNoScreen(t *testing.T) {
	for _, name := range []string{"claude-stream-screen.jsonl", "claude-stream-noscreen.jsonl"} {
		res, c := askFixture(t, name, true)
		if res.Screen != "" || res.ScreenFallback || c.screen("t_1_m0") != "" {
			t.Errorf("%s: screen %q, built %v, streamed %q", name, res.Screen, res.ScreenFallback, c.screen("t_1_m0"))
		}
		if res.Reply == "" || strings.TrimSpace(c.text("t_1_m0")) != res.Reply {
			t.Errorf("%s: reply %q, text %q: want the same", name, res.Reply, c.text("t_1_m0"))
		}
		if len(c.said) == 0 || res.SpokenFallback {
			t.Errorf("%s: said %q, fallback %v", name, c.said, res.SpokenFallback)
		}
	}
}

// A follow-up with no voice block gets the fallback voice, with the index of
// its final message. Its screen text and the text after it stay apart.
func TestStreamFollowUpFallback(t *testing.T) {
	final := "<screen>[info] The audio test fails today\n- one\n</screen>More text here."
	cut := strings.Index(final, " text")
	lines := append(messageLines("<spoken>Let me look at this first.</spoken>", "toolu_1"),
		msgStart, textStart(0), textDelta(0, final[:cut-2]), textDelta(0, final[cut-2:cut]), textDelta(0, final[cut:]), blockStop(0), msgStop)
	p, c := parseTurn(true, append(lines, resultLine(final))...)
	checkPairs(t, c.evs)
	res := p.finish()
	if !reflect.DeepEqual(c.said, []string{"Let me look at this first.", "The audio test fails today."}) || !reflect.DeepEqual(c.saidIn, []int{0, 1}) || !res.SpokenFallback {
		t.Errorf("said %q in %v, fallback %v", c.said, c.saidIn, res.SpokenFallback)
	}
	if want := "[info] The audio test fails today\n- one\n\nMore text here."; res.Reply != want {
		t.Errorf("reply %q", res.Reply)
	}
	if want := "[info] The audio test fails today\n- one\n\n\nMore text here."; c.text("t_x_m1") != want {
		t.Errorf("text %q", c.text("t_x_m1"))
	}
	if res.Screen != "" || c.screen("t_x_m1") != "" {
		t.Errorf("a follow-up has the screen %q, streamed %q", res.Screen, c.screen("t_x_m1"))
	}
}

// messageLines is one streamed text message, followed by a tool call if
// toolID is not "".
func messageLines(text, toolID string) []string {
	lines := []string{msgStart, textStart(0), textDelta(0, text), blockStop(0)}
	if toolID != "" {
		lines = append(lines, toolStart(1, toolID, "Read"), blockStop(1))
	}
	return append(lines, msgStop)
}

// finishTurn parses one turn: messages that each end with a tool call, then
// the final message.
func finishTurn(t *testing.T, final string, earlier ...string) (StreamResult, *capture) {
	t.Helper()
	var lines []string
	for i, text := range earlier {
		lines = append(lines, messageLines(text, "toolu_"+itoa(i))...)
	}
	lines = append(lines, messageLines(final, "")...)
	p, c := parse(append(lines, resultLine(final))...)
	res := p.finish()
	checkPairs(t, c.evs)
	return res, c
}

func TestStreamFinalMessageGivesTheAnswer(t *testing.T) {
	cases := []struct {
		name, earlier, final string
		screen, reply        string
		said                 []string
		saidIn               []int
		built, voiceFallback bool
	}{
		{name: "the final screen wins",
			earlier: "<spoken>Let me look at this first.</spoken><screen>[info] Early</screen> Early text.",
			final:   "<spoken>It is all done and tested now.</spoken><screen>[done] Built</screen> Late text.",
			screen:  "[done] Built", reply: "[info] Early\n\nEarly text.\n\nLate text.",
			said: []string{"Let me look at this first.", "It is all done and tested now."}, saidIn: []int{0, 1}},
		{name: "a screen only before a tool goes to the reply",
			earlier: "<screen>[done] Early</screen>",
			final:   "<spoken>It is all done and tested now.</spoken>",
			screen:  "[info]\nIt is all done and tested now.", reply: "[done] Early", built: true,
			said: []string{"It is all done and tested now."}, saidIn: []int{1}},
		{name: "no tags in both messages",
			earlier: "I will read the config file first.",
			final:   "The port is 8080 in the config. Nothing else uses it. A third sentence.",
			screen:  "[info]\nThe port is 8080 in the config. Nothing else uses it. A third sentence.",
			reply:   "I will read the config file first.\n\nThe port is 8080 in the config. Nothing else uses it. A third sentence.",
			said:    []string{"The port is 8080 in the config.", "Nothing else uses it."}, saidIn: []int{1, 1},
			built: true, voiceFallback: true},
		{name: "only a screen block (Task 3 review A1)",
			earlier: "<spoken>Let me look at this first.</spoken>",
			final:   "<screen>\n[failed] The build is broken in two places\n\n## Facts\n- ✓ `main.go` line 3\n</screen>",
			screen:  "[failed] The build is broken in two places\n\n## Facts\n- ✓ `main.go` line 3",
			said:    []string{"Let me look at this first.", "The build is broken in two places."}, saidIn: []int{0, 1},
			voiceFallback: true},
		{name: "no end tag of the voice block (Task 3 review A1)",
			earlier: "<spoken>Let me look at this first.</spoken>",
			final:   "<spoken>The build is broken in two places.\n<screen>\n[failed] 2 errors\n</screen>",
			screen:  "[failed] 2 errors",
			said:    []string{"Let me look at this first.", "The build is broken in two places."}, saidIn: []int{0, 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, c := finishTurn(t, tc.final, tc.earlier)
			checkNoTags(t, c, res)
			if res.Screen != tc.screen || res.ScreenFallback != tc.built {
				t.Errorf("screen %q, built %v", res.Screen, res.ScreenFallback)
			}
			if res.Reply != tc.reply {
				t.Errorf("reply %q", res.Reply)
			}
			if !reflect.DeepEqual(c.said, tc.said) || !reflect.DeepEqual(c.saidIn, tc.saidIn) || res.SpokenFallback != tc.voiceFallback {
				t.Errorf("said %q in %v, fallback %v", c.said, c.saidIn, res.SpokenFallback)
			}
			if !reflect.DeepEqual(res.FinalTexts, []int{1}) {
				t.Errorf("final message %v, want 1", res.FinalTexts)
			}
		})
	}
}

// Claude writes a line before the first tag, so the whole message is other
// text. The debug tab keeps it as it came. The voice and the screen lose the tags.
func TestStreamLineBeforeTheTags(t *testing.T) {
	final := "Here is the result.\n<spoken>Two tests fail in the audio package.</spoken><screen>[failed] 2 tests</screen>"
	res, c := finishTurn(t, final)
	if res.Reply != final {
		t.Errorf("reply %q", res.Reply)
	}
	if want := []string{"Here is the result. Two tests fail in the audio package.", "2 tests."}; !reflect.DeepEqual(c.said, want) || !res.SpokenFallback {
		t.Errorf("said %q", c.said)
	}
	if want := "[info]\nHere is the result.\n\nTwo tests fail in the audio package.\n\n[failed] 2 tests"; res.Screen != want {
		t.Errorf("screen %q", res.Screen)
	}
}

// wholeMessage is a message, or a part of one, that comes with no stream events.
func wholeMessage(id, text string) string {
	return `{"type":"assistant","message":{"id":"` + id + `","content":[{"type":"text","text":` + quote(text) + `}]},"parent_tool_use_id":null}`
}

// The final message is the one that the result line repeats. When none does,
// every message is an earlier one, and only a fallback sentence has the final index.
func TestStreamWhichMessageIsFinal(t *testing.T) {
	const cue = "I will read one more file."
	const answer = "The port is 8080 in the config."
	cases := []struct {
		name          string
		lines         []string
		final         int
		screen, reply string
		saidIn        []int
	}{
		{"a blank last block", []string{msgStart, textStart(0), textDelta(0, answer), blockStop(0), textStart(1), textDelta(1, "\n"), blockStop(1), msgStop, resultLine(answer)},
			0, "[info]\n" + answer, answer, []int{0}},
		{"a tool call before it", append(append(messageLines(cue, "toolu_1"), messageLines(answer+"\n", "")...), resultLine(answer)),
			1, "[info]\n" + answer, cue + "\n\n" + answer, []int{1}},
		{"a result that never came as a message", append(messageLines(cue, "toolu_1"), resultLine(answer)),
			1, "[info]\n" + answer, cue + "\n\n" + answer, []int{1}},
		{"other blanks in the result", append(messageLines("The port is 8080  in the config .\n", ""), resultLine(answer)),
			0, "[info]\nThe port is 8080  in the config .", "The port is 8080  in the config .", []int{0}},
		{"a message after it", append(append(messageLines(answer, ""), messageLines(cue, "")...), resultLine(answer)),
			0, "[info]\n" + answer, cue + "\n\n" + answer, []int{0}},
		{"the same text sent again after a break", append(append([]string{msgStart, textStart(0), textDelta(0, answer)}, messageLines(answer, "")...), resultLine(answer)),
			1, "[info]\n" + answer, answer, []int{1}},
		{"an empty result", append(messageLines(cue, "toolu_1"), resultLine("")),
			1, "[info]", cue, nil},
		{"an empty result after a cut message", []string{msgStart, textStart(0), textDelta(0, answer), resultLine("")},
			0, "[info]\n" + answer, answer, []int{0}},
		{"two messages with no id", []string{wholeMessage("", cue), wholeMessage("", answer), resultLine(answer)},
			1, "[info]\n" + answer, cue + "\n\n" + answer, []int{1}},
		{"a tool call in the message that the result repeats", append(messageLines(answer, "toolu_1"), resultLine(answer)),
			0, "[info]\n" + answer, answer, []int{0}},
		{"a text in the same message as a tool call that came whole", append(messageLines(cue, ""),
			`{"type":"assistant","message":{"id":"m9","content":[{"type":"tool_use","id":"toolu_9","name":"Read","input":{}}]},"parent_tool_use_id":null}`, wholeMessage("m9", answer), resultLine(answer)),
			1, "[info]\n" + answer, cue + "\n\n" + answer, []int{1}},
		{"an empty result after a tool call that came whole", append(messageLines(cue, ""),
			`{"type":"assistant","message":{"id":"m9","content":[{"type":"tool_use","id":"toolu_9","name":"Read","input":{}}]},"parent_tool_use_id":null}`, resultLine("")),
			1, "[info]", cue, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, c := parse(tc.lines...)
			res := p.finish()
			if !reflect.DeepEqual(res.FinalTexts, []int{tc.final}) || !reflect.DeepEqual(c.saidIn, tc.saidIn) {
				t.Errorf("final %v, said %q in %v", res.FinalTexts, c.said, c.saidIn)
			}
			if res.Screen != tc.screen || res.Reply != tc.reply {
				t.Errorf("screen %q, reply %q", res.Screen, res.Reply)
			}
		})
	}
}

// Claude's last message can have several texts. The result line then holds only
// the last one, or nothing, but all of them are the answer (Task 4 review A1, A2).
func TestStreamAnswerIsTheWholeLastMessage(t *testing.T) {
	const cue = "<spoken>Let me look at this first.</spoken>"
	const voice = "<spoken>Two of the tests fail right now.</spoken>"
	const screen = "<screen>[failed] 2 tests</screen>"
	message := func(texts ...string) []string {
		lines := []string{msgStart}
		for i, text := range texts {
			lines = append(lines, textStart(i), textDelta(i, text), blockStop(i))
		}
		return append(lines, msgStop)
	}
	cases := []struct {
		name          string
		answer        []string // the lines after a first message with a tool call
		final         []int
		screen, reply string
		said          []string
		saidIn        int
	}{
		{"an empty result line", append(message(voice+screen), resultLine("")),
			[]int{1}, "[failed] 2 tests", "", []string{"Two of the tests fail right now."}, 1},
		{"voice and screen apart", append(message(voice, screen), resultLine(screen)),
			[]int{1, 2}, "[failed] 2 tests", "", []string{"Two of the tests fail right now."}, 1},
		{"voice and screen apart, an empty result line", append(message(voice, "\n", screen), resultLine("")),
			[]int{1, 3}, "[failed] 2 tests", "", []string{"Two of the tests fail right now."}, 1},
		{"a last word after both", append(message(voice+screen, "Let me know."), resultLine("Let me know.")),
			[]int{1, 2}, "[failed] 2 tests", "Let me know.", []string{"Two of the tests fail right now."}, 1},
		{"no voice", append(message(screen, "Let me know."), resultLine("Let me know.")),
			[]int{1, 2}, "[failed] 2 tests", "Let me know.", []string{"2 tests."}, 2},
		{"with no stream events", []string{wholeMessage("m7", voice), wholeMessage("m7", screen), resultLine(screen)},
			[]int{1, 2}, "[failed] 2 tests", "", []string{"Two of the tests fail right now."}, 1},
		{"the screen comes only as a copy", append(message(voice), wholeMessage("m", screen), resultLine(screen)),
			[]int{1, 2}, "[failed] 2 tests", "", []string{"Two of the tests fail right now."}, 1},
		{"two messages with no stream events", []string{wholeMessage("m7", "Early."), wholeMessage("m8", screen), resultLine(screen)},
			[]int{2}, "[failed] 2 tests", "Early.", []string{"2 tests."}, 2},
		{"an empty result line after a tool call", append(append(message("Early."), msgStart, toolStart(0, "toolu_9", "Read"), blockStop(0), msgStop), resultLine("")),
			[]int{2}, "[info]", "Early.", nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, c := parse(append(messageLines(cue, "toolu_1"), tc.answer...)...)
			res := p.finish()
			checkPairs(t, c.evs)
			checkNoTags(t, c, res)
			if res.Screen != tc.screen || res.ScreenFallback != (tc.screen == "[info]") || res.Reply != tc.reply {
				t.Errorf("screen %q, built %v, reply %q", res.Screen, res.ScreenFallback, res.Reply)
			}
			if !reflect.DeepEqual(res.FinalTexts, tc.final) {
				t.Errorf("final texts %v", res.FinalTexts)
			}
			if said := c.said[1:]; len(said) != len(tc.said) || len(said) > 0 && said[0] != tc.said[0] {
				t.Errorf("said %q", said)
			}
			if len(c.saidIn) > 1 && c.saidIn[1] != tc.saidIn {
				t.Errorf("said in %v", c.saidIn)
			}
			if want := strings.Join(tc.said, " "); res.ScreenSpoken != want {
				t.Errorf("screenSpoken %q", res.ScreenSpoken)
			}
		})
	}
}

// The voice stops where the screen starts, also when a tag is missing. The
// rest is streamed as screen text, after Claude's own screen in that text.
func TestStreamHardStop(t *testing.T) {
	cases := []struct {
		name, final      string
		screen, streamed string
		built            bool
	}{
		{"no end tag, the screen on the same line", "<spoken>Two of the tests fail right now. <screen>\n[failed] 2 tests\n</screen>",
			"[failed] 2 tests", "\n[failed] 2 tests\n", false},
		{"no screen tag", "<spoken>Two of the tests fail right now.\n[failed] 2 tests\n\n## Facts\n- one\n</screen>",
			"[failed] 2 tests\n\n## Facts\n- one", "[failed] 2 tests\n\n## Facts\n- one", true},
		{"a list in the voice", "<spoken>Two of the tests fail right now.\n- one\n- two</spoken>\n<screen>[failed] 2 tests</screen>",
			"[failed] 2 tests\n\n- one\n- two", "[failed] 2 tests\n\n- one\n- two", false},
		{"a list in the voice and no screen", "<spoken>Two of the tests fail right now.\n- one</spoken>",
			"[info]\nTwo of the tests fail right now.\n\n- one", "- one", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, c := finishTurn(t, tc.final, "<spoken>\n- a first list</spoken>")
			checkNoTags(t, c, res)
			if !reflect.DeepEqual(c.said, []string{"Two of the tests fail right now."}) {
				t.Errorf("said %q", c.said)
			}
			if res.Screen != tc.screen || res.ScreenFallback != tc.built || c.screen("t_x_m1") != tc.streamed {
				t.Errorf("screen %q, built %v, streamed %q", res.Screen, res.ScreenFallback, c.screen("t_x_m1"))
			}
			if res.Reply != "- a first list" {
				t.Errorf("reply %q", res.Reply)
			}
		})
	}
	// A follow-up has no screen for a rest, so all of a long voice is spoken.
	long := "This is sentence one. This is sentence two. This is sentence three. This is sentence four. This is sentence five. This is sentence six. This is sentence seven.\n- And a list item here"
	p, c := parseTurn(true, append(messageLines("<spoken>"+long+"</spoken>", ""), resultLine("<spoken>"+long+"</spoken>"))...)
	if res := p.finish(); len(c.said) != 8 || res.ScreenSpoken != strings.Join(c.said, " ") || res.Reply != "" {
		t.Errorf("long follow-up: said %q, reply %q", c.said, res.Reply)
	}
	// Only a status or a tag stops it. The rest is then text for the debug tab,
	// live in the order it came, after the turn with Claude's order.
	final := "<spoken>One thing is left here.\n[done] It is built</spoken> More."
	p, c = parseTurn(true, append(messageLines(final, ""), resultLine(final))...)
	res := p.finish()
	if want := "[done] It is built\n\nMore."; res.Reply != want || res.Screen != "" || c.screen("t_x_m0") != "" {
		t.Errorf("follow-up: reply %q, screen %q", res.Reply, res.Screen)
	}
	if want := "More.\n\n[done] It is built"; c.text("t_x_m0") != want || len(c.said) != 1 {
		t.Errorf("follow-up: text %q, said %q", c.text("t_x_m0"), c.said)
	}
}

// The stream stops inside the final text, and then the whole message comes at once.
func TestStreamCopyCompletesACutText(t *testing.T) {
	text := "<spoken>Two of the tests fail right now.</spoken><screen>[failed] 2 tests</screen>"
	copyLine := `{"type":"assistant","message":{"content":[{"type":"text","text":` + quote(text) + `}]},"parent_tool_use_id":null}`
	for _, start := range []string{"<spo", "<spoken>Two of", text[:len(text)-12]} {
		p, c := parse(msgStart, textStart(0), textDelta(0, start), copyLine, textDelta(0, "late"), blockStop(0), msgStop, resultLine(text))
		checkPairs(t, c.evs)
		if !reflect.DeepEqual(c.said, []string{"Two of the tests fail right now."}) || c.screen("t_x_m0") != "[failed] 2 tests" {
			t.Errorf("cut after %q: said %q, streamed screen %q", start, c.said, c.screen("t_x_m0"))
		}
		if res := p.finish(); !reflect.DeepEqual(res.FinalTexts, []int{0}) || res.Reply != "" {
			t.Errorf("cut after %q: final %v, reply %q", start, res.FinalTexts, res.Reply)
		}
	}
}

// The stream stops, Claude Code asks again, and the whole message comes at once
// with other words. The voice says the new answer after the half one, and
// nothing else keeps the half one.
func TestStreamCopyReplacesACutText(t *testing.T) {
	text := "<spoken>There are two failing tests right now.</spoken><screen>[failed] 2 tests</screen>"
	copyLine := `{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":` + quote(text) + `}]},"parent_tool_use_id":null}`
	half := "<spoken>Two tests fail in the audio.</spoken><screen>[failed] Two te"
	p, c := parse(msgStart, textStart(0), textDelta(0, half), copyLine, copyLine, textDelta(0, "late"), blockStop(0), msgStop, copyLine, resultLine(text))
	checkPairs(t, c.evs)
	res := p.finish()
	if want := []string{"Two tests fail in the audio.", "There are two failing tests right now."}; !reflect.DeepEqual(c.said, want) || !reflect.DeepEqual(c.saidIn, []int{0, 1}) {
		t.Errorf("said %q in %v", c.said, c.saidIn)
	}
	if c.screen("t_x_m1") != "[failed] 2 tests" || res.Screen != "[failed] 2 tests" || res.Reply != "" || !reflect.DeepEqual(res.FinalTexts, []int{1}) {
		t.Errorf("streamed screen %q, screen %q, reply %q, final %v", c.screen("t_x_m1"), res.Screen, res.Reply, res.FinalTexts)
	}
	// Two text blocks where the first one starts the second: each copy is only a copy.
	first, second := "The first line.", "The first line. And more."
	copyOf := func(s string) string {
		return `{"type":"assistant","message":{"content":[{"type":"text","text":` + quote(s) + `}]},"parent_tool_use_id":null}`
	}
	_, c = parse(msgStart, textStart(0), textDelta(0, first), copyOf(first), blockStop(0),
		textStart(1), textDelta(1, second), copyOf(second), blockStop(1), msgStop, copyOf(second))
	if c.text("t_x_m0") != first || c.text("t_x_m1") != second || c.text("t_x_m2") != "" {
		t.Errorf("texts %q, %q, %q", c.text("t_x_m0"), c.text("t_x_m1"), c.text("t_x_m2"))
	}
	// Without the proof of another id, other words replace nothing: that would
	// say a whole answer twice.
	noID := strings.Replace(msgStart, `"id":"m",`, "", 1)
	for name, lines := range map[string][]string{
		"the same id":       {msgStart, strings.Replace(copyLine, `"m2"`, `"m"`, 1)},
		"no id on the copy": {msgStart, strings.Replace(copyLine, `"id":"m2",`, "", 1)},
		"no id before":      {noID, copyLine},
	} {
		_, c = parse(lines[0], textStart(0), textDelta(0, half), lines[1], blockStop(0), msgStop)
		if len(c.said) != 1 || c.text("t_x_m1")+c.screen("t_x_m1") != "" {
			t.Errorf("%s: said %q", name, c.said)
		}
	}
	// Nor do other blanks, also with another id.
	otherBlanks := `{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"One line."}]},"parent_tool_use_id":null}`
	_, c = parse(msgStart, textStart(0), textDelta(0, "One  line.\n\n"), otherBlanks, blockStop(0), msgStop)
	if c.text("t_x_m0") != "One  line.\n\n" || c.text("t_x_m1") != "" {
		t.Errorf("texts %q, %q", c.text("t_x_m0"), c.text("t_x_m1"))
	}
}

// An API retry sends the message again. The half one leaves no screen in the
// reply and no step, because its tool call never ran.
func TestStreamRetriedMessageLeavesNothing(t *testing.T) {
	final := "<spoken>Two of the tests fail right now.</spoken><screen>[failed] 2 tests</screen>"
	lines := []string{msgStart, textStart(0), textDelta(0, "Half a line. "), blockStop(0), toolStart(1, "toolu_1", "Bash")}
	lines = append(lines, messageLines("Whole line.", "toolu_2")...)
	lines = append(lines, msgStart, textStart(0), textDelta(0, "<screen>[failed] Tw"))
	lines = append(lines, messageLines(final, "")...)
	p, c := parse(append(lines, resultLine(final))...)
	checkPairs(t, c.evs)
	res := p.finish()
	if want := []string{"Read"}; !reflect.DeepEqual(res.ToolCalls, want) {
		t.Errorf("tool calls %q", res.ToolCalls)
	}
	if res.Reply != "Whole line." || res.Screen != "[failed] 2 tests" || !reflect.DeepEqual(res.FinalTexts, []int{3}) {
		t.Errorf("reply %q, screen %q, final %v", res.Reply, res.Screen, res.FinalTexts)
	}
	if want := []string{"Using Read"}; !reflect.DeepEqual(res.Steps, want) || !reflect.DeepEqual(c.steps(), want) {
		t.Errorf("steps %q, sent %q", res.Steps, c.steps())
	}
}

// A line break in the voice block ends a sentence and is not in the text.
func TestStreamScreenSpokenIsPartOfSpoken(t *testing.T) {
	res, _ := finishTurn(t, "<spoken>\nTwo of the tests fail\nThe names are on screen.\n</spoken>")
	if want := "Two of the tests fail The names are on screen."; res.ScreenSpoken != want || res.Spoken != want {
		t.Errorf("screenSpoken %q, spoken %q", res.ScreenSpoken, res.Spoken)
	}
}

func TestStreamStepsAreCapped(t *testing.T) {
	var lines []string
	for i := range 51 {
		lines = append(lines, msgStart, toolStart(0, "toolu_"+itoa(i), "Tool"+itoa(i)), blockStop(0), msgStop)
	}
	p, c := parse(append(lines, resultLine("Done."))...)
	res := p.finish()
	if len(res.Steps) != 50 || res.Steps[0] != "Using Tool0" || res.Steps[49] != "Using Tool49" {
		t.Errorf("%d steps: %q", len(res.Steps), res.Steps)
	}
	// The live list still gets each one.
	if len(c.steps()) != 51 {
		t.Errorf("sent %d voice.step events", len(c.steps()))
	}
}

// The sent arguments are cut at MaxToolText, so a file name that comes after
// the content is only in the assistant copy.
func TestStreamStepUsesTheWholeArguments(t *testing.T) {
	input := `{"content":` + quote(strings.Repeat("x", 3000)) + `,"file_path":"/repo/notes.md"}`
	delta := se(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + quote(input) + `}}`)
	copyLine := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_w","name":"Write","input":` + input + `}]},"parent_tool_use_id":null}`
	_, c := parse(msgStart, toolStart(0, "toolu_w", "Write"), delta, copyLine, blockStop(0), msgStop)
	checkPairs(t, c.evs)
	if got := c.steps(); !reflect.DeepEqual(got, []string{"Writing notes.md"}) {
		t.Errorf("with the copy: steps %q", got)
	}
	_, c = parse(msgStart, toolStart(0, "toolu_w", "Write"), delta, blockStop(0), msgStop)
	if got := c.steps(); !reflect.DeepEqual(got, []string{"Using Write"}) {
		t.Errorf("without the copy: steps %q", got)
	}
	// The copy alone, and then its late stream events: one step.
	_, c = parse(msgStart, copyLine, toolStart(0, "toolu_w", "Write"), delta, blockStop(0), msgStop)
	checkPairs(t, c.evs)
	if got := c.steps(); !reflect.DeepEqual(got, []string{"Writing notes.md"}) {
		t.Errorf("copy first: steps %q", got)
	}
}

// A turn that times out in its second tool call returns both steps, for the log.
func TestStreamTimeoutKeepsTheSteps(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "claude")
	lines := writeStream(t, append(messageLines("<spoken>Let me look.</spoken>", "toolu_1"), msgStart, toolStart(0, "toolu_2", "Grep"))...)
	script := "#!/bin/sh\ncat >/dev/null\ncat '" + lines + "'\nexec sleep 30\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	o, _ := setup(t)
	o.ClaudePath, o.Timeout = bin, time.Second
	c := &capture{}
	res, err := AskStream(context.Background(), o, "t_1", c.emit, c.speak)
	if stage.Of(err) != stage.Claude {
		t.Fatalf("err = %v", err)
	}
	checkPairs(t, c.evs)
	if want := []string{"Using Read", "Using Grep"}; !reflect.DeepEqual(res.Steps, want) {
		t.Errorf("steps %q", res.Steps)
	}
	if res.Screen != "" || res.Reply != "" {
		t.Errorf("a failed turn has no answer: %+v", res)
	}
}
