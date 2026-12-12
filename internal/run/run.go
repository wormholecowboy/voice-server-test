// Package run runs external tools with a timeout and useful errors.
package run

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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
	return outBuf.Bytes(), errBuf.Bytes(), runError(ctx, o, err, errBuf.String(), outBuf.Bytes())
}

// MaxLine is the longest stdout line Stream hands over. A Read of a large
// file comes back from claude as one line, so this is far above 1 MB.
var MaxLine = 16 << 20

// Stream runs a tool like CmdOutput (SIGINT on cancel or timeout, then
// WaitDelay, *Error on failure) but hands each stdout line to onLine as it
// arrives, without its line ending. The slice is only valid during the
// call. onLine must not block: the tool stalls when its stdout pipe fills.
// A line longer than MaxLine is skipped with a log line.
func Stream(ctx context.Context, o Opts, onLine func([]byte)) error {
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, o.Path, o.Args...)
	cmd.Dir = o.Dir
	cmd.Stdin = o.Stdin
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = o.WaitDelay
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = DefaultWaitDelay
	}
	// An io.Pipe, not StdoutPipe: exec then copies stdout itself and honours
	// WaitDelay even if a child process keeps the pipe open.
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	errBuf := &tailBuffer{max: 64 << 10}
	cmd.Stderr = errBuf

	if err := cmd.Start(); err != nil {
		pw.Close()
		return runError(ctx, o, err, "", nil)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		readLines(pr, filepath.Base(o.Path), onLine)
	}()
	err := cmd.Wait()
	pw.Close()
	<-done
	if err == nil {
		return nil
	}
	return runError(ctx, o, err, errBuf.String(), nil)
}

// readLines reads r to the end and hands over each line.
func readLines(r io.Reader, tool string, onLine func([]byte)) {
	br := bufio.NewReaderSize(r, 64<<10)
	var line []byte
	skipping := false
	for {
		chunk, err := br.ReadSlice('\n')
		if !skipping {
			if len(line)+len(chunk) > MaxLine+1 { // +1 for the newline
				skipping = true
				line = line[:0]
				log.Printf("run: %s: skipped a stdout line over %d bytes", tool, MaxLine)
			} else {
				line = append(line, chunk...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if !skipping {
			if l := bytes.TrimRight(line, "\r\n"); len(l) > 0 {
				onLine(l)
			}
		}
		line, skipping = line[:0], false
		if cap(line) > 1<<20 {
			line = nil // do not keep a huge buffer after one big line
		}
		if err != nil {
			if err != io.EOF {
				// Keep draining so the tool never blocks on a full pipe.
				io.Copy(io.Discard, r)
			}
			return
		}
	}
}

func runError(ctx context.Context, o Opts, err error, stderr string, stdout []byte) error {
	e := &Error{
		Tool:     filepath.Base(o.Path),
		ExitCode: -1,
		Stderr:   tail(stderr, stderrTail),
		Stdout:   stdout,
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
	return e
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - t.max; over > 0 {
		t.b = append(t.b[:0], t.b[over:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
