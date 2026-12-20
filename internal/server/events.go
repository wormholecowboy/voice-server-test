package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/speech"
	"github.com/wormholecowboy/voice-server-test/internal/tts"
	"github.com/wormholecowboy/voice-server-test/internal/turnlog"
)

// TurnKeep is how long a finished stream turn's events stay in memory,
// for a phone that reconnects late. Its segment wavs go with them.
const TurnKeep = 10 * time.Minute

// pingEvery keeps an idle event stream open through proxies.
const pingEvery = 15 * time.Second

// writeGrace is how far each event-stream write pushes the write deadline,
// so the server-wide WriteTimeout does not cut a long stream.
const writeGrace = 30 * time.Second

// maxEventID bounds a resume id from the client; a turn has far fewer events.
const maxEventID = 1 << 30

var turnIDPattern = regexp.MustCompile(`^t_[0-9A-Za-z_]+$`)

// segmentName matches a segment wav (<runId>_<seq>.wav) and captures its runId.
var segmentName = regexp.MustCompile(`^(t_[0-9]{8}T[0-9]{6}_[0-9a-f]{4})_[0-9]+\.wav$`)

// registry holds the events of stream turns, by runId.
type registry struct {
	mu    sync.Mutex
	turns map[string]*turnStream
	plain map[string]bool // runIds of plain turns, held by reserve
}

// turnStream is one stream turn's events, kept as JSON so every
// subscriber sends the same bytes.
type turnStream struct {
	id string

	mu    sync.Mutex
	evs   [][]byte
	ended bool
	wake  chan struct{} // closed and replaced on every event
	files []string      // segment wavs, deleted when the turn leaves the registry
	keep  string        // a segment that history still needs (a failed join)
}

func newRegistry() *registry { return &registry{turns: map[string]*turnStream{}} }

// add registers a new turn under a fresh runId.
func (r *registry) add() *turnStream {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := r.freshIDLocked()
	t := &turnStream{id: id, wake: make(chan struct{})}
	r.turns[id] = t
	return t
}

// reserve returns a runId for a plain turn that no running or recent turn
// uses, so two turns in the same second never share audio files (code
// review of the integration tests, C3). Stream turns stay in the registry
// for 10 minutes; a plain turn's id is held until release.
func (r *registry) reserve() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := r.freshIDLocked()
	if r.plain == nil {
		r.plain = map[string]bool{}
	}
	r.plain[id] = true
	return id
}

// release frees a runId taken by reserve.
func (r *registry) release(id string) {
	r.mu.Lock()
	delete(r.plain, id)
	r.mu.Unlock()
}

func (r *registry) freshIDLocked() string {
	for {
		id := turnlog.NewTurnID()
		if _, taken := r.turns[id]; !taken && !r.plain[id] {
			return id
		}
	}
}

func (r *registry) get(id string) *turnStream {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.turns[id]
}

// remove drops a turn and deletes its segment wavs.
func (r *registry) remove(id string) {
	r.mu.Lock()
	t := r.turns[id]
	delete(r.turns, id)
	r.mu.Unlock()
	if t == nil {
		return
	}
	t.mu.Lock()
	files, keep := t.files, t.keep
	t.mu.Unlock()
	for _, f := range files {
		if f != keep {
			if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
				log.Printf("server: remove segment: %v", err)
			}
		}
	}
}

// publish appends an event and wakes subscribers without waiting on them.
// It sets the timestamp if the event has none. Nothing is added after
// RUN_FINISHED or RUN_ERROR.
func (t *turnStream) publish(ev agui.Event) {
	if ev.Timestamp == 0 {
		ev.Timestamp = agui.Now()
	}
	b, err := json.Marshal(ev)
	if err != nil {
		log.Printf("server: %s: event: %v", t.id, err)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return
	}
	t.evs = append(t.evs, b)
	t.ended = ev.Type == agui.RunFinished || ev.Type == agui.RunError
	close(t.wake)
	t.wake = make(chan struct{})
}

// since returns the events from id n on, whether the turn has ended, and
// a channel closed by the next event.
func (t *turnStream) since(n int) ([][]byte, bool, <-chan struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var evs [][]byte
	if n < len(t.evs) {
		evs = t.evs[n:]
	}
	return evs, t.ended, t.wake
}

func (t *turnStream) addFile(path string) {
	t.mu.Lock()
	t.files = append(t.files, path)
	t.mu.Unlock()
}

func (t *turnStream) keepFile(path string) {
	t.mu.Lock()
	t.keep = path
	t.mu.Unlock()
}

// handleEvents streams a turn's events as Server-Sent Events: "id: <n>"
// and "data: <event JSON>" per event, starting after the id in
// Last-Event-ID or ?after= (the larger), ending after the last event.
// Once the events already buffered are written, and the turn is still
// running, it writes one voice.caughtUp event with no id, so the app
// knows the replay after a reconnect is over (P16). A connect whose
// backlog ends the turn gets none: RUN_FINISHED or RUN_ERROR stays last.
// No CORS header is ever set, so other sites cannot read the stream.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t := (*turnStream)(nil)
	if turnIDPattern.MatchString(id) {
		t = s.reg.get(id)
	}
	if t == nil {
		writeErr(w, http.StatusNotFound, "unknown or expired turn", "")
		return
	}
	after := -1
	for _, v := range []string{r.Header.Get("Last-Event-ID"), r.URL.Query().Get("after")} {
		// Bounded, so after+1 cannot overflow into a negative slice index.
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > after && n < maxEventID {
			after = n
		}
	}
	next := after + 1
	if evs, ended, _ := t.since(next); ended && len(evs) == 0 {
		w.WriteHeader(http.StatusNoContent) // a browser stops reconnecting on 204
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	write := func(s string) error {
		rc.SetWriteDeadline(time.Now().Add(writeGrace)) // not supported by every writer; fine
		if _, err := io.WriteString(w, s); err != nil {
			return err
		}
		return rc.Flush()
	}
	if write("retry: 2000\n\n") != nil {
		return
	}
	ping := time.NewTicker(s.ping)
	defer ping.Stop()
	caughtUp := false
	for {
		evs, ended, wake := t.since(next)
		for _, b := range evs {
			if write(fmt.Sprintf("id: %d\ndata: %s\n\n", next, b)) != nil {
				return
			}
			next++
		}
		if ended {
			return
		}
		if !caughtUp {
			// The backlog is out (code review C2 b). No id: line, so the
			// browser's Last-Event-ID stays the last real event's.
			caughtUp = true
			if write("data: "+caughtUpEvent(next-1)+"\n\n") != nil {
				return
			}
		}
		select {
		case <-wake:
		case <-ping.C:
			if write(": ping\n\n") != nil {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}

// caughtUpEvent is the CUSTOM voice.caughtUp event sent once per connect,
// after the events that were already in the turn's buffer. lastID is the
// id of the last event written so far on any connection (-1 for none). It
// is not stored in the turn or the log, so it never takes an event id.
func caughtUpEvent(lastID int) string {
	ev := agui.NewCustom(agui.CaughtUp, agui.CaughtUpValue{LastID: lastID})
	ev.Timestamp = agui.Now()
	b, _ := json.Marshal(ev)
	return string(b)
}

// ttsQueue speaks a stream turn's sentences in order (review P19 b): the
// first sentence is a clip of its own; after that, each time Kokoro is
// free, every sentence already complete goes into one clip. No sentence
// waits for one that has not arrived. A long first sentence is cut at a
// clause break (perf plan Task 11): its first part is seq 0, so the first
// sound comes sooner, and the rest is seq 1 on its own (J2), so it is
// ready when seq 0 ends; batching starts after it.
type ttsQueue struct {
	s     *Server
	ctx   context.Context
	runID string
	start time.Time
	emit  func(agui.Event)
	turn  *turnStream

	mu      sync.Mutex
	pending []string
	alone   bool // the next clip takes one sentence only (the rest of a cut first sentence)
	closed  bool
	stopped bool // a segment failed; the rest of the turn is not spoken
	wake    chan struct{}
	done    chan struct{}

	// Written by the worker; read after done is closed.
	seq           int
	files         []string
	texts         []string
	ttsMS         int64
	firstAudio    int64
	firstAudioTTS int64 // Kokoro's own time for seq 0
	err           error
}

func (s *Server) newTTSQueue(ctx context.Context, runID string, start time.Time, emit func(agui.Event), turn *turnStream) *ttsQueue {
	q := &ttsQueue{s: s, ctx: ctx, runID: runID, start: start, emit: emit, turn: turn,
		wake: make(chan struct{}, 1), done: make(chan struct{})}
	go q.work()
	return q
}

// add queues a sentence. It never blocks.
func (q *ttsQueue) add(sentence string) {
	q.mu.Lock()
	if !q.closed && !q.stopped {
		q.pending = append(q.pending, sentence)
	}
	q.mu.Unlock()
	q.poke()
}

func (q *ttsQueue) poke() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// drop forgets the sentences not yet started and takes no more, for a
// turn that failed: its clips would never play, and Kokoro is shared.
func (q *ttsQueue) drop() {
	q.mu.Lock()
	q.stopped, q.pending = true, nil
	q.mu.Unlock()
}

// finish waits until every queued sentence has been spoken.
func (q *ttsQueue) finish() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.poke()
	<-q.done
}

func (q *ttsQueue) work() {
	defer close(q.done)
	for {
		q.mu.Lock()
		var batch []string
		if len(q.pending) > 0 && !q.stopped {
			switch {
			case q.seq == 0:
				batch, q.pending = q.pending[:1], q.pending[1:]
				q.alone = false // defensive: never carry alone into a new seq 0
				if head, rest, ok := speech.CutFirst(batch[0]); ok && tts.SpeechText(head) != "" {
					batch = []string{head}
					q.pending = append([]string{rest}, q.pending...)
					q.alone = true
				}
			case q.alone:
				batch, q.pending = q.pending[:1], q.pending[1:]
				q.alone = false
			default:
				batch, q.pending = q.pending, nil
			}
		}
		closed := q.closed
		q.mu.Unlock()
		if batch == nil {
			if closed {
				return
			}
			<-q.wake
			continue
		}
		q.speak(strings.Join(batch, " "))
	}
}

func (q *ttsQueue) speak(text string) {
	speech := tts.SpeechText(text)
	if speech == "" {
		return
	}
	if q.seq == 0 {
		q.emit(agui.Event{Type: agui.StepStarted, StepName: "tts"})
	}
	seq := q.seq
	q.seq++
	name := fmt.Sprintf("%s_%d.wav", q.runID, seq)
	path := filepath.Join(q.s.cfg.DataDir, "audio", name)
	if q.turn != nil {
		q.turn.addFile(path)
	}
	t := time.Now()
	var work time.Duration
	var err error
	if ts, ok := q.s.tts.(TimedSpeaker); ok {
		_, work, err = ts.SpeakTimed(q.ctx, speech, path)
	} else {
		_, err = q.s.tts.Speak(q.ctx, speech, path)
		work = time.Since(t)
	}
	q.ttsMS += agui.MS(time.Since(t))
	if err != nil {
		log.Printf("server: %s: segment %d: %v", q.runID, seq, err)
		q.err = err
		q.mu.Lock()
		q.stopped, q.pending = true, nil
		q.mu.Unlock()
		return
	}
	if len(q.files) == 0 {
		q.firstAudio = agui.MS(time.Since(q.start))
		q.firstAudioTTS = agui.MS(work)
	}
	q.files = append(q.files, path)
	q.texts = append(q.texts, text)
	q.emit(agui.NewCustom(agui.Audio, agui.AudioValue{Seq: seq, URL: "/audio/" + name, Text: text}))
}

// cleanSegments deletes segment wavs left by a server that stopped before
// its turns left the registry, when the joined wav exists. At startup no
// turn is running, so none of them is in use.
func cleanSegments(dir string) {
	files, _ := filepath.Glob(filepath.Join(dir, "t_*_*.wav"))
	for _, f := range files {
		m := segmentName.FindStringSubmatch(filepath.Base(f))
		if m == nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, m[1]+".wav")); err == nil {
			os.Remove(f)
		}
	}
}
