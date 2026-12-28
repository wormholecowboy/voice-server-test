// Package agent runs Claude Code headless (claude -p) in a repo folder.
package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/run"
	"github.com/wormholecowboy/voice-server-test/internal/stage"
)

//go:embed system-prompt.txt
var systemPromptText string

// SystemPrompt is appended to Claude Code's own system prompt for every
// turn: streaming or not, follow-up or not. It asks for a voice block and a
// screen block. Do not change it at run time. It is system-prompt.txt as one
// line, because the fake Claude of the tests logs one argument per line;
// scripts/prompt-probe.sh joins the file the same way.
var SystemPrompt = joinLines(systemPromptText)

func joinLines(text string) string {
	return strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", " ")
}

// followUpMark is the first line of a follow-up's message. SystemPrompt tells
// Claude to answer such a message with the voice block only. The mark is in
// the message because a second system prompt would lose the prompt cache.
const followUpMark = "[follow-up]"

// WaitDelay gives Claude time to end its turn after SIGINT before it is killed.
const WaitDelay = 10 * time.Second

// NoteNewSession is logged when --resume failed and a new session was started.
const NoteNewSession = "new session"

// Opts describes one turn.
type Opts struct {
	ClaudePath     string
	RepoDir        string
	Prompt         string
	FollowUp       bool   // puts followUpMark before Prompt: Claude then answers with the voice block only
	SessionID      string // "" starts a new conversation
	PermissionMode string // "" passes no --permission-mode (read-only defaults)
	AllowedTools   string // "" passes no --allowedTools
	Timeout        time.Duration
}

// Result is Claude's answer for one turn.
type Result struct {
	Reply     string
	SessionID string
	// SessionCostUSD is the whole conversation's total so far, not this
	// turn's, when the turn resumed a session. On a subscription it is an estimate.
	SessionCostUSD float64
	Usage          *agui.TokenUsage
	Note           string
}

// output is the JSON that claude -p --output-format json prints.
type output struct {
	Type         string     `json:"type"`
	Subtype      string     `json:"subtype"`
	IsError      bool       `json:"is_error"`
	Result       string     `json:"result"`
	NumTurns     int        `json:"num_turns"`
	SessionID    string     `json:"session_id"`
	TotalCostUSD float64    `json:"total_cost_usd"`
	Usage        *usageJSON `json:"usage"`
}

type usageJSON struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

func (u *usageJSON) usage() *agui.TokenUsage {
	if u == nil {
		return nil
	}
	return &agui.TokenUsage{
		InputTokens:           u.InputTokens,
		OutputTokens:          u.OutputTokens,
		CachedInputTokens:     u.CacheReadInputTokens,
		CacheWriteInputTokens: u.CacheCreationInputTokens,
	}
}

// lostSession is what Claude Code prints on stderr, with the session id after
// it, when it cannot find the conversation to resume (checked with 2.1.358).
const lostSession = "No conversation found with session ID: "

// sessionGone reports that a run failed because Claude Code lost the
// conversation sessionID before the turn did anything, so the turn can run
// again in a new one. Any other error may come after an edit, so the match is
// exact: no other text about a session counts, and none in the result line.
func sessionGone(runErr error, out output, sessionID string) bool {
	var re *run.Error
	if sessionID == "" || !errors.As(runErr, &re) || re.TimedOut {
		return false
	}
	if out.NumTurns > 0 {
		return false // Claude has worked
	}
	return strings.Contains(re.Stderr, lostSession+sessionID)
}

// Args returns the claude arguments for a turn. The prompt is not among
// them: Ask sends it on stdin, so a transcript that starts with "-" (whisper
// writes "- Yeah." on a speaker change) is never read as an option.
func Args(o Opts) []string {
	return buildArgs(o, "json")
}

// StreamArgs is Args with stream-json output: --verbose (Claude Code pairs
// it with stream-json in -p mode) and --include-partial-messages for the
// text deltas. Every other flag is the same.
func StreamArgs(o Opts) []string {
	return buildArgs(o, "stream-json", "--verbose", "--include-partial-messages")
}

func buildArgs(o Opts, format string, extra ...string) []string {
	args := append([]string{"-p", "--output-format", format}, extra...)
	args = append(args, "--permission-prompts", "none")
	if o.SessionID != "" {
		args = append(args, "--resume", o.SessionID)
	}
	if o.PermissionMode != "" {
		args = append(args, "--permission-mode", o.PermissionMode)
	}
	if o.AllowedTools != "" {
		args = append(args, "--allowedTools", o.AllowedTools)
	}
	// Without "off", a resumed conversation keeps the system prompt of its
	// first turn until a compact, so a new SystemPrompt does not reach the open
	// ones. The cost: the first turn after a change of SystemPrompt reads the
	// whole conversation again without the cache.
	return append(args, "--system-prompt-snapshot", "off", "--append-system-prompt", SystemPrompt)
}

// message is what Claude reads on stdin.
func (o Opts) message() string {
	if !o.FollowUp {
		return o.Prompt
	}
	return followUpMark + "\n" + o.Prompt
}

// Ask runs one turn. Errors are stage.Error with stage "claude".
// If resuming fails because the session is gone, it retries once
// without --resume and sets Note to NoteNewSession.
func Ask(ctx context.Context, o Opts) (Result, error) {
	res, gone, err := ask(ctx, o)
	if err != nil && gone && ctx.Err() == nil {
		o.SessionID = ""
		res, _, err = ask(ctx, o)
		if err == nil {
			res.Note = NoteNewSession
		}
	}
	return res, stage.Wrap(stage.Claude, err)
}

func ask(ctx context.Context, o Opts) (res Result, sessionGoneErr bool, err error) {
	stdout, runErr := run.Cmd(ctx, run.Opts{
		Path:      o.ClaudePath,
		Args:      Args(o),
		Dir:       o.RepoDir,
		Stdin:     strings.NewReader(o.message()),
		Timeout:   o.Timeout,
		WaitDelay: WaitDelay,
	})
	var out output
	parseErr := json.Unmarshal(LastJSONLine(stdout), &out)
	if runErr == nil && parseErr != nil {
		return Result{}, false, fmt.Errorf("claude printed no JSON result: %v (output starts %q)", parseErr, head(stdout, 200))
	}
	if err := judge(runErr, out, parseErr == nil); err != nil {
		return Result{}, sessionGone(runErr, out, o.SessionID), err
	}
	return Result{Reply: out.Result, SessionID: out.SessionID, SessionCostUSD: out.TotalCostUSD, Usage: out.Usage.usage()}, false, nil
}

// judge applies the error rules shared by Ask and AskStream to a finished
// run and its result line (haveOut false when there was none).
func judge(runErr error, out output, haveOut bool) error {
	if runErr != nil {
		msg := runErr.Error()
		// A failure inside the run, such as a lapsed login, is the result text.
		if haveOut && out.IsError && out.Result != "" {
			msg = "claude: " + out.Result
		}
		return errors.New(msg)
	}
	if out.IsError || (out.Subtype != "" && out.Subtype != "success") {
		msg := out.Result
		if msg == "" {
			msg = "subtype " + out.Subtype
		}
		return errors.New("claude: " + msg)
	}
	return nil
}

// LastJSONLine returns the last line of out that looks like a JSON object,
// in case a hook or warning printed something first.
func LastJSONLine(out []byte) []byte {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); strings.HasPrefix(l, "{") {
			return []byte(l)
		}
	}
	return []byte(strings.TrimSpace(string(out)))
}

func head(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n])
	}
	return string(b)
}
