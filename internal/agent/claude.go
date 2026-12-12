// Package agent runs Claude Code headless (claude -p) in a repo folder.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/run"
	"github.com/wormholecowboy/voice-server-test/internal/stage"
)

// SystemPrompt is appended to Claude Code's own system prompt for every turn.
// Phase 3 replaces it with the spoken-block prompt.
const SystemPrompt = "You are being spoken to by voice from a phone. The prompt is a speech transcript and may have misheard words; ask if a file name or command is unclear. Keep replies short and plain."

// WaitDelay gives Claude time to end its turn after SIGINT before it is killed.
const WaitDelay = 10 * time.Second

// NoteNewSession is logged when --resume failed and a new session was started.
const NoteNewSession = "new session"

// Opts describes one turn.
type Opts struct {
	ClaudePath     string
	RepoDir        string
	Prompt         string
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
	Type         string  `json:"type"`
	Subtype      string  `json:"subtype"`
	IsError      bool    `json:"is_error"`
	Result       string  `json:"result"`
	SessionID    string  `json:"session_id"`
	TotalCostUSD float64 `json:"total_cost_usd"`
	Usage        *struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// sessionGone matches Claude Code's messages for a session it cannot resume.
var sessionGone = regexp.MustCompile(`(?i)no conversation found|session.*(not found|does not exist|no longer exists)|(invalid|unknown).*session`)

// Args returns the claude arguments for a turn. The prompt is not among
// them: Ask sends it on stdin, so a transcript that starts with "-" (whisper
// writes "- Yeah." on a speaker change) is never read as an option.
func Args(o Opts) []string {
	args := []string{"-p", "--output-format", "json", "--permission-prompts", "none"}
	if o.SessionID != "" {
		args = append(args, "--resume", o.SessionID)
	}
	if o.PermissionMode != "" {
		args = append(args, "--permission-mode", o.PermissionMode)
	}
	if o.AllowedTools != "" {
		args = append(args, "--allowedTools", o.AllowedTools)
	}
	return append(args, "--append-system-prompt", SystemPrompt)
}

// Ask runs one turn. Errors are stage.Error with stage "claude".
// If resuming fails because the session is gone, it retries once
// without --resume and sets Note to NoteNewSession.
func Ask(ctx context.Context, o Opts) (Result, error) {
	res, gone, err := ask(ctx, o)
	if err != nil && gone && o.SessionID != "" && ctx.Err() == nil {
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
		Stdin:     strings.NewReader(o.Prompt),
		Timeout:   o.Timeout,
		WaitDelay: WaitDelay,
	})
	var out output
	parseErr := json.Unmarshal(LastJSONLine(stdout), &out)

	if runErr != nil {
		msg := runErr.Error()
		// A failure inside the run, such as a lapsed login, is the result text.
		if parseErr == nil && out.IsError && out.Result != "" {
			msg = "claude: " + out.Result
		}
		var re *run.Error
		gone := errors.As(runErr, &re) && !re.TimedOut && (sessionGone.MatchString(re.Stderr) || sessionGone.MatchString(out.Result))
		return Result{}, gone, errors.New(msg)
	}
	if parseErr != nil {
		return Result{}, false, fmt.Errorf("claude printed no JSON result: %v (output starts %q)", parseErr, head(stdout, 200))
	}
	if out.IsError || (out.Subtype != "" && out.Subtype != "success") {
		msg := out.Result
		if msg == "" {
			msg = "subtype " + out.Subtype
		}
		return Result{}, o.SessionID != "" && sessionGone.MatchString(out.Result), errors.New("claude: " + msg)
	}
	res = Result{Reply: out.Result, SessionID: out.SessionID, SessionCostUSD: out.TotalCostUSD}
	if u := out.Usage; u != nil {
		res.Usage = &agui.TokenUsage{
			InputTokens:           u.InputTokens,
			OutputTokens:          u.OutputTokens,
			CachedInputTokens:     u.CacheReadInputTokens,
			CacheWriteInputTokens: u.CacheCreationInputTokens,
		}
	}
	return res, false, nil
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
