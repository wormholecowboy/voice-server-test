// Package turnlog keeps one JSONL file per repo, one AG-UI event per line.
// The log is the only store: the session id for --resume comes from it.
package turnlog

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
)

// mu serializes appends across all repos in this process.
var mu sync.Mutex

// maxLine is the longest log line Read accepts (a long reply plus metadata).
const maxLine = 4 << 20

// Path returns the log file for a repo. The repo id is validated by config,
// so it cannot leave the logs folder.
func Path(dataDir, repo string) string {
	return filepath.Join(dataDir, "logs", repo+".jsonl")
}

// Append writes one event as one line.
func Append(dataDir, repo string, ev agui.Event) error {
	if ev.Timestamp == 0 {
		ev.Timestamp = agui.Now()
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("turnlog: %w", err)
	}
	b = append(b, '\n')
	mu.Lock()
	defer mu.Unlock()
	p := Path(dataDir, repo)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("turnlog: %w", err)
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("turnlog: %w", err)
	}
	// A crash or a full disk in the middle of a write can leave the file
	// without its last newline. Start on a new line, or this event would be
	// glued to the partial one and skipped with it by read.
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, fi.Size()-1); err == nil && last[0] != '\n' {
			b = append([]byte{'\n'}, b...)
		}
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return fmt.Errorf("turnlog: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("turnlog: %w", err)
	}
	return nil
}

// ResetSession appends a voice.sessionReset event, so the next turn
// starts a new Claude conversation.
func ResetSession(dataDir, repo string) error {
	return Append(dataDir, repo, agui.NewSessionReset(repo))
}

// read returns every event in the file that parses, oldest first.
// A missing file is an empty log.
func read(dataDir, repo string) ([]agui.Event, error) {
	data, err := os.ReadFile(Path(dataDir, repo))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("turnlog: %w", err)
	}
	var evs []agui.Event
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), maxLine)
	n := 0
	for sc.Scan() {
		n++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev agui.Event
		if err := json.Unmarshal(line, &ev); err != nil || ev.Type == "" {
			log.Printf("turnlog: %s line %d skipped: not an event", repo, n)
			continue
		}
		evs = append(evs, ev)
	}
	if err := sc.Err(); err != nil {
		return evs, fmt.Errorf("turnlog: %s line %d: %w", repo, n+1, err)
	}
	return evs, nil
}

// LastSession returns the Claude session id of the newest RUN_FINISHED
// line, or "" when there is none or a voice.sessionReset line comes after it.
func LastSession(dataDir, repo string) (string, error) {
	evs, err := read(dataDir, repo)
	for i := len(evs) - 1; i >= 0; i-- {
		ev := evs[i]
		if ev.ResetThread() == repo {
			return "", err
		}
		if ev.Type == agui.RunFinished && ev.Result != nil && ev.Result.SessionID != "" {
			return ev.Result.SessionID, err
		}
	}
	return "", err
}

// Recent returns up to n history lines, newest first: RUN_FINISHED,
// RUN_ERROR and this repo's voice.sessionReset lines (the app shows a
// "New conversation" divider for each).
func Recent(dataDir, repo string, n int) ([]agui.Event, error) {
	return newest(dataDir, repo, n, func(ev agui.Event) bool {
		return ev.Type == agui.RunFinished || ev.Type == agui.RunError || ev.ResetThread() == repo
	})
}

// Screens returns up to n lines that the main tab shows as a screen (see
// IsScreen), newest first.
func Screens(dataDir, repo string, n int) ([]agui.Event, error) {
	return newest(dataDir, repo, n, IsScreen)
}

// IsScreen reports whether the main tab shows ev as a screen: a turn that ran
// Claude, or one that failed, but not a follow-up. A finished turn from before
// screens existed counts too; the app shows its text.
func IsScreen(ev agui.Event) bool {
	switch ev.Type {
	case agui.RunFinished:
		return ev.Result != nil && !ev.Result.FollowUp && !ev.NoSpeech()
	case agui.RunError:
		return ev.Metadata == nil || !ev.Metadata.FollowUp
	}
	return false
}

// newest returns up to n log lines that match, newest first.
func newest(dataDir, repo string, n int, match func(agui.Event) bool) ([]agui.Event, error) {
	evs, err := read(dataDir, repo)
	out := []agui.Event{}
	for i := len(evs) - 1; i >= 0 && len(out) < n; i-- {
		if match(evs[i]) {
			out = append(out, evs[i])
		}
	}
	return out, err
}

// NewTurnID returns "t_" + UTC time + "_" + 4 random hex characters.
func NewTurnID() string {
	var b [2]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail on supported systems
	}
	return "t_" + time.Now().UTC().Format("20060102T150405") + "_" + hex.EncodeToString(b[:])
}
