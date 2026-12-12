package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
