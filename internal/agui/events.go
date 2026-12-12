// Package agui holds the AG-UI event shapes used by the turn log and,
// from Phase 3, the event stream. It follows the AG-UI spec
// (https://docs.ag-ui.com/concepts/events) without depending on any SDK:
// type in SCREAMING_SNAKE_CASE, camelCase fields, timestamp in Unix ms.
// threadId is the repo id and runId is the turn id. Anything AG-UI has
// no event for is a CUSTOM event whose name starts with "voice.".
package agui

import (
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
	Custom             = "CUSTOM"
)

// Custom event names.
const (
	// SessionReset starts a new Claude conversation for a repo.
	// Its value is {"threadId": "<repo>"}.
	SessionReset = "voice.sessionReset"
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
	Result *TurnResult `json:"result,omitempty"`
	Usage  *TokenUsage `json:"usage,omitempty"`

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
	TTS      int64 `json:"tts,omitempty"`
	Total    int64 `json:"total"`
}

// TokenUsage is AG-UI's token usage shape.
type TokenUsage struct {
	InputTokens           int64 `json:"inputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
	CachedInputTokens     int64 `json:"cachedInputTokens,omitempty"`
	CacheWriteInputTokens int64 `json:"cacheWriteInputTokens,omitempty"`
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
