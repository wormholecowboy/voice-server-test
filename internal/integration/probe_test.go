//go:build integration

package integration

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestPromptProbe runs scripts/prompt-probe.sh (two-channels Task 1) on a
// fake Claude Code that keeps conversations and a prompt cache. It checks
// that each way in which Gate 0 can fail gives the right verdict. It says
// nothing about real Claude: Brian runs the script on the mini for that.
func TestPromptProbe(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	const (
		snapshotOff = "Task 3 uses: --system-prompt-snapshot off\n"
		bothFlags   = "Task 3 uses: --system-prompt-snapshot off --exclude-dynamic-system-prompt-sections\n"
		fallback    = "Task 3 needs its fallback"
		runAgain    = "Run the probe one more time."
		fixPrompt   = "The prompt text needs a change: internal/agent/system-prompt.txt"
	)
	cases := []struct {
		mode  string // FAKE_PROBE_MODE
		exit  int
		calls int
		want  []string
		never []string
	}{
		{"", 0, 17, []string{"GATE 0: PASS", snapshotOff, "followed the old prompt (the docs say: old)"},
			[]string{"FAIL", "UNCLEAR", "Look:", "Probe 2 again"}},
		{"live-status", 0, 24, []string{"FAIL    Same prompt after a file edit: cache lost",
			"FAIL    Same prompt after a commit: cache lost", "Probe 2 again", "GATE 0: PASS", bothFlags}, nil},
		{"text-outside", 0, 17, []string{"GATE 0: PASS", "Look: there is text outside the two blocks"}, nil},
		{"off-ignored", 1, 10, []string{"FAIL    1.", "not run 2.", "GATE 0: NOT PASSED", fallback}, []string{runAgain, fixPrompt}},
		{"no-cache", 1, 24, []string{"PASS    1.", "FAIL    2.", fallback}, []string{runAgain, fixPrompt}},
		{"all-cached", 1, 17, []string{"UNCLEAR 2.", runAgain}, []string{fallback, fixPrompt}},
		{"no-usage", 1, 17, []string{"UNCLEAR 2.", "no usable cache numbers", runAgain}, []string{fallback, fixPrompt}},
		{"no-tool", 1, 17, []string{"UNCLEAR 2.", "Claude used no tool", runAgain}, []string{fallback, fixPrompt}},
		{"no-code-word", 1, 10, []string{"UNCLEAR 1.", "not run 2.", runAgain}, []string{fallback, fixPrompt}},
		{"no-screen", 1, 17, []string{"FAIL    Question 1", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"screen-first", 1, 17, []string{"FAIL    Question 1", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"text-between", 1, 17, []string{"FAIL    Question 1", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"screen-inside", 1, 17, []string{"PASS    Question 3", "FAIL    Follow-up", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"screen-follow", 1, 17, []string{"PASS    Question 3", "FAIL    Follow-up", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"error", 2, 1, []string{"STOP  claude failed (exit 1): Not logged in"}, []string{"GATE 0"}},
		{"no-flag", 2, 0, []string{"run `claude update`"}, []string{"GATE 0"}},
	}
	for _, c := range cases {
		name := c.mode
		if name == "" {
			name = "all good"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			state, home, temp := t.TempDir(), t.TempDir(), t.TempDir()
			cmd := exec.Command(filepath.Join(repoRoot, "scripts", "prompt-probe.sh"))
			cmd.Env = append(cleanEnv(), "HOME="+home, "TMPDIR="+temp, "CLAUDE="+testdata("bin", "claude-probe"),
				"FAKE_PROBE_STATE="+state, "FAKE_PROBE_MODE="+c.mode)
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			err := cmd.Run()
			var exitErr *exec.ExitError
			if err != nil && !errors.As(err, &exitErr) {
				t.Fatal(err)
			}
			if got := cmd.ProcessState.ExitCode(); got != c.exit {
				t.Errorf("exit = %d, want %d", got, c.exit)
			}
			for _, w := range c.want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("output lacks %q", w)
				}
			}
			for _, n := range c.never {
				if strings.Contains(out.String(), n) {
					t.Errorf("output has %q", n)
				}
			}
			lastCall := checkProbeCalls(t, state, temp, c.calls)
			usesFallback := slices.Contains(c.want, fallback)
			if usesFallback && strings.Contains(lastCall, "--system-prompt-snapshot") {
				t.Error("probe 3 used the flag that Task 3 will not use")
			}
			if files, _ := os.ReadDir(home); len(files) != 0 {
				t.Errorf("the probe wrote to the home folder: %v", files)
			}
			// The temp repo goes away, unless the raw answers can help.
			kept, _ := os.ReadDir(temp)
			if wantKept := c.exit != 0 && c.calls > 0; (len(kept) == 1) != wantKept {
				t.Errorf("temp folder holds %d entries, want it kept: %v", len(kept), wantKept)
			}
			if t.Failed() {
				t.Logf("output:\n%s", &out)
			}
		})
	}
}

// checkProbeCalls checks how often the probe ran Claude, that each run was in
// the temp repo, and that no message or prompt went in the wrong place. It
// returns the folder and the arguments of the last run.
func checkProbeCalls(t *testing.T, state, temp string, want int) (lastCall string) {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(state, "calls"))
	calls := strings.Split(string(data), "\n--END--\n")
	calls = calls[:len(calls)-1]
	if len(calls) != want {
		t.Errorf("claude ran %d times, want %d", len(calls), want)
	}
	realTemp, err := filepath.EvalSymlinks(temp)
	if err != nil {
		t.Fatal(err)
	}
	promptFile, err := os.ReadFile(filepath.Join(repoRoot, "internal", "agent", "system-prompt.txt"))
	if err != nil {
		t.Fatal(err)
	}
	prompt := strings.ReplaceAll(strings.TrimSuffix(string(promptFile), "\n"), "\n", " ")
	withPrompt := 0
	for _, call := range calls {
		if dir, _, _ := strings.Cut(call, "\n"); !strings.HasPrefix(dir, realTemp) {
			t.Errorf("claude ran outside the temp repo, in %s", dir)
		}
		if strings.Contains(call, "Reply with") {
			t.Errorf("the message is an argument, not stdin: %s", call)
		}
		if strings.Contains(call, "\n"+prompt) {
			withPrompt++
		}
		lastCall = call
	}
	// Every call of probes 2 and 3 uses the prompt file; probe 1 has 6 calls.
	if wantPrompt := max(want-6, 0); withPrompt != wantPrompt {
		t.Errorf("%d calls had the prompt of system-prompt.txt, want %d", withPrompt, wantPrompt)
	}
	return lastCall
}
