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
	// CaughtUp says that a connection to a turn's event stream has sent
	// every event that was already buffered. It is sent with no SSE id and
	// is never logged. Its value is CaughtUpValue.
	CaughtUp = "voice.caughtUp"
)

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
	SessionID      string   `json:"sessionId"`
	Transcript     string   `json:"transcript"`
	Reply          string   `json:"reply"`
	Audio          string   `json:"audio"`
	MS             Timings  `json:"ms"`
	SessionCostUSD float64  `json:"sessionCostUsd"`
	Note           string   `json:"note"`
	MaxVolumeDB    *float64 `json:"maxVolumeDb,omitempty"`
	// ClientID is the id the app sent with the turn, so it can find this
	// line in history when the phone lost the answer.
	ClientID string `json:"clientId,omitempty"`
	// Spoken is the text sent to TTS; Segments counts the audio clips;
	// SpokenFallback is set when the answer had no <spoken> block.
	Spoken         string   `json:"spoken"`
	Segments       int      `json:"segments"`
	SpokenFallback bool     `json:"spokenFallback"`
	ToolCalls      []string `json:"toolCalls,omitempty"`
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
