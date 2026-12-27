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
		{"", 0, 17, []string{"GATE 0: PASS", snapshotOff, "It said: MAPLE", "must give the new word, CEDAR. It said: CEDAR"},
			[]string{"FAIL", "UNCLEAR", "Look:", "Probe 2 again"}},
		{"live-status", 0, 23, []string{"FAIL    Same prompt after a file edit: cache lost", "The same round again", "Probe 2 again", "GATE 0: PASS", bothFlags}, nil},
		{"text-outside", 0, 17, []string{"GATE 0: PASS", "Look: there is text after the screen block"}, nil},
		{"blocks-twice", 0, 17, []string{"GATE 0: PASS", "Look: there is more than one spoken or screen block"}, nil},
		{"lower-word", 0, 17, []string{"GATE 0: PASS"}, nil},
		{"one-miss", 0, 21, []string{"FAIL    Same prompt after a commit: cache lost", "PASS    Same prompt after a commit", "GATE 0: PASS", snapshotOff}, []string{"Probe 2 again"}},
		{"off-ignored", 1, 10, []string{"FAIL    1.", "not run 2.", "GATE 0: NOT PASSED", fallback}, []string{runAgain, fixPrompt}},
		{"two-misses", 1, 16, []string{"FAIL    Same prompt: cache lost", "FAIL    Same prompt after a commit: cache lost", "UNCLEAR 2.", runAgain}, []string{"Probe 2 again", fallback}},
		{"exclude-breaks-new", 1, 23, []string{"FAIL    Changed prompt: Claude followed the OLD prompt", fallback}, []string{runAgain}},
		{"first-resume", 1, 18, []string{"FAIL    Same prompt: cache lost", fallback}, []string{runAgain}},
		{"after-tool", 1, 34, []string{"PASS    Same prompt, turn with a tool", "FAIL    Same prompt after a turn with a tool: cache lost", fallback}, []string{runAgain}},
		{"tool-loss", 1, 30, []string{"FAIL    Same prompt, turn with a tool: cache lost", fallback}, []string{runAgain}},
		{"plain-input", 1, 17, []string{"UNCLEAR 2.", "no usable cache numbers", runAgain}, []string{fallback}},
		{"no-cache", 1, 18, []string{"PASS    1.", "FAIL    2.", fallback}, []string{runAgain, fixPrompt}},
		{"all-cached", 1, 17, []string{"UNCLEAR 2.", runAgain}, []string{fallback, fixPrompt}},
		{"no-usage", 1, 17, []string{"UNCLEAR 2.", "no usable cache numbers", runAgain}, []string{fallback, fixPrompt}},
		{"no-tool", 1, 17, []string{"UNCLEAR 2.", "Claude used no tool", runAgain}, []string{fallback, fixPrompt}},
		{"no-code-word", 1, 10, []string{"UNCLEAR 1.", "Claude gave no code word: I cannot say.", "not run 2.", runAgain}, []string{fallback, fixPrompt}},
		{"both-words", 1, 10, []string{"UNCLEAR 1.", "Claude gave both code words", runAgain}, []string{fallback}},
		{"text-before", 1, 17, []string{"FAIL    Question 1", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"empty-blocks", 1, 17, []string{"FAIL    Question 1", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"two-spoken", 1, 17, []string{"FAIL    Question 1", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"no-screen", 1, 17, []string{"FAIL    Question 1", "FAIL    3.", fixPrompt, snapshotOff}, []string{fallback, runAgain}},
		{"screen-first", 1, 17, []string{"FAIL    Question 1", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"text-between", 1, 17, []string{"FAIL    Question 1", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"screen-inside", 1, 17, []string{"PASS    Question 3", "FAIL    Follow-up", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"screen-follow", 1, 17, []string{"PASS    Question 3", "FAIL    Follow-up", "FAIL    3.", fixPrompt}, []string{fallback, runAgain}},
		{"error", 2, 1, []string{"STOP  claude failed (exit 1): Not logged in"}, []string{"GATE 0"}},
		{"bad-start", 2, 0, []string{"does not start: env: node"}, []string{"GATE 0", "claude update"}},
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

// runProbe runs the probe from dir, for tests that need more than a mode of the fake.
func runProbe(t *testing.T, dir string, env ...string) (output string, exit int) {
	t.Helper()
	cmd := exec.Command(filepath.Join(repoRoot, "scripts", "prompt-probe.sh"))
	cmd.Dir = dir
	cmd.Env = append(cleanEnv(), "TMPDIR="+t.TempDir(), "FAKE_PROBE_STATE="+t.TempDir())
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	return string(out), cmd.ProcessState.ExitCode()
}

// With GIT_DIR set, as in a git hook, git -C does not choose the repo. The
// probe's commits must still go to its temp repo.
func TestPromptProbeLeavesRealRepoAlone(t *testing.T) {
	t.Parallel()
	realRepo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@localhost", "commit", "-q", "--allow-empty", "-m", "first"},
	} {
		if out, err := git(realRepo, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	out, exit := runProbe(t, realRepo, "HOME="+t.TempDir(), "CLAUDE="+testdata("bin", "claude-probe"),
		"GIT_DIR="+filepath.Join(realRepo, ".git"), "GIT_WORK_TREE="+realRepo)
	if exit != 0 {
		t.Errorf("exit = %d\n%s", exit, out)
	}
	count, err := git(realRepo, "rev-list", "--count", "--all").Output()
	if err != nil || strings.TrimSpace(string(count)) != "1" {
		t.Errorf("the real repo has %s commits (%v), want 1", count, err)
	}
}

// Which claude runs: the one of the config, also with a relative path, and
// never another one when the config is broken.
func TestPromptProbeFindsClaude(t *testing.T) {
	t.Parallel()
	fake, err := os.ReadFile(testdata("bin", "claude-probe"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, config string
		env          []string
		exit         int
		want         string
	}{
		{"home path", `{"tools":{"claude":"~/.voice-server/my-claude"}}`, nil, 0, "/.voice-server/my-claude, from "},
		{"relative to the config", `{"tools":{"claude":"./my-claude"}}`, nil, 0, "my-claude, from "},
		{"relative to the start folder", `{"tools":{"claude":"/no/claude"}}`, []string{"CLAUDE=./my-claude"}, 0, "my-claude, from CLAUDE)"},
		{"missing claude", `{"tools":{"claude":"/no/claude"}}`, nil, 2, "claude not found: /no/claude"},
		{"broken config", `{"tools":`, nil, 2, "no tools.claude in "},
		{"relative config", `{"tools":{"claude":"./my-claude"}}`, []string{"CONFIG=config.json"}, 0, "my-claude, from "},
		{"own config that is missing", `{"tools":{"claude":"./my-claude"}}`, []string{"CONFIG=other.json"}, 2, "other.json"},
		{"no claude in the config", `{"tools":{}}`, nil, 2, "no tools.claude in "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			dir := filepath.Join(home, ".voice-server")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(c.config), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "my-claude"), fake, 0o700); err != nil {
				t.Fatal(err)
			}
			out, exit := runProbe(t, dir, append(c.env, "HOME="+home)...)
			if exit != c.exit || !strings.Contains(out, c.want) {
				t.Errorf("exit = %d, want %d and %q in:\n%s", exit, c.exit, c.want, out)
			}
		})
	}
}

// A second run soon after the first one must not read what the first one left
// in the cache, or its control turn proves nothing.
func TestPromptProbeRunsTwice(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	for run := 1; run <= 2; run++ {
		out, exit := runProbe(t, repoRoot, "HOME="+t.TempDir(), "CLAUDE="+testdata("bin", "claude-probe"), "FAKE_PROBE_STATE="+state)
		if exit != 0 {
			t.Errorf("run %d: exit = %d\n%s", run, exit, out)
		}
	}
}
