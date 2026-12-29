package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/audio"
	"github.com/wormholecowboy/voice-server-test/internal/config"
	"github.com/wormholecowboy/voice-server-test/internal/tts"
	"github.com/wormholecowboy/voice-server-test/internal/turnlog"
)

func streamFile(name string) string {
	p, _ := filepath.Abs(filepath.Join("../../testdata", name))
	return p
}

// streamEnv is newEnv with the fake claude streaming testdata/<file>.
func streamEnv(t *testing.T, speaker Speaker, file string) *env {
	t.Helper()
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", streamFile(file))
	t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0.01")
	return newEnv(t, speaker)
}

func postStream(t *testing.T, e *env, fields map[string]string, audio []byte, hdr map[string]string) (int, map[string]any) {
	t.Helper()
	body, ct := form(t, fields, audio)
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/turn?stream=1", body)
	req.Header.Set("Content-Type", ct)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

type frame struct {
	id   int
	data string
	ev   agui.Event
}

// readSSE reads an event stream to its end, without the voice.caughtUp
// event, which it checks is sent at most once and with no id. raw holds
// every line, pings included.
func readSSE(t *testing.T, url string, hdr map[string]string) (int, []frame, string) {
	t.Helper()
	code, all, raw := readSSEAll(t, url, hdr)
	var frames []frame
	caught := 0
	for _, f := range all {
		if isCaughtUp(f) {
			caught++
			if f.id != -1 {
				t.Errorf("voice.caughtUp with id %d", f.id)
			}
			continue
		}
		frames = append(frames, f)
	}
	if caught > 1 {
		t.Errorf("%d voice.caughtUp events", caught)
	}
	return code, frames, raw
}

func isCaughtUp(f frame) bool { return f.ev.Type == agui.Custom && f.ev.Name == agui.CaughtUp }

// readSSEAll is readSSE with every event, voice.caughtUp included.
func readSSEAll(t *testing.T, url string, hdr map[string]string) (int, []frame, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	c := &http.Client{Timeout: 30 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return resp.StatusCode, nil, ""
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-cache" ||
		resp.Header.Get("X-Accel-Buffering") != "no" || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("headers %v", resp.Header)
	}
	var frames []frame
	var raw strings.Builder
	cur := frame{id: -1}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		l := sc.Text()
		raw.WriteString(l + "\n")
		switch {
		case strings.HasPrefix(l, "id: "):
			cur.id, _ = strconv.Atoi(strings.TrimPrefix(l, "id: "))
		case strings.HasPrefix(l, "data: "):
			cur.data = strings.TrimPrefix(l, "data: ")
		case l == "" && cur.data != "":
			if err := json.Unmarshal([]byte(cur.data), &cur.ev); err != nil {
				t.Errorf("bad event %q: %v", cur.data, err)
			}
			frames = append(frames, cur)
			cur = frame{id: -1}
		}
	}
	return resp.StatusCode, frames, raw.String()
}

func eventsURL(e *env, runID string) string { return e.srv.URL + "/api/turns/" + runID + "/events" }

func types(frames []frame) []string {
	var out []string
	for _, f := range frames {
		out = append(out, f.ev.Type)
	}
	return out
}

func indexOf(frames []frame, typ, name string) int {
	for i, f := range frames {
		if f.ev.Type == typ && (name == "" || f.ev.Name == name || f.ev.StepName == name) {
			return i
		}
	}
	return -1
}

// waitLogged waits until the repo's log has n turn lines.
func waitLogged(t *testing.T, e *env, repo string, n int) []agui.Event {
	t.Helper()
	for i := 0; i < 200; i++ {
		evs, _ := turnlog.Recent(e.cfg.DataDir, repo, 50)
		if len(evs) >= n {
			return evs
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("log did not reach %d lines", n)
	return nil
}

// noSnakeKeys reports a JSON key with an underscore anywhere in v.
func noSnakeKeys(t *testing.T, data string) {
	t.Helper()
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, vv := range x {
				if strings.Contains(k, "_") {
					t.Errorf("snake_case key %q in %s", k, data)
				}
				walk(vv)
			}
		case []any:
			for _, vv := range x {
				walk(vv)
			}
		}
	}
	var v any
	json.Unmarshal([]byte(data), &v)
	walk(v)
}

func TestStreamTurnEvents(t *testing.T) {
	e := streamEnv(t, nil, "claude-stream-tool.jsonl")
	code, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "where does it listen?", "clientId": "c-1"}, nil, nil)
	runID, _ := m["runId"].(string)
	if code != http.StatusAccepted || !strings.HasPrefix(runID, "t_") || len(m) != 1 {
		t.Fatalf("code %d %v", code, m)
	}
	code, frames, raw := readSSE(t, eventsURL(e, runID), nil)
	if code != 200 || len(frames) < 10 {
		t.Fatalf("code %d, %d frames", code, len(frames))
	}
	// Connected while the turn ran, so the backlog was followed by one
	// voice.caughtUp (readSSE checks it has no id and leaves it out).
	if strings.Count(raw, agui.CaughtUp) != 1 {
		t.Errorf("want one voice.caughtUp in %q", raw)
	}
	for i, f := range frames {
		if f.id != i {
			t.Errorf("frame %d has id %d", i, f.id)
		}
		if f.ev.Type == "" || f.ev.Timestamp == 0 {
			t.Errorf("frame %d lacks type or timestamp: %s", i, f.data)
		}
		noSnakeKeys(t, f.data)
	}
	ty := types(frames)
	if ty[0] != agui.RunStarted || frames[0].ev.ThreadID != "ernie" || frames[0].ev.RunID != runID || ty[len(ty)-1] != agui.RunFinished {
		t.Fatalf("types %v", ty)
	}
	// Transcript, claude step, text and tools, RUN_FINISHED, in that order.
	order := []int{
		indexOf(frames, agui.Custom, agui.Transcript),
		indexOf(frames, agui.StepStarted, "claude"),
		indexOf(frames, agui.TextMessageStart, ""),
		indexOf(frames, agui.ToolCallStart, ""),
		indexOf(frames, agui.ToolCallResult, ""),
		indexOf(frames, agui.StepFinished, "claude"),
		len(frames) - 1,
	}
	for i := 1; i < len(order); i++ {
		if order[i-1] < 0 || order[i] <= order[i-1] {
			t.Errorf("order %v in %v", order, ty)
			break
		}
	}
	// Clips sit inside the tts step, which ends before RUN_FINISHED.
	if audioAt, ttsEnd := indexOf(frames, agui.Custom, agui.Audio), indexOf(frames, agui.StepFinished, "tts"); audioAt < 0 || ttsEnd < audioAt || ttsEnd != len(frames)-2 {
		t.Errorf("voice.audio at %d, tts step ends at %d: %v", audioAt, ttsEnd, ty)
	}
	var segs []agui.AudioValue
	for _, f := range frames {
		if f.ev.Type == agui.Custom && f.ev.Name == agui.Audio {
			var v agui.AudioValue
			json.Unmarshal(f.ev.Value, &v)
			if v.Seq != len(segs) || v.URL != "/audio/"+runID+"_"+strconv.Itoa(v.Seq)+".wav" || v.Text == "" {
				t.Errorf("segment %+v", v)
			}
			segs = append(segs, v)
		}
	}
	last := frames[len(frames)-1].ev
	r := last.Result
	if r == nil || r.Audio != runID+".wav" || r.Segments != len(segs) || r.ClientID != "c-1" || r.SpokenFallback ||
		len(r.ToolCalls) != 1 || r.ToolCalls[0] != "Read" || r.MS.FirstAudio <= 0 || r.MS.TTS <= 0 || r.SessionID != "sess-fake-1" {
		t.Fatalf("result %+v", r)
	}
	if strings.Contains(r.Reply, "spoken>") || !strings.HasPrefix(r.Spoken, "Let me check the config files.") {
		t.Errorf("reply %q spoken %q", r.Reply, r.Spoken)
	}
	if len(last.Usage) != 1 || last.Usage[0].InputTokens != 120 {
		t.Errorf("usage %+v", last.Usage)
	}
	// The log line is the last event; voice.caughtUp is never logged.
	data, _ := os.ReadFile(turnlog.Path(e.cfg.DataDir, "ernie"))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if lines[len(lines)-1] != frames[len(frames)-1].data {
		t.Errorf("log line\n%s\nlast event\n%s", lines[len(lines)-1], frames[len(frames)-1].data)
	}
	if len(lines) != 1 || strings.Contains(string(data), agui.CaughtUp) {
		t.Errorf("log has %d lines: %s", len(lines), data)
	}
	// The joined wav is as long as the segments together.
	var total int
	for _, sg := range segs {
		w, err := audio.ReadWAV(filepath.Join(e.cfg.DataDir, "audio", filepath.Base(sg.URL)))
		if err != nil {
			t.Fatal(err)
		}
		total += len(w.Data)
	}
	joined, err := audio.ReadWAV(filepath.Join(e.cfg.DataDir, "audio", r.Audio))
	if err != nil || len(joined.Data) != total || total == 0 {
		t.Errorf("joined %d bytes, segments %d, err %v", len(joined.Data), total, err)
	}
	if code, _ := get(t, e.srv.URL+"/audio/"+r.Audio); code != 200 {
		t.Errorf("joined audio %d", code)
	}
}

func TestStreamResumeAnd204(t *testing.T) {
	e := streamEnv(t, nil, "claude-stream-text.jsonl")
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "hi"}, nil, nil)
	runID := m["runId"].(string)
	// A late subscriber gets every event.
	_, all, _ := readSSE(t, eventsURL(e, runID), nil)
	n := len(all)
	if n < 5 || all[n-1].ev.Type != agui.RunFinished {
		t.Fatalf("types %v", types(all))
	}
	_, after3, _ := readSSE(t, eventsURL(e, runID), map[string]string{"Last-Event-ID": "3"})
	if len(after3) != n-4 || after3[0].id != 4 {
		t.Errorf("Last-Event-ID 3: %d frames from %d", len(after3), after3[0].id)
	}
	_, after2, _ := readSSE(t, eventsURL(e, runID)+"?after=2", nil)
	if len(after2) != n-3 || after2[0].id != 3 {
		t.Errorf("after=2: %d frames", len(after2))
	}
	// A reconnect of a stream opened with ?after= sends both; the larger wins.
	_, both, _ := readSSE(t, eventsURL(e, runID)+"?after=2", map[string]string{"Last-Event-ID": "5"})
	if len(both) != n-6 || both[0].id != 6 {
		t.Errorf("both: %d frames", len(both))
	}
	// An id too large to be real is ignored (it once overflowed and panicked).
	if code, huge, _ := readSSE(t, eventsURL(e, runID), map[string]string{"Last-Event-ID": "9223372036854775807"}); code != 200 || len(huge) != n {
		t.Errorf("huge Last-Event-ID: %d, %d frames", code, len(huge))
	}
	for _, after := range []string{strconv.Itoa(n - 1), strconv.Itoa(n + 5)} {
		if code, _, _ := readSSE(t, eventsURL(e, runID)+"?after="+after, nil); code != http.StatusNoContent {
			t.Errorf("after=%s: %d", after, code)
		}
	}
	for _, id := range []string{"t_nope", "nope", "t_..%2F"} {
		if code, _ := get(t, e.srv.URL+"/api/turns/"+id+"/events"); code != 404 {
			t.Errorf("%s: %d", id, code)
		}
	}
	// The turn is in history once it ended.
	code, b := get(t, e.srv.URL+"/api/history?repo=ernie")
	if code != 200 || !strings.Contains(string(b), runID) {
		t.Errorf("history %d %s", code, b)
	}
}

// liveSSE reads an event stream frame by frame while the turn runs.
type liveSSE struct {
	t      *testing.T
	frames chan frame
	cancel context.CancelFunc
	code   int
}

func openLive(t *testing.T, url string, hdr map[string]string) *liveSSE {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	l := &liveSSE{t: t, frames: make(chan frame, 64), cancel: cancel, code: resp.StatusCode}
	t.Cleanup(func() { cancel(); resp.Body.Close() })
	go func() {
		defer close(l.frames)
		defer resp.Body.Close()
		cur := frame{id: -1}
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "id: "):
				cur.id, _ = strconv.Atoi(strings.TrimPrefix(line, "id: "))
			case strings.HasPrefix(line, "data: "):
				cur.data = strings.TrimPrefix(line, "data: ")
			case line == "" && cur.data != "":
				json.Unmarshal([]byte(cur.data), &cur.ev)
				l.frames <- cur
				cur = frame{id: -1}
			}
		}
	}()
	return l
}

// next returns the next frame; ok is false once the stream has ended.
func (l *liveSSE) next() (frame, bool) {
	l.t.Helper()
	select {
	case f, ok := <-l.frames:
		return f, ok
	case <-time.After(5 * time.Second):
		l.t.Fatal("no frame within 5 s")
		return frame{}, false
	}
}

// expect reads frames and checks their ids; -1 is voice.caughtUp with
// that lastId in want's next entry.
func (l *liveSSE) expect(ids ...int) []frame {
	l.t.Helper()
	var got []frame
	for i := 0; i < len(ids); i++ {
		f, ok := l.next()
		if !ok {
			l.t.Fatalf("stream ended after %d of %v", len(got), ids)
		}
		got = append(got, f)
		if ids[i] == -1 {
			var v agui.CaughtUpValue
			json.Unmarshal(f.ev.Value, &v)
			if !isCaughtUp(f) || f.id != -1 || f.ev.Timestamp == 0 || v.LastID != ids[i+1] {
				l.t.Errorf("want voice.caughtUp with lastId %d and no id, got id %d %s", ids[i+1], f.id, f.data)
			}
			i++
			continue
		}
		if f.id != ids[i] || isCaughtUp(f) {
			l.t.Errorf("want id %d, got id %d %s", ids[i], f.id, f.data)
		}
	}
	return got
}

func (l *liveSSE) ended() {
	l.t.Helper()
	if f, ok := l.next(); ok {
		l.t.Errorf("stream goes on: id %d %s", f.id, f.data)
	}
}

// TestStreamCaughtUp: each connect gets one voice.caughtUp once the
// events already buffered are out (code review C2 b), with no id, so the
// turn's ids and Last-Event-ID are unchanged.
func TestStreamCaughtUp(t *testing.T) {
	e := streamEnv(t, nil, "claude-stream-text.jsonl")
	turn := e.s.reg.add()
	url := eventsURL(e, turn.id)

	// A fresh turn with nothing buffered: caughtUp comes at once.
	fresh := openLive(t, url, nil)
	fresh.expect(-1, -1)
	turn.publish(agui.Event{Type: agui.RunStarted, ThreadID: "ernie", RunID: turn.id})
	fresh.expect(0) // live events keep their ids

	turn.publish(agui.NewCustom(agui.Transcript, map[string]string{"text": "hi"}))
	turn.publish(agui.Event{Type: agui.TextMessageStart, MessageID: "m0", Role: "assistant"})
	fresh.expect(1, 2)

	// First connect after some events: the backlog, then caughtUp, then live.
	first := openLive(t, url, nil)
	backlog := first.expect(0, 1, 2, -1, 2)
	// Resume with Last-Event-ID and with ?after=: the rest, then caughtUp.
	resumed := openLive(t, url, map[string]string{"Last-Event-ID": "0"})
	again := resumed.expect(1, 2, -1, 2)
	for i, f := range again[:2] {
		if f.data != backlog[i+1].data {
			t.Errorf("id %d differs on resume: %s vs %s", f.id, f.data, backlog[i+1].data)
		}
	}
	upToDate := openLive(t, url+"?after=2", nil)
	upToDate.expect(-1, 2)

	turn.publish(agui.Event{Type: agui.TextMessageContent, MessageID: "m0", Delta: "hello"})
	for _, l := range []*liveSSE{fresh, first, resumed, upToDate} {
		l.expect(3) // the same id on every connection, no second caughtUp
	}
	turn.publish(agui.Event{Type: agui.RunFinished, ThreadID: "ernie", RunID: turn.id})
	for _, l := range []*liveSSE{fresh, first, resumed, upToDate} {
		l.expect(4)
		l.ended()
	}

	// Once the turn has ended, a connect gets the backlog with RUN_FINISHED
	// last and no caughtUp; after the last id it is still 204.
	code, all, raw := readSSEAll(t, url+"?after=1", nil)
	if code != 200 || len(all) != 3 || all[0].id != 2 || all[2].ev.Type != agui.RunFinished || strings.Contains(raw, agui.CaughtUp) {
		t.Errorf("ended turn: %d %v %q", code, types(all), raw)
	}
	if code, _, _ := readSSEAll(t, url+"?after=4", nil); code != http.StatusNoContent {
		t.Errorf("after the last event: %d", code)
	}
}

func TestStreamAnswersAtOnceAndHoldsTheLock(t *testing.T) {
	e := streamEnv(t, nil, "claude-stream-text.jsonl")
	e.s.ping = 100 * time.Millisecond
	t.Setenv("FAKE_CLAUDE_SLEEP", "1")
	start := time.Now()
	code, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "slow"}, nil, nil)
	if code != 202 || time.Since(start) > 700*time.Millisecond {
		t.Fatalf("code %d after %s", code, time.Since(start))
	}
	// The repo stays busy until the last event.
	code, busy := post(t, e, map[string]string{"repo": "ernie", "text": "again"}, nil)
	if code != 409 || busy["error"] != "still working on the last message for this repo" || busy["stage"] != "" {
		t.Errorf("second turn %d %v", code, busy)
	}
	if code, _ := postStream(t, e, map[string]string{"repo": "ernie", "text": "again"}, nil, nil); code != 409 {
		t.Errorf("second stream turn %d", code)
	}
	if code := newSession(t, e.srv.URL+"/api/repos/ernie/new-session"); code != 409 {
		t.Errorf("new-session %d", code)
	}
	_, frames, raw := readSSE(t, eventsURL(e, m["runId"].(string)), nil)
	if len(frames) == 0 || frames[len(frames)-1].ev.Type != agui.RunFinished {
		t.Fatalf("types %v", types(frames))
	}
	// The lock is free by the time the last event is out, so a client that
	// sends again at once is not refused.
	if l := e.s.locks["ernie"]; !l.TryLock() {
		t.Error("repo still locked after RUN_FINISHED was sent")
	} else {
		l.Unlock()
	}
	if !strings.HasPrefix(raw, "retry: 2000\n") || !strings.Contains(raw, ": ping\n") {
		t.Errorf("no retry or ping in %q", raw[:min(len(raw), 200)])
	}
	if code := newSession(t, e.srv.URL+"/api/repos/ernie/new-session"); code != 204 {
		t.Errorf("new-session after the turn %d", code)
	}
}

func TestStreamAudioTurnKeepsUploadForConvert(t *testing.T) {
	e := streamEnv(t, nil, "claude-stream-text.jsonl")
	code, m := postStream(t, e, map[string]string{"repo": "ernie"}, []byte("fake m4a"), nil)
	if code != 202 {
		t.Fatalf("code %d %v", code, m)
	}
	_, frames, _ := readSSE(t, eventsURL(e, m["runId"].(string)), nil)
	last := frames[len(frames)-1].ev
	if last.Type != agui.RunFinished || last.Result.Transcript != "What changed in the last commit?" {
		t.Fatalf("last %+v", last)
	}
	for _, step := range []string{"convert", "loudness", "stt", "claude", "tts"} {
		if indexOf(frames, agui.StepStarted, step) < 0 || indexOf(frames, agui.StepFinished, step) < 0 {
			t.Errorf("no %s step: %v", step, types(frames))
		}
	}
	// The converted wav goes when the turn's goroutine returns, which can be
	// just after the last event is out: wait for it rather than race it.
	var left []string
	for i := 0; i < 40; i++ {
		if left, _ = filepath.Glob(filepath.Join(e.cfg.DataDir, "tmp", "*")); len(left) == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(left) != 0 {
		t.Errorf("tmp not cleaned: %v", left)
	}
}

func TestStreamQuietMemo(t *testing.T) {
	e := streamEnv(t, nil, "claude-stream-text.jsonl")
	t.Setenv("FAKE_FFMPEG_MAX_VOLUME", "-60.0")
	_, m := postStream(t, e, map[string]string{"repo": "ernie"}, []byte("quiet"), nil)
	_, frames, _ := readSSE(t, eventsURL(e, m["runId"].(string)), nil)
	var text []string
	audios := 0
	for _, f := range frames {
		if f.ev.Type == agui.TextMessageContent {
			text = append(text, f.ev.Delta)
		}
		if f.ev.Name == agui.Audio {
			audios++
		}
	}
	last := frames[len(frames)-1].ev
	if len(text) != 1 || text[0] != NoSpeechReply || audios != 1 || last.Result.Note != agui.NoteNoSpeech || last.Result.Segments != 1 {
		t.Errorf("text %q audios %d last %+v", text, audios, last.Result)
	}
	// The app reads maxVolumeDb to tell a silent mic from a quiet room.
	if v := last.Result.MaxVolumeDB; v == nil || *v != -60 {
		t.Errorf("maxVolumeDb = %v", v)
	}
	if _, err := os.Stat(e.argsFn); err == nil {
		t.Error("claude ran for a quiet memo")
	}
}

func TestStreamStopEndsTurn(t *testing.T) {
	e := streamEnv(t, failSpeaker{}, "claude-stream-text.jsonl")
	t.Setenv("FAKE_CLAUDE_SLEEP", "20")
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "long job"}, nil, nil)
	runID := m["runId"].(string)
	type res struct{ frames []frame }
	got := make(chan res, 1)
	go func() {
		_, f, _ := readSSE(t, eventsURL(e, runID), nil)
		got <- res{f}
	}()
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(e.argsFn); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.s.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := e.s.Wait(ctx); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	r := <-got
	last := r.frames[len(r.frames)-1].ev
	if last.Type != agui.RunError || last.Code != "claude" || !strings.Contains(last.Message, "shutting down") || last.Metadata.RunID != runID {
		t.Errorf("last %+v", last)
	}
	evs, _ := turnlog.Recent(e.cfg.DataDir, "ernie", 10)
	if len(evs) != 1 || evs[0].Type != agui.RunError {
		t.Errorf("log %+v", evs)
	}
	if code, _ := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil); code != 503 {
		t.Errorf("after Stop %d", code)
	}
}

func TestStreamLoginAndCrossSite(t *testing.T) {
	t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0")
	data := t.TempDir()
	cfg := &config.Config{DataDir: data, Repos: []config.Repo{{ID: "ernie", Path: t.TempDir()}},
		Tools: config.Tools{Claude: bin("claude")}, Claude: config.Claude{TimeoutSeconds: 10}, MaxUploadMB: 1,
		AllowedLogins: []string{"brian@example.com"}}
	Prepare(data)
	hs := newTestServer(t, New(cfg, &recSpeaker{}))
	e := &env{cfg: cfg, srv: hs}
	ok := map[string]string{LoginHeader: "brian@example.com"}
	if code, _ := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil); code != 403 {
		t.Errorf("no login %d", code)
	}
	code, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, ok)
	if code != 202 {
		t.Fatalf("with login %d", code)
	}
	url := eventsURL(e, m["runId"].(string))
	if code, _, _ := readSSE(t, url, nil); code != 403 {
		t.Errorf("events without login %d", code)
	}
	if code, frames, _ := readSSE(t, url, ok); code != 200 || len(frames) == 0 {
		t.Errorf("events with login %d", code)
	}
	cross := map[string]string{LoginHeader: "brian@example.com", "Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}
	if code, _ := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, cross); code != 403 {
		t.Errorf("cross-site stream POST %d", code)
	}
}

// recSpeaker writes a 24 kHz mono wav per call, with the text as its samples,
// and records the texts.
// delay holds the first call, as a busy Kokoro would.
type recSpeaker struct {
	mu     sync.Mutex
	texts  []string
	delay  time.Duration
	rateOf func(call int) uint32
}

func (r *recSpeaker) Speak(_ context.Context, text, out string) (float64, error) {
	r.mu.Lock()
	call := len(r.texts)
	r.texts = append(r.texts, text)
	r.mu.Unlock()
	if call == 0 && r.delay > 0 {
		time.Sleep(r.delay)
	}
	rate := uint32(24000)
	if r.rateOf != nil {
		rate = r.rateOf(call)
	}
	samples := make([]byte, 4800)
	copy(samples, text)
	return 0.1, writeSamples(out, rate, samples)
}

// recSaid is the text of the clips in a wav that recSpeaker made or that is
// joined from its clips.
func recSaid(t *testing.T, e *env, name string) string {
	t.Helper()
	wav, err := audio.ReadWAV(filepath.Join(e.cfg.DataDir, "audio", name))
	if err != nil {
		t.Error(err)
	}
	return strings.Join(strings.FieldsFunc(string(wav.Data), func(r rune) bool { return r == 0 }), " ")
}

func (r *recSpeaker) calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.texts...)
}

// writeWAV writes n bytes of silence.
func writeWAV(path string, rate uint32, n int) error {
	return writeSamples(path, rate, make([]byte, n))
}

func writeSamples(path string, rate uint32, samples []byte) error {
	n := len(samples)
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	w(uint32(36 + n))
	b.WriteString("WAVEfmt ")
	w(uint32(16))
	w(uint16(1))
	w(uint16(1))
	w(rate)
	w(rate * 2)
	w(uint16(2))
	w(uint16(16))
	b.WriteString("data")
	w(uint32(n))
	b.Write(samples)
	return os.WriteFile(path, b.Bytes(), 0o600)
}

func newTestServer(t *testing.T, s *Server) *httptest.Server {
	t.Helper()
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)
	return hs
}

// manySentences writes a stream whose one message has four spoken sentences.
func manySentences(t *testing.T) string {
	t.Helper()
	return manySentencesEnding(t, map[string]any{"type": "result", "subtype": "success", "result": manySpoken, "session_id": "sess-many"})
}

const manySpoken = "<spoken>The first sentence comes alone. The second one waits for Kokoro. So does the third one here. And the fourth one too.</spoken> Body."

// manySentencesEnding is manySentences with the given result line.
func manySentencesEnding(t *testing.T, result map[string]any) string {
	t.Helper()
	return streamSaying(t, manySpoken, result)
}

// streamSaying writes a fake claude stream whose one text block is spoken,
// sent a word at a time, ending with the result line.
func streamSaying(t *testing.T, spoken string, result map[string]any) string {
	t.Helper()
	return streamOf(t, [][]string{{spoken}}, result)
}

// streamOf writes a fake claude stream of whole messages, each a list of text
// blocks, sent a word at a time, ending with the result line.
func streamOf(t *testing.T, messages [][]string, result map[string]any) string {
	t.Helper()
	var lines []string
	add := func(v any) { b, _ := json.Marshal(v); lines = append(lines, string(b)) }
	se := func(ev map[string]any) {
		add(map[string]any{"type": "stream_event", "event": ev, "parent_tool_use_id": nil})
	}
	for _, texts := range messages {
		se(map[string]any{"type": "message_start", "message": map[string]any{"content": []any{}}})
		for i, text := range texts {
			se(map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "text", "text": ""}})
			for _, w := range strings.SplitAfter(text, " ") {
				se(map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "text_delta", "text": w}})
			}
			se(map[string]any{"type": "content_block_stop", "index": i})
		}
		se(map[string]any{"type": "message_stop"})
	}
	add(result)
	p := filepath.Join(t.TempDir(), "many.jsonl")
	os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	return p
}

func TestStreamBatchesWhileKokoroBusy(t *testing.T) {
	sp := &recSpeaker{delay: 800 * time.Millisecond}
	e := streamEnv(t, sp, "claude-stream-text.jsonl")
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", manySentences(t))
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	_, frames, _ := readSSE(t, eventsURL(e, m["runId"].(string)), nil)
	calls := sp.calls()
	want := []string{"The first sentence comes alone.", "The second one waits for Kokoro. So does the third one here. And the fourth one too."}
	if len(calls) != 2 || calls[0] != want[0] || calls[1] != want[1] {
		t.Errorf("Kokoro calls %q", calls)
	}
	last := frames[len(frames)-1].ev
	if last.Result.Segments != 2 || last.Result.Spoken != want[0]+" "+want[1] {
		t.Errorf("result %+v", last.Result)
	}
}

// A turn that fails does not go on making clips that will never play:
// only the clip Kokoro is already making is waited for.
func TestStreamFailedTurnDropsQueuedSentences(t *testing.T) {
	sp := &recSpeaker{delay: 800 * time.Millisecond}
	e := streamEnv(t, sp, "claude-stream-text.jsonl")
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", manySentencesEnding(t, map[string]any{
		"type": "result", "subtype": "error_during_execution", "is_error": true, "result": "boom", "session_id": "sess-many"}))
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	_, frames, _ := readSSE(t, eventsURL(e, m["runId"].(string)), nil)
	last := frames[len(frames)-1].ev
	if last.Type != agui.RunError || !strings.Contains(last.Message, "boom") {
		t.Fatalf("last %+v", last)
	}
	if calls := sp.calls(); len(calls) != 1 || calls[0] != "The first sentence comes alone." {
		t.Errorf("Kokoro calls after the failure %q", calls)
	}
}

func TestStreamSegmentsRemovedAfterKeep(t *testing.T) {
	e := streamEnv(t, &recSpeaker{}, "claude-stream-tool.jsonl")
	e.s.keep = 300 * time.Millisecond
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	runID := m["runId"].(string)
	readSSE(t, eventsURL(e, runID), nil)
	segs, _ := filepath.Glob(filepath.Join(e.cfg.DataDir, "audio", runID+"_[0-9]*.wav"))
	if len(segs) < 2 {
		t.Fatalf("segments %v", segs)
	}
	time.Sleep(time.Second)
	if left, _ := filepath.Glob(filepath.Join(e.cfg.DataDir, "audio", runID+"_[0-9]*.wav")); len(left) != 0 {
		t.Errorf("segments left: %v", left)
	}
	for _, kept := range []string{runID + ".wav", runID + "_screen.wav"} {
		if _, err := os.Stat(filepath.Join(e.cfg.DataDir, "audio", kept)); err != nil {
			t.Errorf("joined wav gone: %v", err)
		}
	}
	if code, _ := get(t, eventsURL(e, runID)); code != 404 {
		t.Errorf("expired turn %d", code)
	}
}

func TestStreamJoinFailureKeepsFirstSegment(t *testing.T) {
	sp := &recSpeaker{rateOf: func(call int) uint32 { return uint32(24000 - 8000*call) }}
	e := streamEnv(t, sp, "claude-stream-tool.jsonl")
	e.s.keep = 200 * time.Millisecond
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	runID := m["runId"].(string)
	_, frames, _ := readSSE(t, eventsURL(e, runID), nil)
	r := frames[len(frames)-1].ev.Result
	if r == nil || r.Audio != runID+"_0.wav" || !strings.Contains(r.Note, "different format") {
		t.Fatalf("result %+v", r)
	}
	time.Sleep(700 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(e.cfg.DataDir, "audio", r.Audio)); err != nil {
		t.Errorf("first segment deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.cfg.DataDir, "audio", runID+"_1.wav")); !os.IsNotExist(err) {
		t.Errorf("second segment kept: %v", err)
	}
}

func TestStreamTTSFailureKeepsTurn(t *testing.T) {
	e := streamEnv(t, failSpeaker{}, "claude-stream-text.jsonl")
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	_, frames, _ := readSSE(t, eventsURL(e, m["runId"].(string)), nil)
	last := frames[len(frames)-1].ev
	if last.Type != agui.RunFinished || last.Result.Audio != "" || last.Result.Segments != 0 || !strings.Contains(last.Result.Note, "no audio") {
		t.Errorf("last %+v", last.Result)
	}
	if indexOf(frames, agui.Custom, agui.Audio) >= 0 {
		t.Error("voice.audio after a failed segment")
	}
}

func TestSyncTurnSpeaksOnlyTheSpokenBlock(t *testing.T) {
	sp := &recSpeaker{}
	e := newEnv(t, sp)
	t.Setenv("FAKE_CLAUDE_RESULT", "<spoken>Short and sweet.</spoken> The long answer, with `code`.")
	for _, q := range []string{"", "?stream=0", "?stream=yes"} {
		body, ct := form(t, map[string]string{"repo": "ernie", "text": "hi"}, nil)
		resp, err := http.Post(e.srv.URL+"/api/turn"+q, ct, body)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		json.NewDecoder(resp.Body).Decode(&m)
		resp.Body.Close()
		if resp.StatusCode != 200 || m["reply"] != "The long answer, with `code`." || m["audioUrl"] == "" {
			t.Errorf("%q: %d %v", q, resp.StatusCode, m)
		}
	}
	if l := e.s.locks["ernie"]; !l.TryLock() {
		t.Error("repo still locked after the answer")
	} else {
		l.Unlock()
	}
	if calls := sp.calls(); len(calls) != 3 || calls[0] != "Short and sweet." {
		t.Errorf("spoke %q", calls)
	}
	evs, _ := turnlog.Recent(e.cfg.DataDir, "ernie", 1)
	if r := evs[0].Result; r.Spoken != "Short and sweet." || r.Segments != 1 || r.SpokenFallback || r.MS.FirstAudio != 0 {
		t.Errorf("result %+v", r)
	}
	// No block: the first sentences are spoken and the fallback is logged.
	t.Setenv("FAKE_CLAUDE_RESULT", "No block in this reply at all. It goes on for a while. And on.")
	post(t, e, map[string]string{"repo": "ernie", "text": "hi"}, nil)
	evs, _ = turnlog.Recent(e.cfg.DataDir, "ernie", 1)
	if r := evs[0].Result; !r.SpokenFallback || r.Spoken != "No block in this reply at all. It goes on for a while." {
		t.Errorf("fallback result %+v", r)
	}
}

func TestPrepareCleansStaleSegments(t *testing.T) {
	data := t.TempDir()
	Prepare(data)
	dir := filepath.Join(data, "audio")
	for _, n := range []string{"t_20261212T101010_abcd.wav", "t_20261212T101010_abcd_0.wav", "t_20261212T101010_abcd_1.wav",
		"t_20261212T101010_abcd_screen.wav", "t_20261212T101010_abcd_screen.wav.tmp", "t_20261212T111111_beef_0.wav", "mine.tmp"} {
		if err := writeWAV(filepath.Join(dir, n), 24000, 2); err != nil {
			t.Fatal(err)
		}
	}
	// A power loss left one joined file empty and cut the other.
	for i, id := range []string{"t_20261212T121212_cafe", "t_20261212T131313_dead"} {
		for _, n := range []string{id + ".wav", id + "_0.wav"} {
			if err := writeWAV(filepath.Join(dir, n), 24000, 2000); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Truncate(filepath.Join(dir, id+".wav"), int64(i)*1000); err != nil {
			t.Fatal(err)
		}
	}
	Prepare(data)
	left, _ := filepath.Glob(filepath.Join(dir, "*"))
	var names []string
	for _, f := range left {
		names = append(names, filepath.Base(f))
	}
	// Segments of a joined turn and a half-written file go. The Replay file stays, and
	// so does a segment with no joined file (a failed join).
	if strings.Join(names, " ") != "mine.tmp t_20261212T101010_abcd.wav t_20261212T101010_abcd_screen.wav t_20261212T111111_beef_0.wav t_20261212T121212_cafe.wav t_20261212T121212_cafe_0.wav t_20261212T131313_dead.wav t_20261212T131313_dead_0.wav" {
		t.Errorf("left %v", names)
	}
}

// Plain and stream turns drawn in the same second never share a runId
// (integration tests code review, C3). 4000 draws from 65536 suffixes
// would collide many times without the check.
func TestRunIDsUniqueAcrossPlainAndStream(t *testing.T) {
	r := newRegistry()
	seen := map[string]bool{}
	for i := 0; i < 4000; i++ {
		var id string
		if i%4 == 0 {
			id = r.add().id
		} else {
			id = r.reserve()
		}
		if seen[id] {
			t.Fatalf("draw %d: runId %s used twice", i, id)
		}
		seen[id] = true
	}
	for id := range r.plain {
		r.release(id)
	}
	if len(r.plain) != 0 {
		t.Fatalf("release left %d ids held", len(r.plain))
	}
}

// timedSpeaker waits before its work (as a turn waits for the shared
// sidecar) and reports only the work.
type timedSpeaker struct {
	recSpeaker
	wait, work time.Duration
}

func (s *timedSpeaker) SpeakTimed(ctx context.Context, text, out string) (float64, time.Duration, error) {
	time.Sleep(s.wait + s.work)
	secs, err := s.Speak(ctx, text, out)
	return secs, s.work, err
}

func TestStreamTimingsInResult(t *testing.T) {
	sp := &timedSpeaker{wait: 300 * time.Millisecond, work: 7 * time.Millisecond}
	e := streamEnv(t, sp, "claude-stream-text.jsonl")
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	_, frames, _ := readSSE(t, eventsURL(e, m["runId"].(string)), nil)
	ms := frames[len(frames)-1].ev.Result.MS
	// Kokoro's own time, not the wait for the sidecar.
	if ms.FirstAudioTTS != 7 {
		t.Errorf("firstAudioTTS %d, want 7", ms.FirstAudioTTS)
	}
	if ms.FirstAudio < 300 {
		t.Errorf("firstAudio %d should include the wait", ms.FirstAudio)
	}
	// The fake prints a line every 10 ms, so each comes after the one before.
	if ms.ClaudeFirstLine < 1 || ms.ClaudeFirstText <= ms.ClaudeFirstLine || ms.ClaudeFirstSpoken < ms.ClaudeFirstText {
		t.Errorf("claude timings %+v", ms)
	}
	// The same fields go into the log line.
	logged := waitLogged(t, e, "ernie", 1)
	got := logged[0].Result.MS
	if got.FirstAudioTTS != ms.FirstAudioTTS || got.ClaudeFirstLine != ms.ClaudeFirstLine ||
		got.ClaudeFirstText != ms.ClaudeFirstText || got.ClaudeFirstSpoken != ms.ClaudeFirstSpoken {
		t.Errorf("logged ms %+v, streamed %+v", got, ms)
	}
}

// A plain (waiting) turn has no stream, so the claude start-up fields stay out.
func TestPlainTurnHasNoStreamTimings(t *testing.T) {
	e := newEnv(t, &recSpeaker{})
	body, ct := form(t, map[string]string{"repo": "ernie", "text": "x"}, nil)
	res, err := http.Post(e.srv.URL+"/api/turn", ct, body)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	for _, k := range []string{"claudeFirstLine", "claudeFirstText", "claudeFirstSpoken", "firstAudioTTS"} {
		if strings.Contains(string(raw), k) {
			t.Errorf("plain turn has %s: %s", k, raw)
		}
	}
	if !strings.Contains(string(raw), `"tts":`) {
		t.Errorf("plain turn lost its tts timing: %s", raw)
	}
	// Nor in its log line.
	ms := waitLogged(t, e, "ernie", 1)[0].Result.MS
	if ms.ClaudeFirstLine != 0 || ms.ClaudeFirstText != 0 || ms.ClaudeFirstSpoken != 0 || ms.FirstAudioTTS != 0 {
		t.Errorf("plain turn logged stream timings %+v", ms)
	}
}

// A stream turn that fails after Claude started logs Claude's start-up
// times in its RUN_ERROR, on the stream and in the log line.
func TestStreamFailedTurnKeepsClaudeTimings(t *testing.T) {
	e := streamEnv(t, &recSpeaker{}, "claude-stream-text.jsonl")
	f := filepath.Join(t.TempDir(), "fail.jsonl")
	lines := []string{
		`{"type":"system","subtype":"init","session_id":"s"}`,
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m","content":[]}},"parent_tool_use_id":null}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}},"parent_tool_use_id":null}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"<spoken>Let me look at that file now.</spoken> Working."}},"parent_tool_use_id":null}`,
		`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"boom","session_id":"s"}`,
	}
	if err := os.WriteFile(f, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", f)
	t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0.02")
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	_, frames, _ := readSSE(t, eventsURL(e, m["runId"].(string)), nil)
	last := frames[len(frames)-1].ev
	if last.Type != agui.RunError || last.Metadata == nil {
		t.Fatalf("last event %+v", last)
	}
	ms := last.Metadata.MS
	if ms.ClaudeFirstLine < 1 || ms.ClaudeFirstText <= ms.ClaudeFirstLine || ms.ClaudeFirstSpoken < ms.ClaudeFirstText {
		t.Errorf("RUN_ERROR ms %+v", ms)
	}
	logged := waitLogged(t, e, "ernie", 1)[0]
	if logged.Type != agui.RunError || logged.Metadata.MS.ClaudeFirstLine != ms.ClaudeFirstLine ||
		logged.Metadata.MS.ClaudeFirstText != ms.ClaudeFirstText || logged.Metadata.MS.ClaudeFirstSpoken != ms.ClaudeFirstSpoken {
		t.Errorf("logged %+v, streamed %+v", logged.Metadata, ms)
	}
}

// A long first sentence is cut at its first clause break: the first part
// is the first clip, the rest is the second clip on its own, and the
// sentences after it are batched into the third.
func TestStreamCutsLongFirstSentence(t *testing.T) {
	sp := &recSpeaker{delay: 800 * time.Millisecond}
	e := streamEnv(t, sp, "claude-stream-text.jsonl")
	first := "I looked through the **server** code for you, and the turn handler reads the whole upload before it answers the phone."
	spoken := "<spoken>" + first + " The second one waits for Kokoro. So does the third one here.</spoken> Body."
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", streamSaying(t, spoken, map[string]any{"type": "result", "subtype": "success", "result": spoken, "session_id": "s"}))
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	_, frames, _ := readSSE(t, eventsURL(e, m["runId"].(string)), nil)
	// voice.audio carries each clip's text as Claude wrote it; Kokoro gets it cleaned.
	want := []string{
		"I looked through the **server** code for you,",
		"and the turn handler reads the whole upload before it answers the phone.",
		"The second one waits for Kokoro. So does the third one here.",
	}
	spokenAs := append([]string{"I looked through the server code for you,"}, want[1:]...)
	if got := sp.calls(); !reflect.DeepEqual(got, spokenAs) {
		t.Fatalf("Kokoro calls\n got  %q\n want %q", got, spokenAs)
	}
	// Each clip is announced with its own text, in seq order.
	var texts []string
	for _, f := range frames {
		if f.ev.Type == agui.Custom && f.ev.Name == agui.Audio {
			b, _ := json.Marshal(f.ev.Value)
			var v agui.AudioValue
			if err := json.Unmarshal(b, &v); err != nil {
				t.Fatalf("voice.audio value %s: %v", b, err)
			}
			if v.Seq != len(texts) {
				t.Errorf("clip seq %d, want %d", v.Seq, len(texts))
			}
			texts = append(texts, v.Text)
		}
	}
	if !reflect.DeepEqual(texts, want) {
		t.Errorf("voice.audio texts %q", texts)
	}
	// What was said is still the whole spoken block, in order.
	last := frames[len(frames)-1].ev
	if last.Result.Segments != 3 || last.Result.Spoken != first+" The second one waits for Kokoro. So does the third one here." {
		t.Errorf("result segments %d spoken %q", last.Result.Segments, last.Result.Spoken)
	}
}

// A long first sentence with no clause break is not cut.
func TestStreamKeepsFirstSentenceWithoutBreak(t *testing.T) {
	sp := &recSpeaker{}
	e := streamEnv(t, sp, "claude-stream-text.jsonl")
	first := "The turn handler reads the whole upload before it answers the phone and then runs every stage in order."
	spoken := "<spoken>" + first + "</spoken>"
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", streamSaying(t, spoken, map[string]any{"type": "result", "subtype": "success", "result": spoken, "session_id": "s"}))
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	readSSE(t, eventsURL(e, m["runId"].(string)), nil)
	if got := sp.calls(); len(got) != 1 || got[0] != first {
		t.Errorf("Kokoro calls %q", got)
	}
}

// The rest of a cut first sentence goes to the front of the queue, ahead of
// sentences that were already waiting, and is spoken on its own.
func TestTTSQueueRestGoesFirst(t *testing.T) {
	sp := &recSpeaker{}
	e := newEnv(t, sp)
	q := &ttsQueue{s: e.s, ctx: context.Background(), runID: "t_20261220T000000_0001", start: time.Now(),
		emit: func(agui.Event) {}, wake: make(chan struct{}, 1), done: make(chan struct{})}
	q.pending = []sentence{
		{0, "I looked through the server code for you, and the turn handler reads the whole upload before it answers."},
		{0, "The second one waits."}, {0, "The third one too."},
	}
	q.closed = true
	q.work()
	want := []string{"I looked through the server code for you,", "and the turn handler reads the whole upload before it answers.",
		"The second one waits. The third one too."}
	if got := sp.calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("Kokoro calls\n got  %q\n want %q", got, want)
	}
}

// failOnce fails one call, the first one or number failAt, and records every call.
type failOnce struct {
	recSpeaker
	failAt int
}

func (f *failOnce) Speak(ctx context.Context, text, out string) (float64, error) {
	if len(f.calls()) == f.failAt {
		f.recSpeaker.Speak(ctx, text, out) // record it
		return 0, errors.New("kokoro down")
	}
	return f.recSpeaker.Speak(ctx, text, out)
}

// When the cut first clip fails, the rest is not spoken and the turn notes it.
func TestStreamCutFirstClipFails(t *testing.T) {
	sp := &failOnce{}
	e := streamEnv(t, sp, "claude-stream-text.jsonl")
	spoken := "<spoken>I looked through the server code for you, and the turn handler reads the whole upload before it answers.</spoken>"
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", streamSaying(t, spoken, map[string]any{"type": "result", "subtype": "success", "result": spoken, "session_id": "s"}))
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	_, frames, _ := readSSE(t, eventsURL(e, m["runId"].(string)), nil)
	if got := sp.calls(); len(got) != 1 || got[0] != "I looked through the server code for you," {
		t.Errorf("Kokoro calls %q, want only the failed cut first clip", got)
	}
	last := frames[len(frames)-1].ev
	if last.Result == nil || !strings.Contains(last.Result.Note, "no audio") || last.Result.Segments != 0 {
		t.Errorf("result %+v", last.Result)
	}
}

// A head that SpeechText would empty is not cut off: the whole sentence is
// seq 0, and the sentences after it batch as usual.
func TestTTSQueueNoCutWhenHeadIsEmpty(t *testing.T) {
	sp := &recSpeaker{}
	e := newEnv(t, sp)
	q := &ttsQueue{s: e.s, ctx: context.Background(), runID: "t_20261220T000000_0002", start: time.Now(),
		emit: func(agui.Event) {}, wake: make(chan struct{}, 1), done: make(chan struct{})}
	first := "| - | - | - | - | - | - | - | - | - | - | - then the actual sentence keeps going here for a while."
	q.pending = []sentence{{0, first}, {0, "Second one."}, {0, "Third one."}}
	q.closed = true
	q.work()
	got := sp.calls()
	if len(got) != 2 || got[0] != tts.SpeechText(first) || got[1] != "Second one. Third one." {
		t.Errorf("Kokoro calls %q", got)
	}
}

// TestVoiceWithLineBreaks: a voice block with a line break and a double blank is one line in the log in
// both modes, and a plain turn still makes a pause of the line break. A stream
// turn makes none (Task 5 review, B1).
func TestVoiceWithLineBreaks(t *testing.T) {
	const reply = "<spoken>\nTwo  tests fail\nThe names are on screen.\n</spoken><screen>[failed] 2 tests</screen>"
	const oneLine = "Two tests fail The names are on screen."
	recording := streamSaying(t, reply, map[string]any{"type": "result", "subtype": "success", "result": reply, "session_id": "s"})
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", recording)
	t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0")
	t.Setenv("FAKE_CLAUDE_RESULT_FILE", recording)
	sp := &recSpeaker{}
	e := newEnv(t, sp)

	_, answer := post(t, e, map[string]string{"repo": "ernie", "text": "hi"}, nil)
	if calls := sp.calls(); len(calls) != 1 || calls[0] != "Two tests fail. The names are on screen." {
		t.Errorf("spoke %q", calls)
	}
	if answer["spoken"] != oneLine {
		t.Errorf("answer %v", answer)
	}
	postStream(t, e, map[string]string{"repo": "ernie", "text": "hi"}, nil, nil)
	for _, ev := range waitLogged(t, e, "ernie", 2) {
		if r := ev.Result; r == nil || r.Spoken != oneLine || r.ScreenSpoken != oneLine || r.Screen != "[failed] 2 tests" {
			t.Errorf("result %+v", r)
		}
	}
}

// TestTurnNotSavedToHistory: when the log line cannot be written, the turn
// still ends well, and its note says so in both modes.
func TestTurnNotSavedToHistory(t *testing.T) {
	e := streamEnv(t, &recSpeaker{}, "claude-stream-screen.jsonl")
	if err := os.Mkdir(turnlog.Path(e.cfg.DataDir, "ernie"), 0o700); err != nil {
		t.Fatal(err)
	}
	const note = "not saved to history: "
	code, answer := post(t, e, map[string]string{"repo": "ernie", "text": "hi"}, nil)
	if got, _ := answer["note"].(string); code != 200 || !strings.HasPrefix(got, note) || answer["screen"] == nil {
		t.Errorf("plain: %d %v", code, answer)
	}
	_, accepted := postStream(t, e, map[string]string{"repo": "ernie", "text": "hi"}, nil, nil)
	runID, _ := accepted["runId"].(string)
	_, frames, _ := readSSE(t, eventsURL(e, runID), nil)
	if len(frames) == 0 {
		t.Fatal("no events")
	}
	if end := frames[len(frames)-1].ev; end.Type != agui.RunFinished || end.Result == nil || !strings.HasPrefix(end.Result.Note, note) || end.Result.Screen == "" {
		t.Errorf("stream: %+v %+v", end, end.Result)
	}
}

// Sentences of two text messages wait at the same time: each message gets
// clips of its own, so Replay can leave out the line before a tool call.
func TestTTSQueueKeepsMessagesApart(t *testing.T) {
	long := "I looked through the server code for you, and the turn handler reads the whole upload before it answers."
	head, rest := "I looked through the server code for you,", "and the turn handler reads the whole upload before it answers."
	for _, c := range []struct {
		name     string
		waiting  []sentence
		want     []string
		messages []int
	}{
		// The plan's case. The first clip is one sentence anyway, so the next
		// two cases are the ones that a mixed batch fails.
		{"one line before a tool", []sentence{{0, "Let me look."}, {1, "Two tests fail."}, {1, "The names are on screen."}},
			[]string{"Let me look.", "Two tests fail. The names are on screen."}, []int{0, 1}},
		{"two lines before a tool", []sentence{{0, "Let me look."}, {0, "It is a big file."}, {1, "Two tests fail."}, {1, "The names are on screen."}},
			[]string{"Let me look.", "It is a big file.", "Two tests fail. The names are on screen."}, []int{0, 0, 1}},
		{"a cut first sentence", []sentence{{1, long}, {2, "Two tests fail."}, {4, "All is well."}},
			[]string{head, rest, "Two tests fail.", "All is well."}, []int{1, 1, 2, 4}},
	} {
		t.Run(c.name, func(t *testing.T) {
			sp := &recSpeaker{}
			e := newEnv(t, sp)
			q := &ttsQueue{s: e.s, ctx: context.Background(), runID: "t_20261229T000000_0001", start: time.Now(),
				emit: func(agui.Event) {}, pending: c.waiting, closed: true, wake: make(chan struct{}, 1), done: make(chan struct{})}
			q.work()
			if got := sp.calls(); !reflect.DeepEqual(got, c.want) {
				t.Errorf("Kokoro calls\n got  %q\n want %q", got, c.want)
			}
			var messages []int
			for _, made := range q.clips {
				messages = append(messages, made.message)
			}
			if !reflect.DeepEqual(messages, c.messages) {
				t.Errorf("messages of the clips %v, want %v", messages, c.messages)
			}
		})
	}
}

// TestSaveScreenAudio gives a finished queue three clips, "a" of message 0 and
// "b" and "c" of message 1, and checks which of them Replay gets.
func TestSaveScreenAudio(t *testing.T) {
	const runID = "t_20261229T000000_0001"
	const whole, own = runID + ".wav", runID + "_screen.wav"
	for _, c := range []struct {
		name       string
		rates      []uint32 // of the three clips; 0 for a clip that is gone
		finalTexts []int
		turnAudio  string
		want       string // the file name
		samples    string // of the new file
		wantErr    bool
		blocked    bool // nothing can be written under the name of the new file
	}{
		{"the last message", []uint32{24000, 24000, 24000}, []int{1}, whole, own, "bbcc", false, false},
		{"two texts of one message", []uint32{24000, 24000, 24000}, []int{0, 1}, whole, whole, "", false, false},
		{"no clip of the last message", []uint32{24000, 24000, 24000}, []int{2}, whole, "", "", false, false},
		{"only the first clip cannot be joined", []uint32{16000, 24000, 24000}, []int{1}, runID + "_0.wav", own, "bbcc", false, false},
		{"no two clips can be joined", []uint32{8000, 16000, 24000}, []int{1}, runID + "_0.wav", own, "bb", true, false},
		{"all clips, but they cannot be joined", []uint32{8000, 16000, 24000}, []int{0, 1}, runID + "_0.wav", own, "aa", true, false},
		{"the clips are gone", []uint32{24000, 0, 0}, []int{1}, whole, "", "", true, false},
		{"nothing can be written", []uint32{24000, 24000, 24000}, []int{1}, whole, "", "", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, &recSpeaker{})
			dir := filepath.Join(e.cfg.DataDir, "audio")
			q := &ttsQueue{s: e.s, runID: runID}
			for i, rate := range c.rates {
				made := clip{min(i, 1), filepath.Join(dir, runID+"_"+strconv.Itoa(i)+".wav")}
				q.clips = append(q.clips, made)
				if rate == 0 {
					continue
				}
				if err := writeSamples(made.path, rate, []byte(strings.Repeat(string(rune('a'+i)), 2))); err != nil {
					t.Fatal(err)
				}
			}
			if c.blocked {
				if err := os.Mkdir(filepath.Join(dir, own), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			name, err := q.saveScreenAudio(c.finalTexts, c.turnAudio)
			if name != c.want || (err != nil) != c.wantErr {
				t.Errorf("got %q, %v; want %q, an error: %v", name, err, c.want, c.wantErr)
			}
			got, err := audio.ReadWAV(filepath.Join(dir, own))
			if c.want != own {
				if !errors.Is(err, os.ErrNotExist) && !c.blocked {
					t.Errorf("%s was made: %v", own, err)
				}
			} else if err != nil || string(got.Data) != c.samples {
				t.Errorf("samples %q, %v; want %q", got.Data, err, c.samples)
			}
			if half, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(half) > 0 {
				t.Errorf("left behind: %v", half)
			}
			// The app may still be playing the clips.
			for i, rate := range c.rates {
				if _, err := os.Stat(q.clips[i].path); rate > 0 && err != nil {
					t.Errorf("clip %d is gone: %v", i, err)
				}
			}
		})
	}
}

// Kokoro fails on the final message, after the line before the tool call: the
// turn has audio, but Replay has nothing to play (R38e).
func TestStreamScreenAudioAfterTTSFailure(t *testing.T) {
	e := streamEnv(t, &failOnce{failAt: 1}, "claude-stream-screen-tool.jsonl")
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	runID, _ := m["runId"].(string)
	_, frames, _ := readSSE(t, eventsURL(e, runID), nil)
	if len(frames) == 0 {
		t.Fatal("no events")
	}
	r := frames[len(frames)-1].ev.Result
	if r == nil || r.Audio != runID+".wav" || r.ScreenAudio != "" || r.ScreenSpoken == "" || !strings.HasPrefix(r.Note, "audio cut short") {
		t.Errorf("result %+v", r)
	}
}

// Kokoro makes the first clip of the final message and fails on the next one:
// Replay gets the clip that was made, without the line before it.
func TestStreamScreenAudioCutShort(t *testing.T) {
	first, second := "<spoken>Let me look.</spoken>", "<spoken>Two of forty tests fail. Their names are on screen.</spoken>"
	e := streamEnv(t, &failOnce{failAt: 2}, "claude-stream-text.jsonl")
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", streamOf(t, [][]string{{first}, {second}}, map[string]any{"type": "result", "subtype": "success", "result": second, "session_id": "s"}))
	t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0.05") // one sentence for each clip
	r := streamResult(t, e)
	if r.Segments != 2 || r.ScreenAudio == "" || r.ScreenAudio == r.Audio || !strings.HasPrefix(r.Note, "audio cut short") || strings.Contains(r.Note, "Replay") {
		t.Fatalf("result %+v", r)
	}
	if got := recSaid(t, e, r.ScreenAudio); got != "Two of forty tests fail." {
		t.Errorf("%s says %q", r.ScreenAudio, got)
	}
}

// The final message comes in two texts, each with a voice block: Replay has both.
func TestStreamScreenAudioOfTwoTexts(t *testing.T) {
	e := streamEnv(t, &recSpeaker{}, "claude-stream-text.jsonl")
	last := "<spoken>The names are on screen.</spoken><screen>[failed] 2 tests</screen>"
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", streamOf(t, [][]string{{"<spoken>Let me look.</spoken>"}, {"<spoken>Two tests fail.</spoken>", last}},
		map[string]any{"type": "result", "subtype": "success", "result": last, "session_id": "s"}))
	r := streamResult(t, e)
	if r.Segments != 3 || r.ScreenSpoken != "Two tests fail. The names are on screen." {
		t.Fatalf("result %+v", r)
	}
	if got := recSaid(t, e, r.ScreenAudio); got != r.ScreenSpoken {
		t.Errorf("%s says %q", r.ScreenAudio, got)
	}
}

// The Replay file cannot be written: the turn ends well, and its note says so.
func TestStreamScreenAudioNotWritten(t *testing.T) {
	e := streamEnv(t, &recSpeaker{}, "claude-stream-screen-tool.jsonl")
	ts := e.s.reg.add()
	if err := os.Mkdir(filepath.Join(e.cfg.DataDir, "audio", ts.id+"_screen.wav"), 0o700); err != nil {
		t.Fatal(err)
	}
	repo, _ := e.cfg.Repo("ernie")
	resp, _, err := e.s.runTurn(context.Background(), repo, turnInput{repo: repo.ID, text: "x", stream: true}, ts.id, ts, func() {})
	if err != nil || resp.ScreenAudio != "" || resp.AudioURL != "/audio/"+ts.id+".wav" || resp.Note != "no audio for Replay" {
		t.Errorf("answer %+v, %v", resp, err)
	}
	if evs, _ := turnlog.Recent(e.cfg.DataDir, repo.ID, 1); len(evs) != 1 || evs[0].Result == nil || evs[0].Result.Note != resp.Note || evs[0].Result.ScreenAudio != "" {
		t.Errorf("log %+v", evs)
	}
}

// streamResult runs a stream turn and returns the result in its last event.
func streamResult(t *testing.T, e *env) agui.TurnResult {
	t.Helper()
	_, m := postStream(t, e, map[string]string{"repo": "ernie", "text": "x"}, nil, nil)
	runID, _ := m["runId"].(string)
	_, frames, _ := readSSE(t, eventsURL(e, runID), nil)
	if len(frames) == 0 || frames[len(frames)-1].ev.Result == nil {
		t.Fatalf("events %v", types(frames))
	}
	return *frames[len(frames)-1].ev.Result
}
