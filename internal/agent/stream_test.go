package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/stage"
)

func testdata(name string) string {
	p, _ := filepath.Abs(filepath.Join("../../testdata", name))
	return p
}

type capture struct {
	evs  []agui.Event
	said []string
}

func (c *capture) emit(ev agui.Event) { c.evs = append(c.evs, ev) }
func (c *capture) speak(s string)     { c.said = append(c.said, s) }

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

// checkPairs checks AG-UI's rules: every START has one END with the same
// id after it, content and args sit between them, no delta is empty.
func checkPairs(t *testing.T, evs []agui.Event) {
	t.Helper()
	open := map[string]bool{}
	ended := map[string]bool{}
	for i, e := range evs {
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
func parse(lines ...string) (*streamParser, *capture) {
	c := &capture{}
	p := newStreamParser("t_x", c.emit, c.speak)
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
		agui.TextMessageStart, agui.TextMessageContent, agui.TextMessageEnd,
		agui.ToolCallStart, agui.ToolCallArgs, agui.ToolCallArgs, agui.ToolCallEnd,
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
	// The pre-tool cue is spoken first, and shown since it has no display text.
	if len(c.said) < 2 || c.said[0] != "Let me check the config files." {
		t.Errorf("said %q", c.said)
	}
	if c.text("t_1_m0") != "Let me check the config files." {
		t.Errorf("cue shown as %q", c.text("t_1_m0"))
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
	if got := c.types(); got[len(got)-1] != agui.ToolCallEnd {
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
	big := strings.Repeat("é", 3000) // 6000 bytes
	d := se(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + quote(big) + `}}`)
	_, c := parse(msgStart, toolStart(0, "toolu_w", "Write"), d, d, blockStop(0), msgStop)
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
	if n > MaxToolText || n < MaxToolText-2 {
		t.Errorf("args bytes %d", n)
	}
	if got := c.types(); got[len(got)-1] != agui.ToolCallEnd {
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
	p := newStreamParser("t_x", c.emit, c.speak)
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
}

func TestSplitReply(t *testing.T) {
	cases := []struct{ raw, reply, spoken string }{
		{"<spoken>Port 8080.</spoken>\n\nIt listens on `127.0.0.1:8080`.", "It listens on `127.0.0.1:8080`.", "Port 8080."},
		{"<spoken>Only spoken.</spoken>", "Only spoken.", "Only spoken."},
		{"No block in this one. Second sentence here. Third one is not spoken.", "No block in this one. Second sentence here. Third one is not spoken.", "No block in this one. Second sentence here."},
	}
	for _, c := range cases {
		reply, spoken, _ := SplitReply(c.raw)
		if reply != c.reply || spoken != c.spoken {
			t.Errorf("%q: reply %q spoken %q", c.raw, reply, spoken)
		}
	}
	// The fallback is two sentences (a short one joins the next).
	if _, spoken, fb := SplitReply("This is sentence one. This is sentence two. This is sentence three."); !fb || spoken != "This is sentence one. This is sentence two." {
		t.Errorf("fallback %v %q", fb, spoken)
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
		t.Logf("spoken %d: %q", i, s)
	}
	t.Logf("reply %q", res.Reply)
	t.Logf("session %q, cost %.4f, fallback %v, tools %v", res.SessionID, res.SessionCostUSD, res.SpokenFallback, res.ToolCalls)
	if res.SessionID == "" || res.Reply == "" {
		t.Error("no session id or no reply: the result line was not found or not read")
	}
	if strings.Contains(res.Reply, "<spoken>") || strings.Contains(res.Reply, "</spoken>") {
		t.Error("spoken tags left in the reply")
	}
	if len(c.said) == 0 {
		t.Error("nothing was spoken")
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
