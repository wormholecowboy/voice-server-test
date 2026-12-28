package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/stage"
)

var fakeClaude, _ = filepath.Abs("../../testdata/bin/claude")

// calls returns each recorded run's args.
func calls(t *testing.T, file string) [][]string {
	t.Helper()
	data, _ := os.ReadFile(file)
	var out [][]string
	var cur []string
	for _, l := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if l == "--END--" {
			out = append(out, cur)
			cur = nil
			continue
		}
		cur = append(cur, l)
	}
	return out
}

// stdinOf returns what the fake recorded from stdin (its STDIN: lines).
func stdinOf(args []string) string {
	var lines []string
	for _, a := range args {
		if strings.HasPrefix(a, "STDIN:") {
			lines = append(lines, strings.TrimPrefix(a, "STDIN:"))
		}
	}
	return strings.Join(lines, "\n")
}

func flag(args []string, name string) (string, bool) {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

func setup(t *testing.T) (Opts, string) {
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_CLAUDE_ARGS_FILE", argsFile)
	return Opts{ClaudePath: fakeClaude, RepoDir: t.TempDir(), Prompt: "what changed?",
		PermissionMode: "acceptEdits", Timeout: 10 * time.Second}, argsFile
}

func TestFirstTurnNoResume(t *testing.T) {
	o, argsFile := setup(t)
	res, err := Ask(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reply != "Fake reply about **the repo**." || res.SessionID != "sess-fake-1" || res.SessionCostUSD != 0.03 {
		t.Errorf("res = %+v", res)
	}
	if res.Usage == nil || res.Usage.InputTokens != 120 || res.Usage.CachedInputTokens != 1000 || res.Usage.CacheWriteInputTokens != 50 {
		t.Errorf("usage = %+v", res.Usage)
	}
	c := calls(t, argsFile)
	if len(c) != 1 {
		t.Fatalf("calls = %d", len(c))
	}
	args := c[0]
	if _, ok := flag(args, "--resume"); ok {
		t.Error("first turn passed --resume")
	}
	if args[0] != "-p" || args[1] != "--output-format" {
		t.Errorf("prompt passed as an argument: %q", args)
	}
	if in := stdinOf(args); in != "what changed?" {
		t.Errorf("stdin = %q", in)
	}
	if v, _ := flag(args, "--output-format"); v != "json" {
		t.Errorf("--output-format = %q", v)
	}
	if v, _ := flag(args, "--permission-prompts"); v != "none" {
		t.Errorf("--permission-prompts = %q", v)
	}
	if v, _ := flag(args, "--permission-mode"); v != "acceptEdits" {
		t.Errorf("--permission-mode = %q", v)
	}
	if v, _ := flag(args, "--append-system-prompt"); v != SystemPrompt {
		t.Errorf("--append-system-prompt = %q", v)
	}
	for _, a := range args {
		if a == "--bare" {
			t.Error("--bare must not be passed")
		}
	}
}

func TestSecondTurnResumes(t *testing.T) {
	o, argsFile := setup(t)
	o.SessionID = "sess-fake-1"
	o.PermissionMode = "auto"
	o.AllowedTools = "Bash(git log:*)"
	if _, err := Ask(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	args := calls(t, argsFile)[0]
	if v, _ := flag(args, "--resume"); v != "sess-fake-1" {
		t.Errorf("--resume = %q", v)
	}
	if v, _ := flag(args, "--permission-mode"); v != "auto" {
		t.Errorf("repo override not passed: %q", v)
	}
	if v, _ := flag(args, "--allowedTools"); v != "Bash(git log:*)" {
		t.Errorf("--allowedTools = %q", v)
	}
}

func TestReadOnlyPassesNoPermissionMode(t *testing.T) {
	o, argsFile := setup(t)
	o.PermissionMode = ""
	Ask(context.Background(), o)
	if _, ok := flag(calls(t, argsFile)[0], "--permission-mode"); ok {
		t.Error("empty permission mode still passed")
	}
}

func TestIsErrorIsClaudeStage(t *testing.T) {
	o, _ := setup(t)
	t.Setenv("FAKE_CLAUDE_MODE", "error")
	_, err := Ask(context.Background(), o)
	if stage.Of(err) != stage.Claude || !strings.Contains(err.Error(), "Not logged in") {
		t.Fatalf("err = %v", err)
	}
}

func TestGarbageOutput(t *testing.T) {
	o, _ := setup(t)
	t.Setenv("FAKE_CLAUDE_MODE", "garbage")
	_, err := Ask(context.Background(), o)
	if stage.Of(err) != stage.Claude || !strings.Contains(err.Error(), "no JSON") {
		t.Fatalf("err = %v", err)
	}
}

func TestResumeFailureRetriesOnce(t *testing.T) {
	o, argsFile := setup(t)
	t.Setenv("FAKE_CLAUDE_MODE", "resume_fail")
	t.Setenv("FAKE_CLAUDE_SESSION", "sess-new")
	o.SessionID = "gone"
	res, err := Ask(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Note != NoteNewSession || res.SessionID != "sess-new" {
		t.Errorf("res = %+v", res)
	}
	c := calls(t, argsFile)
	if len(c) != 2 {
		t.Fatalf("calls = %d", len(c))
	}
	if _, ok := flag(c[1], "--resume"); ok {
		t.Error("retry still passed --resume")
	}
}

func TestOtherFailureNotRetried(t *testing.T) {
	o, argsFile := setup(t)
	t.Setenv("FAKE_CLAUDE_MODE", "error")
	o.SessionID = "sess-fake-1"
	Ask(context.Background(), o)
	if n := len(calls(t, argsFile)); n != 1 {
		t.Errorf("calls = %d, want 1", n)
	}
}

func TestTimeout(t *testing.T) {
	o, _ := setup(t)
	t.Setenv("FAKE_CLAUDE_SLEEP", "5")
	o.Timeout = 200 * time.Millisecond
	_, err := Ask(context.Background(), o)
	if stage.Of(err) != stage.Claude || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
}

func TestLastJSONLine(t *testing.T) {
	got := string(LastJSONLine([]byte("warning: hook said hi\n{\"result\":\"x\"}\n")))
	if got != `{"result":"x"}` {
		t.Errorf("got %q", got)
	}
}

func TestPromptStartingWithDash(t *testing.T) {
	o, argsFile := setup(t)
	o.Prompt = "- Yeah. --resume what changed?"
	if _, err := Ask(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	args := calls(t, argsFile)[0]
	if _, ok := flag(args, "--resume"); ok {
		t.Error("prompt text was read as a flag")
	}
	if in := stdinOf(args); in != o.Prompt {
		t.Errorf("stdin = %q", in)
	}
}

// bothModes runs one turn in plain and in stream mode.
var bothModes = map[string]func(Opts) error{
	"plain": func(o Opts) error {
		_, err := Ask(context.Background(), o)
		return err
	},
	"stream": func(o Opts) error {
		_, err := AskStream(context.Background(), o, "t_1", func(agui.Event) {}, func(int, string) {})
		return err
	},
}

// checkArgs compares all arguments of a run made with setup's Opts. An exact
// list also finds a missing or repeated flag, and a message passed as an argument.
func checkArgs(t *testing.T, run []string, mode, session string) {
	t.Helper()
	want := []string{"-p", "--output-format", "json"}
	if mode == "stream" {
		want = []string{"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages"}
	}
	want = append(want, "--permission-prompts", "none")
	if session != "" {
		want = append(want, "--resume", session)
	}
	want = append(want, "--permission-mode", "acceptEdits",
		"--system-prompt-snapshot", "off", "--append-system-prompt", SystemPrompt)
	var got []string
	for _, a := range run {
		if !strings.HasPrefix(a, "STDIN:") {
			got = append(got, a)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("claude arguments\n got %q\nwant %q", got, want)
	}
}

// An open conversation keeps its first system prompt unless the resumed turn
// passes --system-prompt-snapshot off.
func TestSystemPromptReachesEveryTurn(t *testing.T) {
	for mode, askTurn := range bothModes {
		for _, session := range []string{"", "sess-fake-1"} {
			t.Run(mode+" session="+session, func(t *testing.T) {
				o, argsFile := setup(t)
				t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0")
				o.SessionID = session
				if err := askTurn(o); err != nil {
					t.Fatal(err)
				}
				checkArgs(t, calls(t, argsFile)[0], mode, session)
			})
		}
	}
}

func TestJoinLines(t *testing.T) {
	if got := joinLines("one\ntwo\nthree\n"); got != "one two three" {
		t.Errorf("got %q", got)
	}
}

func TestSystemPromptIsOneLine(t *testing.T) {
	if strings.TrimSpace(SystemPrompt) == "" {
		t.Fatal("the system prompt is empty")
	}
	if strings.ContainsAny(SystemPrompt, "\r\n") {
		t.Errorf("the system prompt has a line break: %q", SystemPrompt)
	}
	if strings.TrimSpace(SystemPrompt) != SystemPrompt || strings.Contains(SystemPrompt, "  ") {
		t.Errorf("the lines are not joined with one space: %q", SystemPrompt)
	}
}

// The code and the prompt must use the same mark.
func TestSystemPromptNamesTheFollowUpMark(t *testing.T) {
	if !strings.Contains(SystemPrompt, followUpMark) {
		t.Errorf("the system prompt does not name %s", followUpMark)
	}
}

// The mark is on stdin only for a follow-up, also when a lost conversation
// makes the turn run again. The system prompt stays the same, so the cache does too.
func TestFollowUpMark(t *testing.T) {
	for mode, askTurn := range bothModes {
		for _, followUp := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s followUp=%v", mode, followUp), func(t *testing.T) {
				o, argsFile := setup(t)
				t.Setenv("FAKE_CLAUDE_MODE", "resume_fail")
				t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0")
				o.SessionID = "gone"
				o.FollowUp = followUp
				if err := askTurn(o); err != nil {
					t.Fatal(err)
				}
				want := "what changed?"
				if followUp {
					want = "[follow-up]\nwhat changed?"
				}
				runs := calls(t, argsFile)
				if len(runs) != 2 {
					t.Fatalf("calls = %d, want the turn and its retry", len(runs))
				}
				for i, args := range runs {
					if in := stdinOf(args); in != want {
						t.Errorf("call %d: stdin = %q, want %q", i+1, in, want)
					}
				}
				// Only the message differs between the two kinds of turn.
				checkArgs(t, runs[0], mode, "gone")
				checkArgs(t, runs[1], mode, "")
			})
		}
	}
}

// Only Claude Code's own message about this conversation starts a new one.
// Any other error must not run the turn again: an edit could be made twice.
func TestOtherErrorsDoNotRunTheTurnAgain(t *testing.T) {
	cases := []struct{ name, turns, stderr, result string }{
		{"a tool's session on stderr", "0", "tmux session work not found", "API Error: 529 overloaded"},
		{"an unknown session flag on stderr", "0", "hook: unknown option --session", "API Error: 529 overloaded"},
		{"another conversation on stderr", "0", "No conversation found with session ID: another", "API Error: 529 overloaded"},
		{"the message, but Claude has worked", "1", "No conversation found with session ID: sess-fake-1", "API Error: 529 overloaded"},
		{"a session in the result", "0", "", "Login failed: session token not found"},
		{"the message as Claude's own text", "0", "", "No conversation found with session ID: sess-fake-1"},
	}
	for mode, askTurn := range bothModes {
		for _, c := range cases {
			t.Run(mode+" "+c.name, func(t *testing.T) {
				o, argsFile := setup(t)
				t.Setenv("FAKE_CLAUDE_MODE", "error")
				t.Setenv("FAKE_CLAUDE_TURNS", c.turns)
				t.Setenv("FAKE_CLAUDE_STDERR", c.stderr)
				t.Setenv("FAKE_CLAUDE_ERROR", c.result)
				o.SessionID = "sess-fake-1"
				err := askTurn(o)
				if stage.Of(err) != stage.Claude || !strings.Contains(err.Error(), c.result) {
					t.Errorf("err = %v, want %q", err, c.result)
				}
				if n := len(calls(t, argsFile)); n != 1 {
					t.Errorf("claude ran %d times, want 1", n)
				}
			})
		}
	}
}

func TestLostConversationWithOtherStderrLines(t *testing.T) {
	for mode, askTurn := range bothModes {
		t.Run(mode, func(t *testing.T) {
			o, argsFile := setup(t)
			t.Setenv("FAKE_CLAUDE_MODE", "resume_fail")
			t.Setenv("FAKE_CLAUDE_STDERR", "warning: a hook was slow")
			t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0")
			o.SessionID = "gone"
			if err := askTurn(o); err != nil {
				t.Fatal(err)
			}
			runs := calls(t, argsFile)
			if len(runs) != 2 {
				t.Fatalf("claude ran %d times, want the turn and its retry", len(runs))
			}
			checkArgs(t, runs[1], mode, "")
		})
	}
}

// A turn that hit the time limit never runs again.
func TestNoRetryAfterTimeout(t *testing.T) {
	for mode, askTurn := range bothModes {
		t.Run(mode, func(t *testing.T) {
			o, argsFile := setup(t)
			t.Setenv("FAKE_CLAUDE_MODE", "resume_fail_hang")
			o.SessionID = "gone"
			o.Timeout = 400 * time.Millisecond
			if err := askTurn(o); err == nil || !strings.Contains(err.Error(), "timed out") {
				t.Errorf("err = %v, want a timeout", err)
			}
			if n := len(calls(t, argsFile)); n != 1 {
				t.Errorf("claude ran %d times, want 1", n)
			}
		})
	}
}
