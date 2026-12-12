// Package run runs external tools with a timeout and useful errors.
package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DefaultWaitDelay is how long a tool gets after SIGINT before it is killed.
const DefaultWaitDelay = 2 * time.Second

// stderrTail is how much of stderr an error carries.
const stderrTail = 2048

// Opts describes one tool run.
type Opts struct {
	Path    string   // program path, or a bare name looked up on PATH
	Args    []string // arguments; never passed through a shell
	Dir     string   // working directory ("" = current)
	Stdin   io.Reader
	Timeout time.Duration // 0 = no timeout beyond ctx
	// WaitDelay is the time between SIGINT and SIGKILL (0 = DefaultWaitDelay).
	WaitDelay time.Duration
}

// Error is returned when a tool fails. It names the tool and carries
// the end of its stderr so the failure says what broke.
type Error struct {
	Tool     string
	ExitCode int // -1 when the tool did not exit normally
	Stderr   string
	Stdout   []byte
	TimedOut bool
	Timeout  time.Duration
	Err      error
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.Tool)
	switch {
	case e.TimedOut && e.Timeout > 0:
		fmt.Fprintf(&b, " timed out after %s", e.Timeout)
	case e.TimedOut:
		b.WriteString(" timed out")
	case e.ExitCode >= 0:
		fmt.Fprintf(&b, " exited %d", e.ExitCode)
	default:
		fmt.Fprintf(&b, " failed: %v", e.Err)
	}
	if s := strings.TrimSpace(e.Stderr); s != "" {
		b.WriteString(": ")
		b.WriteString(s)
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Err }

// Cmd runs a tool and returns its stdout. On failure it returns *Error.
func Cmd(ctx context.Context, o Opts) ([]byte, error) {
	out, _, err := CmdOutput(ctx, o)
	return out, err
}

// CmdOutput is Cmd that also returns the whole of stderr, for tools such
// as ffmpeg volumedetect that report on stderr when they succeed.
func CmdOutput(ctx context.Context, o Opts) (stdout, stderr []byte, err error) {
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, o.Path, o.Args...)
	cmd.Dir = o.Dir
	cmd.Stdin = o.Stdin
	// SIGINT first: Claude Code ends its turn cleanly on SIGINT, not on SIGTERM.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = o.WaitDelay
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = DefaultWaitDelay
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	err = cmd.Run()
	if err == nil {
		return outBuf.Bytes(), errBuf.Bytes(), nil
	}
	e := &Error{
		Tool:     filepath.Base(o.Path),
		ExitCode: -1,
		Stderr:   tail(errBuf.String(), stderrTail),
		Stdout:   outBuf.Bytes(),
		Timeout:  o.Timeout,
		Err:      err,
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		e.TimedOut = true
	} else if ee := (*exec.ExitError)(nil); errors.As(err, &ee) && ee.Exited() {
		e.ExitCode = ee.ExitCode()
	}
	if ctx.Err() != nil && !e.TimedOut {
		e.Err = fmt.Errorf("%w (%v)", ctx.Err(), err)
	}
	return outBuf.Bytes(), errBuf.Bytes(), e
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
