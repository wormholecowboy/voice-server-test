package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/run"
	"github.com/wormholecowboy/voice-server-test/internal/speech"
	"github.com/wormholecowboy/voice-server-test/internal/stage"
)

// MaxToolText caps TOOL_CALL_ARGS per call and each TOOL_CALL_RESULT's
// content: a Write streams the whole file as arguments, and the app needs
// only the start.
const MaxToolText = 2048

// StreamResult is Result plus what the stream said. Reply is the text outside
// the blocks of every message, and the screens that were dropped because they
// came before the final message.
type StreamResult struct {
	Result
	// Spoken is every sentence sent to speak, in order and on one line.
	Spoken string
	// SpokenFallback is set when the final message had no <spoken> block
	// and FallbackSpoken was spoken instead.
	SpokenFallback bool
	// Screen is the final message's screen, or the one the server made when
	// there was no screen block (ScreenFallback). It is "" only for a follow-up.
	Screen         string
	ScreenFallback bool
	// ScreenSpoken is the final message's voice text, or its fallback.
	// FinalTexts are the indexes that speak got with it: one for each text of
	// Claude's last message. When the text of the result line never came as a
	// message, only a fallback has that index.
	ScreenSpoken string
	FinalTexts   []int
	// ToolCalls are the main thread's tool names, in order.
	ToolCalls []string
	// Steps says what the first maxSteps tool calls did. AskStream returns
	// them with an error too.
	Steps []string
	// FirstLineMS, FirstTextMS and FirstSpokenMS are ms from the spawn of
	// the claude run that gave this result to its first stream-json
	// "system" line, first text delta and first sentence sent to speak;
	// 0 when that never happened. Each is at least 1 when set. AskStream
	// returns them with an error too (the last run's). Of the other fields,
	// only Steps is set then.
	FirstLineMS, FirstTextMS, FirstSpokenMS int64
}

// AskStream runs one turn with stream-json output. It turns Claude's
// stream into AG-UI events for emit and hands each finished <spoken>
// sentence to speak at once, with the index n of its text message (the
// <runID>_m<n> of the events). Neither may block. Errors follow Ask's rules,
// and so does the session retry, which happens only if nothing was emitted
// yet (a lost session fails before any text).
func AskStream(ctx context.Context, o Opts, runID string, emit func(agui.Event), speak func(message int, sentence string)) (StreamResult, error) {
	p := newStreamParser(runID, o.FollowUp, emit, speak)
	res, gone, err := p.run(ctx, o)
	if err != nil && gone && ctx.Err() == nil && !p.emitted {
		o.SessionID = ""
		p = newStreamParser(runID, o.FollowUp, emit, speak)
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
	Message      *message      `json:"message"`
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
	ID      string          `json:"id"`
	Content json.RawMessage `json:"content"`
}

// block is one open or finished content block of the current API message.
type block struct {
	text     bool
	message  int    // text: the n of its messageId
	id       string // messageId, or toolCallId
	open     bool
	silent   bool // a tool call already sent from its assistant copy
	cut      bool // its message broke off, and Claude Code sent a new one
	apiMsg   int  // text: which message of the API it is a part of
	gotDelta bool
	raw      strings.Builder // text: all of it; tool call: the arguments sent so far
	reply    speech.Reply
	split    speech.Splitter
	parts    partsBuffer // text: all that came out of reply
	// gap goes before the next other text: the blank line after the screen
	// text of a follow-up.
	gap string

	tool  string          // tool call: its name
	input json.RawMessage // tool call: its whole arguments, when the assistant copy came
	// argsFull: MaxToolText is reached, so no more arguments are sent.
	argsFull bool
}

// partsBuffer adds up the parts of a text while it streams in.
type partsBuffer struct{ spoken, screen, rest, other strings.Builder }

func (pb *partsBuffer) add(parts speech.Parts) {
	pb.spoken.WriteString(parts.Spoken)
	pb.screen.WriteString(parts.Screen)
	pb.rest.WriteString(parts.Rest)
	pb.other.WriteString(parts.Other)
}

func (pb *partsBuffer) all() speech.Parts {
	return speech.Parts{Spoken: pb.spoken.String(), Screen: pb.screen.String(), Rest: pb.rest.String(), Other: pb.other.String()}
}

type streamParser struct {
	runID    string
	followUp bool
	emit     func(agui.Event)
	speak    func(message int, sentence string)
	emitted  bool

	texts     []*block // every text message, in order
	results   int      // counter for tool result ids
	blocks    map[int]*block
	inMessage bool
	messageID string // the API's id of the streamed message
	apiMsgs   int    // how many messages of the API have started
	copyID    string // the id of the last one that came with no stream events
	calledIn  int    // the last one with a tool call
	lastText  string // messageId of the last text block in this API message
	tools     map[string]bool
	toolCalls []string
	steps     []string
	spoken    []string

	result    output
	gotResult bool

	// started is when the claude process was spawned; the first* fields
	// are ms from then (0 = not yet).
	started                           time.Time
	firstLine, firstText, firstSpoken int64
}

func newStreamParser(runID string, followUp bool, emit func(agui.Event), speak func(int, string)) *streamParser {
	return &streamParser{runID: runID, followUp: followUp, emit: emit, speak: speak, blocks: map[int]*block{}, tools: map[string]bool{}}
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
		return p.progress(), false, errors.New("claude printed no result line")
	}
	if err := judge(runErr, p.result, p.gotResult); err != nil {
		return p.progress(), sessionGone(runErr, p.result, o.SessionID), err
	}
	return p.finish(), false, nil
}

// finish builds the result once claude has exited.
func (p *streamParser) finish() StreamResult {
	r := p.result
	final := p.finalTexts()
	ans := SplitReply(r.Result, p.followUp)
	if len(final) > 0 {
		ans = newAnswer(p.partsOf(final), p.followUp)
	} else {
		final = []int{len(p.texts)}
	}
	for _, sentence := range ans.fallback {
		p.say(final[len(final)-1], sentence)
	}
	res := p.progress()
	res.Result = Result{
		Reply:          joinTexts(p.earlierText(final), ans.Other),
		SessionID:      r.SessionID,
		SessionCostUSD: r.TotalCostUSD,
		Usage:          r.Usage.usage(),
	}
	res.Spoken = OneLine(strings.Join(p.spoken, " "))
	res.SpokenFallback = ans.SpokenFallback
	res.Screen, res.ScreenFallback = ans.Screen, ans.ScreenFallback
	res.ScreenSpoken, res.FinalTexts = OneLine(ans.Spoken), final
	res.ToolCalls = p.toolCalls
	return res
}

// finalTexts are the indexes of the texts of Claude's last message: the one
// that the result line repeats the last text of. An empty result line repeats
// nothing; then it is the last message with a text, unless a tool call came in
// it or after it, because it is then no answer. No indexes: there is no such message.
func (p *streamParser) finalTexts() []int {
	result := noBlanks(p.result.Result)
	last := -1
	for i := len(p.texts) - 1; i >= 0 && last < 0; i-- {
		b := p.texts[i]
		text := noBlanks(b.raw.String())
		if text == "" || b.cut {
			continue
		}
		if result == "" || text == result {
			last = b.apiMsg
		}
	}
	toolCallCame := p.calledIn >= last
	if last < 0 || (result == "" && toolCallCame) {
		return nil
	}
	var final []int
	for i, b := range p.texts {
		if b.apiMsg == last && !b.cut && strings.TrimSpace(b.raw.String()) != "" {
			final = append(final, i)
		}
	}
	return final
}

// partsOf puts the parts of several texts of one message together.
func (p *streamParser) partsOf(indexes []int) speech.Parts {
	var spoken, screen, rest, other []string
	for _, i := range indexes {
		parts := p.texts[i].parts.all()
		spoken, screen = append(spoken, parts.Spoken), append(screen, parts.Screen)
		rest, other = append(rest, parts.Rest), append(other, parts.Other)
	}
	return speech.Parts{Spoken: joinTexts(spoken...), Screen: joinTexts(screen...), Rest: joinTexts(rest...), Other: joinTexts(other...)}
}

// noBlanks is text without its whitespace, for a comparison that a different
// line break or space must not change.
func noBlanks(text string) string { return strings.Join(strings.Fields(text), "") }

// earlierText is the screen and the other text of each message but the final
// one. Only the debug tab shows it.
func (p *streamParser) earlierText(final []int) string {
	var texts []string
	for i, b := range p.texts {
		if slices.Contains(final, i) || b.cut {
			continue
		}
		parts := b.parts.all()
		texts = append(texts, parts.Screen, parts.Rest, parts.Other)
	}
	return joinTexts(texts...)
}

// progress is a StreamResult holding only the first* times and the steps, for
// a run that failed: a failed or timed-out turn still logs how far Claude got.
func (p *streamParser) progress() StreamResult {
	return StreamResult{FirstLineMS: p.firstLine, FirstTextMS: p.firstText, FirstSpokenMS: p.firstSpoken, Steps: p.steps}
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
			p.assistant(m.ID, items)
		} else {
			p.toolResults(items)
		}
	}
}

func (p *streamParser) event(ev apiEvent) {
	switch ev.Type {
	case "message_start":
		// A message cut without message_stop (an API retry) still ends its blocks.
		if p.inMessage {
			for _, b := range p.blocks {
				b.cut = true
			}
		}
		p.closeAll()
		p.blocks = map[int]*block{}
		p.lastText = ""
		p.inMessage = true
		p.apiMsgs++
		p.messageID = ""
		if ev.Message != nil {
			p.messageID = ev.Message.ID
		}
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
func (p *streamParser) assistant(id string, items []contentBlock) {
	isAnother := id != "" && p.messageID != "" && id != p.messageID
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
			// The stream stopped inside this text, and the copy holds the rest.
			if b := p.findBlock(func(b *block) bool {
				return b.text && b.open && len(it.Text) > b.raw.Len() && strings.HasPrefix(it.Text, b.raw.String())
			}); b != nil {
				p.textDelta(b, it.Text[b.raw.Len():])
				p.closeBlock(b)
				continue
			}
			// It stopped, and Claude Code asked again: this is another message.
			if i, b := p.replacedText(it.Text); isAnother && b != nil {
				b.cut = true
				p.closeBlock(b)
				p.apiMsgs++
				again := p.startText()
				p.blocks[i] = again
				p.textDelta(again, it.Text)
				p.closeBlock(again)
				continue
			}
			if p.findBlock(func(b *block) bool {
				return b.text && strings.TrimSpace(b.raw.String()) == strings.TrimSpace(it.Text)
			}) != nil || (p.inMessage && p.findBlock(func(b *block) bool { return b.text && b.gotDelta }) != nil) {
				continue // the copy of streamed text
			}
			// A message that came with no stream events at all.
			p.startCopy(id)
			b := p.startText()
			p.textDelta(b, it.Text)
			p.closeBlock(b)
		case "tool_use":
			if p.tools[it.ID] {
				// The copy of a streamed call. Its arguments are not cut.
				if b := p.findBlock(func(b *block) bool { return !b.text && b.open && b.id == it.ID }); b != nil {
					b.input = it.Input
				}
				continue
			}
			p.startCopy(id)
			b := p.startTool(it.ID, it.Name)
			if !isNull(it.Input) {
				b.input = it.Input
				p.argsDelta(b, string(it.Input))
			}
			p.closeBlock(b)
		}
	}
}

// replacedText finds the open text block that has started with other words
// than its whole copy, and its key in p.blocks. The block is nil when there is none.
func (p *streamParser) replacedText(whole string) (int, *block) {
	for i, b := range p.blocks {
		if !b.text || !b.open || !b.gotDelta {
			continue
		}
		if !strings.HasPrefix(noBlanks(whole), noBlanks(b.raw.String())) {
			return i, b
		}
	}
	return 0, nil
}

// startCopy counts a message that came with no stream events. Each of its
// blocks comes on a line of its own, with the same id.
func (p *streamParser) startCopy(id string) {
	if p.inMessage {
		return // a block of the streamed message that had no events
	}
	isPartOfLast := id != "" && (id == p.copyID || id == p.messageID)
	if !isPartOfLast {
		p.apiMsgs++
	}
	p.copyID = id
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
	message := len(p.texts)
	b := &block{text: true, message: message, open: true, apiMsg: p.apiMsgs, reply: speech.Reply{FollowUp: p.followUp}, id: fmt.Sprintf("%s_m%d", p.runID, message)}
	p.texts = append(p.texts, b)
	p.lastText = b.id
	p.send(agui.Event{Type: agui.TextMessageStart, MessageID: b.id, Role: "assistant"})
	return b
}

func (p *streamParser) startTool(id, name string) *block {
	b := &block{id: id, tool: name, open: true}
	if p.tools[id] {
		b.silent = true // already sent from its assistant copy
		return b
	}
	p.tools[id] = true
	p.calledIn = p.apiMsgs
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
	parts := b.reply.Write(s)
	b.parts.add(parts)
	p.route(b, parts)
}

// route sends the next parts of a text message where they belong: sentences
// to the voice, screen text as voice.screen, the rest as message content. A
// follow-up has no screen, so its screen text is content too.
func (p *streamParser) route(b *block, parts speech.Parts) {
	p.sayAll(b, b.split.Write(parts.Spoken))
	if !b.reply.InSpoken() {
		p.sayAll(b, b.split.Flush())
	}
	switch {
	case parts.Screen == "":
	case p.followUp:
		p.show(b, parts.Screen)
		b.gap = "\n\n"
	default:
		p.draw(b, parts.Screen)
	}
	if parts.Other != "" {
		p.show(b, b.gap+parts.Other)
		b.gap = ""
	}
}

func (p *streamParser) argsDelta(b *block, s string) {
	if b.silent || b.argsFull || s == "" {
		return
	}
	whole := s
	s = cut(s, MaxToolText-b.raw.Len())
	b.argsFull = len(s) < len(whole)
	if s == "" {
		return
	}
	b.raw.WriteString(s)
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
			if !b.cut { // a cut call never ran
				p.toolCalls = append(p.toolCalls, b.tool)
				p.step(b)
			}
		}
		return
	}
	parts := b.reply.Close()
	b.parts.add(parts)
	p.route(b, parts)
	// The rest of the voice block waits for the end, because a screen block can
	// still come, and its Status line must be the first line.
	all := b.parts.all()
	before := all.Screen
	if p.followUp {
		before += all.Other
	}
	if rest := strings.TrimSpace(all.Rest); rest != "" {
		if strings.TrimSpace(before) != "" {
			rest = "\n\n" + rest
		}
		p.route(b, speech.Parts{Screen: rest})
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

// step tells what a finished tool call did, and keeps the text for the log.
func (p *streamParser) step(b *block) {
	input := b.input
	if isNull(input) {
		input = json.RawMessage(b.raw.String())
	}
	text := StepText(b.tool, input)
	if len(p.steps) < maxSteps {
		p.steps = append(p.steps, text)
	}
	p.send(agui.NewCustom(agui.Step, agui.StepValue{ToolCallID: b.id, Text: text}))
}

// draw sends screen text.
func (p *streamParser) draw(b *block, screen string) {
	p.send(agui.NewCustom(agui.Screen, agui.ScreenValue{MessageID: b.id, Delta: screen}))
}

// show sends text for the debug tab.
func (p *streamParser) show(b *block, other string) {
	p.send(agui.Event{Type: agui.TextMessageContent, MessageID: b.id, Delta: other})
}

func (p *streamParser) sayAll(b *block, sentences []string) {
	for _, sentence := range sentences {
		p.say(b.message, sentence)
	}
}

func (p *streamParser) say(message int, sentence string) {
	p.mark(&p.firstSpoken)
	p.emitted = true
	p.spoken = append(p.spoken, sentence)
	p.speak(message, sentence)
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
