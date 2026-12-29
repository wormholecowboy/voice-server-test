// Package agui holds the AG-UI event shapes used by the turn log and
// the event stream. It follows the AG-UI spec
// (https://docs.ag-ui.com/concepts/events) without depending on any SDK:
// type in SCREAMING_SNAKE_CASE, camelCase fields, timestamp in Unix ms.
// threadId is the repo id and runId is the turn id. Anything AG-UI has
// no event for is a CUSTOM event whose name starts with "voice.".
package agui

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

// Event types.
const (
	RunStarted         = "RUN_STARTED"
	RunFinished        = "RUN_FINISHED"
	RunError           = "RUN_ERROR"
	TextMessageStart   = "TEXT_MESSAGE_START"
	TextMessageContent = "TEXT_MESSAGE_CONTENT"
	TextMessageEnd     = "TEXT_MESSAGE_END"
	ToolCallStart      = "TOOL_CALL_START"
	ToolCallArgs       = "TOOL_CALL_ARGS"
	ToolCallEnd        = "TOOL_CALL_END"
	ToolCallResult     = "TOOL_CALL_RESULT"
	StepStarted        = "STEP_STARTED"
	StepFinished       = "STEP_FINISHED"
	Custom             = "CUSTOM"
)

// Custom event names.
const (
	// SessionReset starts a new Claude conversation for a repo.
	// Its value is {"threadId": "<repo>"}.
	SessionReset = "voice.sessionReset"
	// Transcript carries what Brian said. Its value is {"text": "..."}.
	Transcript = "voice.transcript"
	// Audio announces a spoken segment. Its value is AudioValue.
	Audio = "voice.audio"
	// Screen carries the next piece of a message's screen block, as Markdown.
	// Its value is ScreenValue. It is tentative: the screen of a finished turn
	// is TurnResult.Screen.
	Screen = "voice.screen"
	// Step says what a finished tool call did, in words for Brian.
	// Its value is StepValue.
	Step = "voice.step"
	// CaughtUp says that a connection to a turn's event stream has sent
	// every event that was already buffered. It is sent with no SSE id and
	// is never logged. Its value is CaughtUpValue.
	CaughtUp = "voice.caughtUp"
)

// NoteNoSpeech is TurnResult.Note of a turn that skipped Claude because the
// memo was silent. Another note can follow it, after "; " (see NoSpeech).
const NoteNoSpeech = "no speech"

// Event is one AG-UI event. Only the fields for its Type are set.
// It is a single flat struct so a log line round-trips without knowing
// its type first.
type Event struct {
	Type      string `json:"type"`
	Timestamp int64  `json:"timestamp,omitempty"`

	// RUN_STARTED, RUN_FINISHED
	ThreadID string `json:"threadId,omitempty"`
	RunID    string `json:"runId,omitempty"`
	// RUN_FINISHED
	Result *TurnResult    `json:"result,omitempty"`
	Usage  TokenUsageList `json:"usage,omitempty"`

	// RUN_ERROR
	Message  string         `json:"message,omitempty"`
	Code     string         `json:"code,omitempty"`
	Metadata *ErrorMetadata `json:"metadata,omitempty"`

	// TEXT_MESSAGE_*
	MessageID string `json:"messageId,omitempty"`
	Role      string `json:"role,omitempty"`
	Delta     string `json:"delta,omitempty"`

	// TOOL_CALL_*
	ToolCallID      string `json:"toolCallId,omitempty"`
	ToolCallName    string `json:"toolCallName,omitempty"`
	ParentMessageID string `json:"parentMessageId,omitempty"`
	// TOOL_CALL_RESULT
	Content string `json:"content,omitempty"`

	// STEP_STARTED, STEP_FINISHED
	StepName string `json:"stepName,omitempty"`

	// CUSTOM
	Name  string          `json:"name,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
}

// TurnResult is the result of a finished turn, kept in RUN_FINISHED.
type TurnResult struct {
	SessionID  string `json:"sessionId"`
	Transcript string `json:"transcript"`
	// Reply is Claude's text outside the voice and screen blocks, for the
	// debug tab. In stream mode it holds that text of every message, and the
	// screens of the messages before the final one.
	Reply          string   `json:"reply"`
	Audio          string   `json:"audio"`
	MS             Timings  `json:"ms"`
	SessionCostUSD float64  `json:"sessionCostUsd"`
	Note           string   `json:"note"`
	MaxVolumeDB    *float64 `json:"maxVolumeDb,omitempty"`
	// ClientID is the id the app sent with the turn, so it can find this
	// line in history when the phone lost the answer.
	ClientID string `json:"clientId,omitempty"`
	// Spoken is the voice text on one line; Segments counts the audio clips;
	// SpokenFallback is set when the answer had no <spoken> block.
	Spoken         string   `json:"spoken"`
	Segments       int      `json:"segments"`
	SpokenFallback bool     `json:"spokenFallback"`
	ToolCalls      []string `json:"toolCalls,omitempty"`
	// Screen is the final message's screen, as Markdown. ScreenFallback is set
	// when Claude sent none and the server built it from the other parts. A
	// normal turn that ran Claude always has a screen, so a line without one is
	// a follow-up, a "no speech" turn or from before screens existed.
	Screen         string `json:"screen,omitempty"`
	ScreenFallback bool   `json:"screenFallback,omitempty"`
	// ScreenSpoken is the final message's part of Spoken, and ScreenAudio the
	// file with only that part, for Replay. It is the same file as Audio when
	// there is no other part and the clips were joined, and "" when that part
	// has no clip.
	ScreenSpoken string `json:"screenSpoken,omitempty"`
	ScreenAudio  string `json:"screenAudio,omitempty"`
	// Steps says what each tool call did (stream turns only).
	Steps []string `json:"steps,omitempty"`
	// FollowUp marks a voice-only question about the newest screen.
	FollowUp bool `json:"followUp,omitempty"`
}

// ErrorMetadata carries a failed turn's details. RUN_ERROR has no
// threadId or runId of its own, so they live here.
type ErrorMetadata struct {
	ThreadID    string   `json:"threadId"`
	RunID       string   `json:"runId"`
	Transcript  string   `json:"transcript"`
	MS          Timings  `json:"ms"`
	MaxVolumeDB *float64 `json:"maxVolumeDb,omitempty"`
	ClientID    string   `json:"clientId,omitempty"`
	// Steps and FollowUp are as in TurnResult. The last step can be a tool call
	// that Claude was still writing when the turn ended, so it never ran.
	Steps    []string `json:"steps,omitempty"`
	FollowUp bool     `json:"followUp,omitempty"`
}

// Timings are milliseconds per stage. A stage that did not run is absent.
type Timings struct {
	Convert  int64 `json:"convert,omitempty"`
	Loudness int64 `json:"loudness,omitempty"`
	STT      int64 `json:"stt,omitempty"`
	Claude   int64 `json:"claude,omitempty"`
	// TTS is the time spent making reply audio, any wait for the shared
	// Kokoro sidecar included (FirstAudioTTS leaves the wait out).
	TTS int64 `json:"tts,omitempty"`
	// FirstAudio is from the upload received to the first segment ready
	// (stream turns only).
	FirstAudio int64 `json:"firstAudio,omitempty"`
	// ClaudeFirstLine, ClaudeFirstText and ClaudeFirstSpoken are from the
	// spawn of the claude run that gave the result to its first stream-json
	// "system" line, first text delta and first sentence sent to speak
	// (stream turns only). They split Claude Code's start-up from the
	// model's own time.
	ClaudeFirstLine   int64 `json:"claudeFirstLine,omitempty"`
	ClaudeFirstText   int64 `json:"claudeFirstText,omitempty"`
	ClaudeFirstSpoken int64 `json:"claudeFirstSpoken,omitempty"`
	// FirstAudioTTS is Kokoro's own time for the first segment, without any
	// wait for the sidecar (stream turns only).
	FirstAudioTTS int64 `json:"firstAudioTTS,omitempty"`
	Total         int64 `json:"total"`
}

// MS returns d in whole milliseconds, at least 1: a timing field that is
// absent means the stage did not run, so a stage that ran never stores 0.
func MS(d time.Duration) int64 { return max(d.Milliseconds(), 1) }

// TokenUsage is AG-UI's token usage shape.
type TokenUsage struct {
	InputTokens           int64 `json:"inputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
	CachedInputTokens     int64 `json:"cachedInputTokens,omitempty"`
	CacheWriteInputTokens int64 `json:"cacheWriteInputTokens,omitempty"`
}

// TokenUsageList is AG-UI's RunFinished.usage, a list. Log lines from
// before Phase 3 hold one object; it still loads, as a one-item list.
type TokenUsageList []TokenUsage

// UnmarshalJSON accepts a list or a single object.
func (l *TokenUsageList) UnmarshalJSON(b []byte) error {
	if b = bytes.TrimSpace(b); len(b) > 0 && b[0] == '{' {
		var u TokenUsage
		if err := json.Unmarshal(b, &u); err != nil {
			return err
		}
		*l = TokenUsageList{u}
		return nil
	}
	var list []TokenUsage
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	*l = list
	return nil
}

// AudioValue is the value of a voice.audio event.
type AudioValue struct {
	Seq  int    `json:"seq"`
	URL  string `json:"url"`
	Text string `json:"text"`
}

// ScreenValue is the value of a voice.screen event. MessageID is the id of
// the text message that the piece came in.
type ScreenValue struct {
	MessageID string `json:"messageId"`
	Delta     string `json:"delta"`
}

// StepValue is the value of a voice.step event.
type StepValue struct {
	ToolCallID string `json:"toolCallId"`
	Text       string `json:"text"`
}

// CaughtUpValue is the value of a voice.caughtUp event: the id of the
// last event written before it, -1 when there was none.
type CaughtUpValue struct {
	LastID int `json:"lastId"`
}

// NewCustom returns a CUSTOM event whose value is v as JSON.
func NewCustom(name string, v any) Event {
	b, _ := json.Marshal(v)
	return Event{Type: Custom, Name: name, Value: b}
}

// Now returns the current time in Unix milliseconds.
func Now() int64 { return time.Now().UnixMilli() }

// NewSessionReset returns a voice.sessionReset event for a repo.
func NewSessionReset(repo string) Event {
	v, _ := json.Marshal(map[string]string{"threadId": repo})
	return Event{Type: Custom, Timestamp: Now(), Name: SessionReset, Value: v}
}

// ResetThread returns the threadId of a voice.sessionReset event, or "".
func (e Event) ResetThread() string {
	if e.Type != Custom || e.Name != SessionReset {
		return ""
	}
	var v struct {
		ThreadID string `json:"threadId"`
	}
	if json.Unmarshal(e.Value, &v) != nil {
		return ""
	}
	return v.ThreadID
}

// NoSpeech reports whether e ends a turn that skipped Claude because the
// memo was silent.
func (e Event) NoSpeech() bool {
	if e.Type != RunFinished || e.Result == nil {
		return false
	}
	first, _, _ := strings.Cut(e.Result.Note, "; ")
	return first == NoteNoSpeech
}
