// Package tts runs and talks to the Kokoro sidecar (tts/kokoro_server.py).
package tts

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/stage"
)

// Defaults for the sidecar.
const (
	DefaultReadyTimeout   = 60 * time.Second
	DefaultRequestTimeout = 60 * time.Second
	stderrKeep            = 2048
)

// Config describes how to start the sidecar.
type Config struct {
	UV      string // uv path (tests point this at a fake sidecar)
	WorkDir string // this repo's checkout; tts/ must be inside it
	Model   string
	Voices  string
	Voice   string
	Speed   float64

	ReadyTimeout   time.Duration // 0 = DefaultReadyTimeout
	RequestTimeout time.Duration // 0 = DefaultRequestTimeout
}

// Sidecar is a long-running Kokoro process. Speak is safe to call from
// many goroutines; requests are sent one at a time.
type Sidecar struct {
	cfg Config

	mu     sync.Mutex
	proc   *process
	nextID int
	closed bool
}

type process struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  chan []byte // stdout lines; closed when stdout ends
	stderr *tailWriter
	done   chan struct{} // closed when the process has exited
}

type request struct {
	ID    string  `json:"id"`
	Text  string  `json:"text"`
	Voice string  `json:"voice"`
	Speed float64 `json:"speed"`
	Out   string  `json:"out"`
}

type response struct {
	ID      string  `json:"id"`
	Ready   bool    `json:"ready"`
	OK      bool    `json:"ok"`
	Seconds float64 `json:"seconds"`
	Error   string  `json:"error"`
}

// errCrashed marks a failure that a restart may fix.
var errCrashed = errors.New("sidecar stopped")

// New returns a sidecar that is not started yet.
func New(cfg Config) *Sidecar {
	if cfg.ReadyTimeout == 0 {
		cfg.ReadyTimeout = DefaultReadyTimeout
	}
	if cfg.RequestTimeout == 0 {
		cfg.RequestTimeout = DefaultRequestTimeout
	}
	return &Sidecar{cfg: cfg}
}

// Args returns the uv arguments that start the sidecar.
func (c Config) Args() []string {
	return []string{"run", "--project", "tts", "python", "tts/kokoro_server.py",
		"--model", c.Model, "--voices", c.Voices}
}

// Start launches the sidecar and waits for it to be ready.
func (s *Sidecar) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("tts: sidecar closed")
	}
	if s.proc != nil {
		return nil
	}
	p, err := s.start(ctx)
	if err != nil {
		return stage.Wrap(stage.TTS, err)
	}
	s.proc = p
	return nil
}

func (s *Sidecar) start(ctx context.Context) (*process, error) {
	cmd := exec.Command(s.cfg.UV, s.cfg.Args()...)
	cmd.Dir = s.cfg.WorkDir
	// uv runs python as a child process. A process group lets kill reach
	// both, and WaitDelay stops a stray child holding stderr open forever.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	p := &process{cmd: cmd, stdin: stdin, lines: make(chan []byte, 16),
		stderr: &tailWriter{max: stderrKeep}, done: make(chan struct{})}
	cmd.Stderr = p.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start sidecar: %w", err)
	}
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			p.lines <- append([]byte(nil), sc.Bytes()...)
		}
		close(p.lines)
	}()
	go func() {
		cmd.Wait()
		close(p.done)
	}()

	timer := time.NewTimer(s.cfg.ReadyTimeout)
	defer timer.Stop()
	for {
		select {
		case line, ok := <-p.lines:
			if !ok {
				p.kill()
				return nil, fmt.Errorf("sidecar exited before ready%s", p.stderr.suffix())
			}
			var r response
			if json.Unmarshal(line, &r) == nil && r.Ready {
				return p, nil
			}
			log.Printf("tts: sidecar said before ready: %s", line)
		case <-timer.C:
			p.kill()
			return nil, fmt.Errorf("sidecar not ready after %s (run `uv sync --project tts` first)%s",
				s.cfg.ReadyTimeout, p.stderr.suffix())
		case <-ctx.Done():
			p.kill()
			return nil, ctx.Err()
		}
	}
}

// Speak turns text into a wav at outPath and returns its length in seconds.
// If the sidecar has died it is restarted once and the request retried.
func (s *Sidecar) Speak(ctx context.Context, text, outPath string) (float64, error) {
	secs, _, err := s.SpeakTimed(ctx, text, outPath)
	return secs, err
}

// SpeakTimed is Speak that also returns how long the work took once this
// request held the sidecar, so a wait behind another turn's clip is not
// counted. A restart after a crash is counted.
func (s *Sidecar) SpeakTimed(ctx context.Context, text, outPath string) (float64, time.Duration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := time.Now()
	secs, err := s.speakOnce(ctx, text, outPath)
	return secs, time.Since(t), err
}

// speakOnce is Speak's body; s.mu is held.
func (s *Sidecar) speakOnce(ctx context.Context, text, outPath string) (float64, error) {
	secs, err := s.speak(ctx, text, outPath)
	if errors.Is(err, errCrashed) && ctx.Err() == nil && !s.closed {
		log.Printf("tts: %v; restarting sidecar", err)
		secs, err = s.speak(ctx, text, outPath)
	}
	return secs, stage.Wrap(stage.TTS, err)
}

func (s *Sidecar) speak(ctx context.Context, text, outPath string) (float64, error) {
	if s.closed {
		return 0, errors.New("sidecar closed")
	}
	if s.proc == nil {
		p, err := s.start(ctx)
		if err != nil {
			return 0, err
		}
		s.proc = p
	}
	p := s.proc
	s.nextID++
	req := request{ID: strconv.Itoa(s.nextID), Text: text, Voice: s.cfg.Voice, Speed: s.cfg.Speed, Out: outPath}
	b, _ := json.Marshal(req)
	if _, err := p.stdin.Write(append(b, '\n')); err != nil {
		s.drop()
		return 0, fmt.Errorf("%w: write: %v%s", errCrashed, err, p.stderr.suffix())
	}
	timer := time.NewTimer(s.cfg.RequestTimeout)
	defer timer.Stop()
	for {
		select {
		case line, ok := <-p.lines:
			if !ok {
				s.drop()
				return 0, fmt.Errorf("%w%s", errCrashed, p.stderr.suffix())
			}
			var r response
			if err := json.Unmarshal(line, &r); err != nil || r.ID != req.ID {
				continue // a stray line or a late answer to an earlier request
			}
			if !r.OK {
				return 0, fmt.Errorf("kokoro: %s", r.Error)
			}
			return r.Seconds, nil
		case <-timer.C:
			// The process may be stuck; start fresh next time.
			s.drop()
			return 0, fmt.Errorf("sidecar gave no answer in %s", s.cfg.RequestTimeout)
		case <-ctx.Done():
			s.drop()
			return 0, ctx.Err()
		}
	}
}

// drop kills the current process so the next request starts a new one.
func (s *Sidecar) drop() {
	if s.proc != nil {
		s.proc.kill()
		s.proc = nil
	}
}

// Close stops the sidecar.
func (s *Sidecar) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.proc == nil {
		return nil
	}
	p := s.proc
	s.proc = nil
	p.stdin.Close() // the sidecar exits when stdin ends
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		p.kill()
	}
	return nil
}

func (p *process) kill() {
	p.stdin.Close()
	if p.cmd.Process != nil {
		syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	}
	<-p.done
}

// tailWriter keeps the last max bytes written and copies lines to the log.
type tailWriter struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (w *tailWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	os.Stderr.Write(b)
	w.buf = append(w.buf, b...)
	if len(w.buf) > w.max {
		w.buf = w.buf[len(w.buf)-w.max:]
	}
	return len(b), nil
}

func (w *tailWriter) suffix() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s := strings.TrimSpace(string(w.buf)); s != "" {
		return ": " + s
	}
	return ""
}
