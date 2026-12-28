package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/run"
	"github.com/wormholecowboy/voice-server-test/internal/speech"
	"github.com/wormholecowboy/voice-server-test/internal/stage"
	"github.com/wormholecowboy/voice-server-test/internal/tts"
)

// MaxToolText caps TOOL_CALL_ARGS per call and each TOOL_CALL_RESULT's
// content: a Write streams the whole file as arguments, and the app needs
// only the start.
const MaxToolText = 2048

// StreamResult is Result plus what the stream said.
type StreamResult struct {
	Result
	// Spoken is every sentence sent to speak, in order.
	Spoken string
	// SpokenFallback is set when the final answer had no <spoken> block
	// and its first sentences were spoken instead.
	SpokenFallback bool
	// ToolCalls are the main thread's tool names, in order.
	ToolCalls []string
	// FirstLineMS, FirstTextMS and FirstSpokenMS are ms from the spawn of
	// the claude run that gave this result to its first stream-json
	// "system" line, first text delta and first sentence sent to speak;
	// 0 when that never happened. Each is at least 1 when set. AskStream
	// returns them with an error too (the last run's), and nothing else.
	FirstLineMS, FirstTextMS, FirstSpokenMS int64
}

// SplitReply splits a whole reply into the text to show (no tags) and the
// text to speak: the <spoken> block, or when there is none the first two
// sentences of the reply (fallback true). A reply that is only a spoken
// block shows the spoken text.
func SplitReply(raw string) (reply, spoken string, fallback bool) {
	sp, disp := speech.Split(raw)
	reply, sp = strings.TrimSpace(disp), strings.TrimSpace(sp)
	if reply == "" {
		reply = sp
	}
	if sp != "" {
		return reply, sp, false
	}
	fb := FallbackSentences(reply)
	return reply, strings.Join(fb, " "), len(fb) > 0
}

// FallbackSentences returns the first two sentences of a reply's speech
// text, for an answer with no <spoken> block.
func FallbackSentences(reply string) []string {
	var s speech.Splitter
	out := append(s.Write(tts.SpeechText(reply)), s.Flush()...)
	if len(out) > 2 {
		out = out[:2]
	}
	return out
}

// AskStream runs one turn with stream-json output. It turns Claude's
// stream into AG-UI events for emit and hands each finished <spoken>
// sentence to speak at once. Neither may block. Errors follow Ask's rules,
// and so does the session retry, which happens only if nothing was emitted
// yet (a lost session fails before any text).
func AskStream(ctx context.Context, o Opts, runID string, emit func(agui.Event), speak func(string)) (StreamResult, error) {
	p := newStreamParser(runID, emit, speak)
	res, gone, err := p.run(ctx, o)
	if err != nil && gone && o.SessionID != "" && ctx.Err() == nil && !p.emitted {
		o.SessionID = ""
		p = newStreamParser(runID, emit, speak)
		res, _, err = p.run(ctx, o)
		if err == nil {
			res.Note = NoteNewSession
		}
	}
	return res, stage.Wrap(stage.Claude, err)
}

// streamLine is one line of stream-json, decoded only as far as needed.
type streamLine struct {
	Type            string          `json:"type"`
	Event           json.RawMessage `json:"event"`
	Message         json.RawMessage `json:"message"`
	ParentToolUseID json.RawMessage `json:"parent_tool_use_id"`
}

type apiEvent struct {
	Type         string        `json:"type"`
	Index        int           `json:"index"`
	ContentBlock *contentBlock `json:"content_block"`
	Delta        *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
	} `json:"delta"`
}

type contentBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Text      string          `json:"text"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
}

type message struct {
	Content json.RawMessage `json:"content"`
}

// block is one open or finished content block of the current API message.
type block struct {
	text     bool
	id       string // messageId, or toolCallId
	open     bool
	silent   bool // a tool call already sent from its assistant copy
	gotDelta bool
	raw      strings.Builder
	spoken   speech.Spoken
	split    speech.Splitter
	said     strings.Builder // this message's spoken text
	shown    bool            // display text was sent
	argsSent int
}

type streamParser struct {
	runID   string
	emit    func(agui.Event)
	speak   func(string)
	emitted bool

	texts, results int // counters for message ids
	blocks         map[int]*block
	inMessage      bool
	lastText       string // messageId of the last text block in this API message
	tools          map[string]bool
	toolCalls      []string
	spoken         []string

	result    output
	gotResult bool

	// started is when the claude process was spawned; the first* fields
	// are ms from then (0 = not yet).
	started                           time.Time
	firstLine, firstText, firstSpoken int64
}

func newStreamParser(runID string, emit func(agui.Event), speak func(string)) *streamParser {
	return &streamParser{runID: runID, emit: emit, speak: speak, blocks: map[int]*block{}, tools: map[string]bool{}}
}

func (p *streamParser) run(ctx context.Context, o Opts) (StreamResult, bool, error) {
	p.started = time.Now()
	runErr := run.Stream(ctx, run.Opts{
		Path:      o.ClaudePath,
		Args:      StreamArgs(o),
		Dir:       o.RepoDir,
		Stdin:     strings.NewReader(o.message()),
		Timeout:   o.Timeout,
		WaitDelay: WaitDelay,
	}, p.line)
	p.closeAll() // a cut stream may lack message_stop
	if runErr == nil && !p.gotResult {
		return p.timings(), false, errors.New("claude printed no result line")
	}
	if gone, err := judge(runErr, p.result, p.gotResult, o.SessionID != ""); err != nil {
		return p.timings(), gone, err
	}
	return p.finish(), false, nil
}

// finish builds the result once claude has exited.
func (p *streamParser) finish() StreamResult {
	r := p.result
	res := StreamResult{Result: Result{SessionID: r.SessionID, SessionCostUSD: r.TotalCostUSD, Usage: r.Usage.usage()}}
	reply, _, fallback := SplitReply(r.Result)
	res.Reply = reply
	if fallback {
		for _, s := range FallbackSentences(reply) {
			p.say(s)
		}
		res.SpokenFallback = true
	}
	res.Spoken = strings.Join(p.spoken, " ")
	res.ToolCalls = p.toolCalls
	res.FirstLineMS, res.FirstTextMS, res.FirstSpokenMS = p.firstLine, p.firstText, p.firstSpoken
	return res
}

// timings is a StreamResult holding only the first* times, for a run that
// failed: a failed or timed-out turn still logs how far Claude got.
func (p *streamParser) timings() StreamResult {
	return StreamResult{FirstLineMS: p.firstLine, FirstTextMS: p.firstText, FirstSpokenMS: p.firstSpoken}
}

// mark sets *f to the ms since the spawn, once.
func (p *streamParser) mark(f *int64) {
	if *f == 0 && !p.started.IsZero() {
		*f = max(time.Since(p.started).Milliseconds(), 1)
	}
}

func isNull(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) == 0 || string(raw) == "null"
}

// line handles one stdout line. Lines it does not know are ignored.
func (p *streamParser) line(b []byte) {
	var l streamLine
	if json.Unmarshal(b, &l) != nil {
		return // a hook or warning line
	}
	switch l.Type {
	case "system":
		// The first line Claude Code itself prints; a hook or warning line
		// before it does not parse as stream-json and does not count.
		p.mark(&p.firstLine)
	case "result":
		var out output
		if json.Unmarshal(b, &out) == nil {
			p.result, p.gotResult = out, true // the last one wins
		}
	case "stream_event":
		if !isNull(l.ParentToolUseID) {
			return
		}
		var ev apiEvent
		if json.Unmarshal(l.Event, &ev) == nil {
			p.event(ev)
		}
	case "assistant", "user":
		if !isNull(l.ParentToolUseID) {
			return // a subagent's message, not Brian's turn
		}
		var m message
		if json.Unmarshal(l.Message, &m) != nil {
			return
		}
		var items []contentBlock
		if json.Unmarshal(m.Content, &items) != nil {
			return // a plain-string user message
		}
		if l.Type == "assistant" {
			p.assistant(items)
		} else {
			p.toolResults(items)
		}
	}
}

func (p *streamParser) event(ev apiEvent) {
	switch ev.Type {
	case "message_start":
		p.closeAll() // a message cut without message_stop (an API retry) still ends its blocks
		p.blocks = map[int]*block{}
		p.lastText = ""
		p.inMessage = true
	case "content_block_start":
		cb := ev.ContentBlock
		if cb == nil {
			return
		}
		switch cb.Type {
		case "text":
			p.blocks[ev.Index] = p.startText()
		case "tool_use":
			p.blocks[ev.Index] = p.startTool(cb.ID, cb.Name)
		}
	case "content_block_delta":
		b := p.blocks[ev.Index]
		if b == nil || !b.open || ev.Delta == nil {
			return
		}
		switch {
		case b.text && ev.Delta.Type == "text_delta":
			p.textDelta(b, ev.Delta.Text)
		case !b.text && ev.Delta.Type == "input_json_delta":
			p.argsDelta(b, ev.Delta.PartialJSON)
		}
	case "content_block_stop":
		if b := p.blocks[ev.Index]; b != nil {
			p.closeBlock(b)
		}
	case "message_stop":
		p.closeAll()
		p.inMessage = false
	}
}

// assistant handles a complete assistant message. Its text normally
// arrived as deltas already; it is used only for a block that got none.
func (p *streamParser) assistant(items []contentBlock) {
	for _, it := range items {
		switch it.Type {
		case "text":
			if it.Text == "" {
				continue
			}
			if b := p.findBlock(func(b *block) bool { return b.text && b.open && !b.gotDelta }); b != nil {
				p.textDelta(b, it.Text)
				continue
			}
			if p.findBlock(func(b *block) bool {
				return b.text && strings.TrimSpace(b.raw.String()) == strings.TrimSpace(it.Text)
			}) != nil || (p.inMessage && p.findBlock(func(b *block) bool { return b.text && b.gotDelta }) != nil) {
				continue // the copy of streamed text
			}
			// A message that came with no stream events at all.
			b := p.startText()
			p.textDelta(b, it.Text)
			p.closeBlock(b)
		case "tool_use":
			if p.tools[it.ID] {
				continue
			}
			b := p.startTool(it.ID, it.Name)
			if !isNull(it.Input) {
				p.argsDelta(b, string(it.Input))
			}
			p.closeBlock(b)
		}
	}
}

func (p *streamParser) toolResults(items []contentBlock) {
	for _, it := range items {
		if it.Type != "tool_result" {
			continue
		}
		p.send(agui.Event{Type: agui.ToolCallResult, MessageID: fmt.Sprintf("%s_tr%d", p.runID, p.results),
			ToolCallID: it.ToolUseID, Content: cut(resultText(it.Content), MaxToolText), Role: "tool"})
		p.results++
	}
}

// resultText is a tool_result's content: a string, or the text of a list of blocks.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []contentBlock
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var texts []string
	for _, b := range parts {
		if b.Type == "text" && b.Text != "" {
			texts = append(texts, b.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// findBlock returns the lowest-index block of this API message that matches.
func (p *streamParser) findBlock(match func(*block) bool) *block {
	idx := make([]int, 0, len(p.blocks))
	for i := range p.blocks {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		if b := p.blocks[i]; match(b) {
			return b
		}
	}
	return nil
}

func (p *streamParser) startText() *block {
	b := &block{text: true, open: true, id: fmt.Sprintf("%s_m%d", p.runID, p.texts)}
	p.texts++
	p.lastText = b.id
	p.send(agui.Event{Type: agui.TextMessageStart, MessageID: b.id, Role: "assistant"})
	return b
}

func (p *streamParser) startTool(id, name string) *block {
	b := &block{id: id, open: true}
	if p.tools[id] {
		b.silent = true // already sent from its assistant copy
		return b
	}
	p.tools[id] = true
	p.toolCalls = append(p.toolCalls, name)
	p.send(agui.Event{Type: agui.ToolCallStart, ToolCallID: id, ToolCallName: name, ParentMessageID: p.lastText})
	return b
}

func (p *streamParser) textDelta(b *block, s string) {
	if s == "" {
		return
	}
	b.gotDelta = true
	p.mark(&p.firstText)
	b.raw.WriteString(s)
	sp, disp := b.spoken.Write(s)
	p.hear(b, sp)
	if !b.spoken.InBlock() {
		p.sayAll(b.split.Flush())
	}
	p.show(b, disp)
}

func (p *streamParser) argsDelta(b *block, s string) {
	if b.silent || b.argsSent >= MaxToolText || s == "" {
		return
	}
	s = cut(s, MaxToolText-b.argsSent)
	if s == "" {
		b.argsSent = MaxToolText
		return
	}
	b.argsSent += len(s)
	p.send(agui.Event{Type: agui.ToolCallArgs, ToolCallID: b.id, Delta: s})
}

func (p *streamParser) closeBlock(b *block) {
	if !b.open {
		return
	}
	b.open = false
	if !b.text {
		if !b.silent {
			p.send(agui.Event{Type: agui.ToolCallEnd, ToolCallID: b.id})
		}
		return
	}
	sp, disp := b.spoken.Close()
	p.hear(b, sp)
	p.sayAll(b.split.Flush())
	p.show(b, disp)
	// A message that is only a spoken block ("Let me check the files.")
	// shows its spoken text, so the screen is not left blank.
	if said := strings.TrimSpace(b.said.String()); !b.shown && said != "" {
		p.send(agui.Event{Type: agui.TextMessageContent, MessageID: b.id, Delta: said})
	}
	p.send(agui.Event{Type: agui.TextMessageEnd, MessageID: b.id})
}

func (p *streamParser) closeAll() {
	for {
		b := p.findBlock(func(b *block) bool { return b.open })
		if b == nil {
			return
		}
		p.closeBlock(b)
	}
}

// hear takes spoken text from the parser into the sentence splitter.
func (p *streamParser) hear(b *block, sp string) {
	if sp == "" {
		return
	}
	b.said.WriteString(sp)
	p.sayAll(b.split.Write(sp))
}

func (p *streamParser) show(b *block, disp string) {
	if disp == "" {
		return
	}
	if strings.TrimSpace(disp) != "" {
		b.shown = true
	}
	p.send(agui.Event{Type: agui.TextMessageContent, MessageID: b.id, Delta: disp})
}

func (p *streamParser) sayAll(sentences []string) {
	for _, s := range sentences {
		p.say(s)
	}
}

func (p *streamParser) say(s string) {
	p.mark(&p.firstSpoken)
	p.emitted = true
	p.spoken = append(p.spoken, s)
	p.speak(s)
}

func (p *streamParser) send(ev agui.Event) {
	p.emitted = true
	p.emit(ev)
}

// cut returns at most n bytes of s, not splitting a UTF-8 character.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
