package run

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSuccessReturnsStdout(t *testing.T) {
	p := script(t, `echo "hello $1"`)
	out, err := Cmd(context.Background(), Opts{Path: p, Args: []string{"world"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "hello world" {
		t.Errorf("out = %q", out)
	}
}

func TestArgsNotShellExpanded(t *testing.T) {
	p := script(t, `printf '%s' "$1"`)
	arg := "$(echo pwned); `id`"
	out, err := Cmd(context.Background(), Opts{Path: p, Args: []string{arg}})
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != arg {
		t.Errorf("out = %q", out)
	}
}

func TestDirAndStdin(t *testing.T) {
	dir := t.TempDir()
	p := script(t, `pwd; cat`)
	out, err := Cmd(context.Background(), Opts{Path: p, Dir: dir, Stdin: strings.NewReader("in")})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(dir)
	if !strings.Contains(string(out), want) || !strings.HasSuffix(string(out), "in") {
		t.Errorf("out = %q", out)
	}
}

func TestNonZeroExitCarriesStderr(t *testing.T) {
	p := script(t, `echo "model not found" >&2; exit 3`)
	_, err := Cmd(context.Background(), Opts{Path: p})
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v", err)
	}
	if e.ExitCode != 3 || !strings.Contains(err.Error(), "model not found") || !strings.Contains(err.Error(), "tool exited 3") {
		t.Errorf("err = %v", err)
	}
}

func TestStderrTrimmedToTail(t *testing.T) {
	p := script(t, `i=0; while [ $i -lt 400 ]; do echo "line $i" >&2; i=$((i+1)); done; echo LAST >&2; exit 1`)
	_, err := Cmd(context.Background(), Opts{Path: p})
	if len(err.Error()) > stderrTail+100 || !strings.Contains(err.Error(), "LAST") {
		t.Errorf("len %d, err ends %q", len(err.Error()), err.Error()[len(err.Error())-20:])
	}
}

func TestTimeout(t *testing.T) {
	p := script(t, `sleep 10`)
	start := time.Now()
	_, err := Cmd(context.Background(), Opts{Path: p, Timeout: 200 * time.Millisecond, WaitDelay: 200 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "timed out after 200ms") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("took %s", time.Since(start))
	}
}

func TestSIGINTThenWaitDelay(t *testing.T) {
	// The fake traps SIGINT and needs 1 s to finish, like Claude ending its turn.
	marker := filepath.Join(t.TempDir(), "finished")
	p := script(t, `trap 'sleep 1; touch "`+marker+`"; exit 130' INT
sleep 30 >/dev/null 2>&1 &
wait`)
	_, err := Cmd(context.Background(), Opts{Path: p, Timeout: 200 * time.Millisecond, WaitDelay: 5 * time.Second})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Error("tool was killed before it finished its SIGINT handler")
	}
}

func TestMissingTool(t *testing.T) {
	_, err := Cmd(context.Background(), Opts{Path: "/nonexistent/tool"})
	if err == nil || !strings.Contains(err.Error(), "tool failed") {
		t.Errorf("err = %v", err)
	}
}
