//go:build integration

package integration

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	probeSnapshotOff = "--system-prompt-snapshot off"
	probeBothFlags   = "--system-prompt-snapshot off --exclude-dynamic-system-prompt-sections"
)

// probeRun is one finished run of scripts/prompt-probe.sh.
type probeRun struct {
	output     string
	exit       int
	calls      [][]string // per claude run: its folder, then its arguments
	home, temp string
}

// runProbe runs the probe from dir on the fake claude. The fake is also the
// first claude on PATH, and the caller's CLAUDE and CONFIG do not count, so no
// test can start a real claude. env comes last and wins.
func runProbe(t *testing.T, dir string, env ...string) probeRun {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	fakeClaude := testdata("bin", "claude-probe")
	fakePath, state := t.TempDir(), t.TempDir()
	if err := os.Symlink(fakeClaude, filepath.Join(fakePath, "claude")); err != nil {
		t.Fatal(err)
	}
	run := probeRun{home: t.TempDir(), temp: t.TempDir()}
	cmd := exec.Command(filepath.Join(repoRoot, "scripts", "prompt-probe.sh"))
	cmd.Dir = dir
	cmd.Env = append(cleanEnv(), "CLAUDE="+fakeClaude, "CONFIG=", "HOME="+run.home, "TMPDIR="+run.temp,
		"FAKE_PROBE_STATE="+state, "PATH="+fakePath+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	run.output, run.exit = string(out), cmd.ProcessState.ExitCode()

	data, err := os.ReadFile(filepath.Join(state, "calls"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, call := range strings.SplitAfter(string(data), "\n--END--\n") {
		if call != "" {
			run.calls = append(run.calls, strings.Split(strings.TrimSuffix(call, "\n--END--\n"), "\n"))
		}
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("output:\n%s", run.output)
		}
	})
	return run
}

// TestPromptProbe runs scripts/prompt-probe.sh (two-channels Task 1) on a
// fake Claude Code that keeps conversations and a prompt cache. It checks
// that each way in which Gate 0 can fail gives the right verdict. It says
// nothing about real Claude: Brian runs the script on the mini for that.
func TestPromptProbe(t *testing.T) {
	const (
		usesOff   = "Task 3 uses: " + probeSnapshotOff + "\n"
		usesBoth  = "Task 3 uses: " + probeBothFlags + "\n"
		fallback  = "Task 3 needs its fallback"
		runAgain  = "Run the probe one more time."
		fixPrompt = "The prompt text needs a change: internal/agent/system-prompt.txt"
	)
	badShape := []string{"FAIL    Question 1", "FAIL    Question 2", "FAIL    Question 3", "PASS    Follow-up", "FAIL    3.", fixPrompt, usesOff}
	badFollowUp := []string{"PASS    Question 3", "FAIL    Follow-up", "FAIL    3.", fixPrompt, usesOff}
	cases := []struct {
		mode       string // FAKE_PROBE_MODE
		exit       int
		calls      int
		shapeFlags string // the flags of probe 3
		want       []string
		never      []string
	}{
		{"", 0, 17, probeSnapshotOff, []string{"model: fake-model", "It said: MAPLE",
			"PASS    Flag only on the resume", "PASS    Flag on both turns",
			"must give the new word, CEDAR. It said: CEDAR", "GATE 0: PASS", usesOff},
			[]string{"FAIL", "UNCLEAR", "Look:", "Probe 2 again"}},
		{"lower-word", 0, 17, probeSnapshotOff, []string{"It said: cedar", "GATE 0: PASS"}, nil},

		// Probe 1
		{"off-ignored", 1, 10, "", []string{"FAIL    Flag only on the resume", "FAIL    Flag on both turns", "FAIL    1.", "not run 2.", "GATE 0: NOT PASSED", fallback}, []string{runAgain, fixPrompt}},
		{"resume-off-ignored", 1, 10, "", []string{"FAIL    Flag only on the resume", "PASS    Flag on both turns", "FAIL    1.", fallback}, []string{runAgain}},
		{"no-code-word", 1, 10, "", []string{"UNCLEAR 1.", "Claude gave no code word: I cannot say.", "not run 2.", runAgain}, []string{fallback, fixPrompt}},
		{"both-words", 1, 10, "", []string{"UNCLEAR 1.", "Claude gave both code words", runAgain}, []string{fallback}},

		// Probe 2
		{"live-status", 0, 23, probeBothFlags, []string{"FAIL    Same prompt after a file edit: cache lost", "The same round again", "Probe 2 again", "GATE 0: PASS", usesBoth}, nil},
		{"live-log", 0, 25, probeBothFlags, []string{"PASS    Same prompt after a file edit", "FAIL    Same prompt after a commit: cache lost", "GATE 0: PASS", usesBoth}, nil},
		{"one-miss", 0, 21, probeSnapshotOff, []string{"FAIL    Same prompt after a commit: cache lost", "PASS    Same prompt after a commit", "GATE 0: PASS", usesOff}, []string{"Probe 2 again"}},
		{"two-misses", 1, 16, probeSnapshotOff, []string{"FAIL    Same prompt: cache lost", "FAIL    Same prompt after a commit: cache lost", "UNCLEAR 2.", runAgain}, []string{"Probe 2 again", fallback}},
		{"exclude-breaks-new", 1, 23, "", []string{"FAIL    Changed prompt: Claude followed the OLD prompt", fallback}, []string{runAgain}},
		{"first-resume", 1, 18, "", []string{"FAIL    Same prompt: cache lost", fallback}, []string{runAgain}},
		{"after-tool", 1, 34, "", []string{"PASS    Same prompt, turn with a tool", "FAIL    Same prompt after a turn with a tool: cache lost", fallback}, []string{runAgain}},
		{"tool-loss", 1, 30, "", []string{"FAIL    Same prompt, turn with a tool: cache lost", fallback}, []string{runAgain}},
		{"no-cache", 1, 18, "", []string{"PASS    1.", "FAIL    2.", fallback}, []string{runAgain, fixPrompt}},
		{"plain-input", 1, 17, probeSnapshotOff, []string{"UNCLEAR 2.", "UNCLEAR Changed prompt: no usable cache numbers", runAgain}, []string{fallback}},
		{"no-usage", 1, 17, probeSnapshotOff, []string{"UNCLEAR 2.", "UNCLEAR Changed prompt: no usable cache numbers", runAgain}, []string{fallback, fixPrompt}},
		{"all-cached", 1, 17, probeSnapshotOff, []string{"UNCLEAR 2.", "UNCLEAR Changed prompt kept the cache", runAgain}, []string{fallback, fixPrompt}},
		{"no-tool", 1, 17, probeSnapshotOff, []string{"UNCLEAR 2.", "Claude used no tool", runAgain}, []string{fallback, fixPrompt}},

		// Probe 3
		{"text-outside", 0, 17, probeSnapshotOff, []string{"GATE 0: PASS", "Look: there is text after the screen block"}, nil},
		{"blocks-twice", 0, 17, probeSnapshotOff, []string{"GATE 0: PASS", "Look: there is more than one spoken or screen block"}, nil},
		{"no-token", 0, 17, probeSnapshotOff, []string{"GATE 0: PASS", "Look: the screen does not start with a status token"}, nil},
		{"no-screen", 1, 17, probeSnapshotOff, append(badShape, "Claude's raw answers: /"), []string{fallback, runAgain}},
		{"open-screen", 1, 17, probeSnapshotOff, badShape, nil},
		{"empty-spoken", 1, 17, probeSnapshotOff, badShape, nil},
		{"empty-screen", 1, 17, probeSnapshotOff, badShape, nil},
		{"text-before", 1, 17, probeSnapshotOff, badShape, nil},
		{"text-between", 1, 17, probeSnapshotOff, badShape, nil},
		{"two-spoken", 1, 17, probeSnapshotOff, badShape, nil},
		{"screen-first", 1, 17, probeSnapshotOff, badShape, nil},
		{"follow-outside", 1, 17, probeSnapshotOff, badFollowUp, nil},
		{"follow-before", 1, 17, probeSnapshotOff, badFollowUp, nil},
		{"follow-no-block", 1, 17, probeSnapshotOff, badFollowUp, nil},
		{"screen-inside", 1, 17, probeSnapshotOff, badFollowUp, nil},
		{"screen-follow", 1, 17, probeSnapshotOff, badFollowUp, nil},

		// The probe cannot run
		{"error", 2, 1, "", []string{"STOP  claude failed (exit 1): Not logged in", "stderr of the failed turn", "Claude's raw answers: /"}, []string{"GATE 0"}},
		{"error-exit0", 2, 1, "", []string{"STOP  claude failed (exit 0): Not logged in"}, []string{"GATE 0"}},
		{"bad-subtype", 2, 1, "", []string{"STOP  claude failed (exit 0): error_max_turns"}, []string{"GATE 0"}},
		{"bad-exit", 2, 1, "", []string{"STOP  claude failed (exit 1)"}, []string{"GATE 0"}},
		{"no-result", 2, 1, "", []string{"STOP  claude failed (exit 0): no result line"}, []string{"GATE 0"}},
		{"bad-start", 2, 0, "", []string{"does not start: env: node"}, []string{"GATE 0", "claude update"}},
		{"no-flag", 2, 0, "", []string{"run `claude update`"}, []string{"GATE 0"}},
	}
	for _, c := range cases {
		name := c.mode
		if name == "" {
			name = "all good"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run := runProbe(t, repoRoot, "FAKE_PROBE_MODE="+c.mode)
			if run.exit != c.exit {
				t.Errorf("exit = %d, want %d", run.exit, c.exit)
			}
			for _, w := range c.want {
				if !strings.Contains(run.output, w) {
					t.Errorf("output lacks %q", w)
				}
			}
			for _, n := range c.never {
				if strings.Contains(run.output, n) {
					t.Errorf("output has %q", n)
				}
			}
			if len(run.calls) != c.calls {
				t.Errorf("claude ran %d times, want %d", len(run.calls), c.calls)
			}
			checkProbeCalls(t, run)
			if len(run.calls) > 6 {
				checkShapeCalls(t, run.calls[len(run.calls)-4:], c.shapeFlags)
			}
			if entries, err := filepath.Glob(filepath.Join(run.home, "*")); err != nil || len(entries) != 0 {
				t.Errorf("the probe wrote to the home folder: %v (%v)", entries, err)
			}
			// The temp repo goes away, unless the raw answers can help.
			wantKept := 0
			if c.exit != 0 && c.calls > 0 {
				wantKept = 1
			}
			if kept, err := filepath.Glob(filepath.Join(run.temp, "prompt-probe.*")); err != nil || len(kept) != wantKept {
				t.Errorf("the temp folder holds %v (%v), want %d entries", kept, err, wantKept)
			}
		})
	}
}

// probePrompt is system-prompt.txt as one line.
func probePrompt(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(repoRoot, "internal", "agent", "system-prompt.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(strings.TrimSuffix(string(text), "\n"), "\n", " ")
}

// checkProbeCalls checks that each claude run was in the temp repo and had
// the probe's flags (those of agent.StreamArgs, without partial messages), that no message was an argument, and that all runs
// after probe 1 (6 runs) had the prompt of the file.
func checkProbeCalls(t *testing.T, run probeRun) {
	t.Helper()
	const probeFlags = "-p --output-format stream-json --verbose --permission-prompts none --permission-mode acceptEdits "
	realTemp, err := filepath.EvalSymlinks(run.temp)
	if err != nil {
		t.Fatal(err)
	}
	prompt := probePrompt(t)
	for i, call := range run.calls {
		dir, args := call[0], strings.Join(call[1:], " ")
		if filepath.Dir(filepath.Dir(dir)) != realTemp || filepath.Base(dir) != "notes-app" {
			t.Errorf("run %d was not in the temp repo but in %s", i+1, dir)
		}
		if !strings.HasPrefix(args, probeFlags) {
			t.Errorf("run %d does not start with the probe's flags: %s", i+1, args)
		}
		if strings.Contains(args, "Reply with the word ready.") || strings.Contains(args, "Reply with one short line.") {
			t.Errorf("run %d has the message as an argument, not on stdin: %s", i+1, args)
		}
		if hasPrompt := strings.Contains(args, "--append-system-prompt "+prompt); hasPrompt != (i >= 6) {
			t.Errorf("run %d has the prompt of system-prompt.txt: %v, want %v", i+1, hasPrompt, i >= 6)
		}
	}
}

// checkShapeCalls checks the 4 runs of probe 3: one conversation, the plain
// prompt, and the flags that the verdict names.
func checkShapeCalls(t *testing.T, calls [][]string, wantFlags string) {
	t.Helper()
	session := func(call []string) string {
		_, after, _ := strings.Cut(strings.Join(call, "\n"), "\n--resume\n")
		id, _, _ := strings.Cut(after, "\n")
		return id
	}
	if id := session(calls[0]); id != "" {
		t.Errorf("question 1 resumed the conversation %s", id)
	}
	if session(calls[1]) == "" || session(calls[1]) != session(calls[2]) || session(calls[2]) != session(calls[3]) {
		t.Errorf("probe 3 used the conversations %q, %q and %q", session(calls[1]), session(calls[2]), session(calls[3]))
	}
	prompt := probePrompt(t)
	for i, call := range calls {
		_, flags, _ := strings.Cut(strings.Join(call, " "), prompt)
		if strings.TrimSpace(flags) != wantFlags {
			t.Errorf("run %d of probe 3 had the flags %q, want %q", i+1, flags, wantFlags)
		}
	}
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
	run := runProbe(t, realRepo, "GIT_DIR="+filepath.Join(realRepo, ".git"), "GIT_WORK_TREE="+realRepo)
	if run.exit != 0 {
		t.Errorf("exit = %d", run.exit)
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
	const configClaude = `{"tools":{"claude":"./my-claude"}}`
	cases := []struct {
		name, config string // no config file when ""
		startIn      string // the folder under home to start in
		env          []string
		exit         int
		want         string
	}{
		{"home path", `{"tools":{"claude":"~/.voice-server/my-claude"}}`, "elsewhere", nil, 0, "/.voice-server/my-claude, from "},
		{"relative to the config", configClaude, "elsewhere", nil, 0, "my-claude, from "},
		{"relative to the start folder", `{"tools":{"claude":"/no/claude"}}`, "elsewhere", []string{"CLAUDE=./start-claude"}, 0, "start-claude, from CLAUDE)"},
		{"relative config", configClaude, ".voice-server", []string{"CONFIG=config.json"}, 0, "my-claude, from "},
		{"no config", "", "elsewhere", nil, 0, "(claude, from PATH, because there is no "},
		{"own config that is missing", configClaude, ".voice-server", []string{"CONFIG=other.json"}, 2, "STOP  there is no "},
		{"missing claude", `{"tools":{"claude":"/no/claude"}}`, "elsewhere", nil, 2, "claude not found: /no/claude"},
		{"broken config", `{"tools":`, "elsewhere", nil, 2, "no tools.claude in "},
		{"no claude in the config", `{"tools":{}}`, "elsewhere", nil, 2, "no tools.claude in "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			dir := filepath.Join(home, ".voice-server")
			for _, link := range []string{filepath.Join(dir, "my-claude"), filepath.Join(home, "elsewhere", "start-claude")} {
				if err := os.Mkdir(filepath.Dir(link), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(testdata("bin", "claude-probe"), link); err != nil {
					t.Fatal(err)
				}
			}
			if c.config != "" {
				if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(c.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			run := runProbe(t, filepath.Join(home, c.startIn), append([]string{"CLAUDE=", "HOME=" + home}, c.env...)...)
			if run.exit != c.exit || !strings.Contains(run.output, c.want) {
				t.Errorf("exit = %d, want %d and %q in the output", run.exit, c.exit, c.want)
			}
		})
	}
}

// A second run soon after the first one must not read what the first one left
// in the cache, or its control turn proves nothing.
func TestPromptProbeRunsTwice(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	for i := 1; i <= 2; i++ {
		if run := runProbe(t, repoRoot, "FAKE_PROBE_STATE="+state); run.exit != 0 {
			t.Errorf("run %d: exit = %d", i, run.exit)
		}
	}
}
