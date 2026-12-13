//go:build integration

package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
)

// streamScript writes a stream-json file for the fake claude: one text block
// whose spoken part is the given sentences, one delta each, then display.
func streamScript(t *testing.T, path, session string, sentences []string, display string) {
	t.Helper()
	ev := func(e map[string]any) map[string]any {
		return map[string]any{"type": "stream_event", "event": e, "session_id": session, "parent_tool_use_id": nil}
	}
	delta := func(text string) map[string]any {
		return ev(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": text}})
	}
	full := "<spoken>" + strings.Join(sentences, " ") + "</spoken>\n\n" + display
	lines := []any{
		map[string]any{"type": "system", "subtype": "init", "session_id": session},
		ev(map[string]any{"type": "message_start", "message": map[string]any{"id": "msg_1", "role": "assistant", "content": []any{}}}),
		ev(map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}}),
	}
	for i, s := range sentences {
		if i == 0 {
			s = "<spoken>" + s
		}
		lines = append(lines, delta(s+" "))
	}
	lines = append(lines, delta("</spoken>\n\n"+display),
		map[string]any{"type": "assistant", "message": map[string]any{"id": "msg_1", "role": "assistant",
			"content": []any{map[string]any{"type": "text", "text": full}}}, "parent_tool_use_id": nil, "session_id": session},
		ev(map[string]any{"type": "content_block_stop", "index": 0}),
		ev(map[string]any{"type": "message_stop"}),
		map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": full, "session_id": session,
			"total_cost_usd": 0.01, "usage": map[string]any{"input_tokens": 10, "output_tokens": 5}})
	var b strings.Builder
	for _, l := range lines {
		j, _ := json.Marshal(l)
		b.Write(j)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (s *instance) glob(pattern string) []string {
	m, _ := filepath.Glob(filepath.Join(s.dataDir, pattern))
	return m
}

func (s *instance) history(repo string) []agui.Event {
	s.t.Helper()
	r := s.get("/api/history?repo="+repo, nil)
	var evs []agui.Event
	if r.status != 200 || json.Unmarshal(r.body, &evs) != nil {
		s.t.Fatalf("history: %d %s", r.status, r.body)
	}
	return evs
}

func historyIDs(evs []agui.Event) []string {
	var out []string
	for _, ev := range evs {
		switch {
		case ev.Type == agui.RunFinished && ev.Result != nil:
			out = append(out, "finished:"+ev.Result.ClientID)
		case ev.Type == agui.RunError && ev.Metadata != nil:
			out = append(out, "error:"+ev.Metadata.ClientID)
		default:
			out = append(out, ev.Type)
		}
	}
	return out
}

// TestCrashRestart kills the server with SIGKILL in the middle of a spoken
// reply and starts it again on the same data dir.
func TestCrashRestart(t *testing.T) {
	t.Parallel()
	crashAndRestart(t, syscall.SIGKILL)
}

// TestTermRestart is the control: SIGTERM lets the turn end as a RUN_ERROR.
func TestTermRestart(t *testing.T) {
	t.Parallel()
	crashAndRestart(t, syscall.SIGTERM)
}

func crashAndRestart(t *testing.T, sig syscall.Signal) {
	s := newServer(t, opts{})
	good, slow := filepath.Join(s.dir, "good.jsonl"), filepath.Join(s.dir, "slow.jsonl")
	streamScript(t, good, "sess-good", []string{"The first run went fine today.", "It has two spoken sentences."}, "All good.")
	var long []string
	for _, w := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight"} {
		long = append(long, "This is spoken sentence number "+w+".")
	}
	streamScript(t, slow, "sess-killed", long, "Never finished.")
	s.start()

	// A finished stream turn: its segments stay for TurnKeep (10 minutes)
	// next to the joined file.
	s.setClaude(map[string]string{"STREAM_FILE": good, "STREAM_DELAY": "0.05"})
	a := s.startStream(map[string]string{"repo": "ernie", "clientId": "c-good"}, memo)
	fa := s.openEvents(a, "", nil).rest(20 * time.Second)
	if len(fa) == 0 || fa[len(fa)-1].ev.Type != agui.RunFinished || fa[len(fa)-1].ev.Result == nil || fa[len(fa)-1].ev.Result.SessionID != "sess-good" {
		t.Fatalf("first turn: %v", types(fa))
	}
	segsA := s.glob("audio/" + a + "_*.wav")
	if len(segsA) != 2 || !s.exists("audio/"+a+".wav") {
		t.Fatalf("first turn's audio: segments %v, joined %v", segsA, s.exists("audio/"+a+".wav"))
	}

	// A slow turn, stopped after its second clip.
	s.setClaude(map[string]string{"STREAM_FILE": slow, "STREAM_DELAY": "0.3"})
	k := s.startStream(map[string]string{"repo": "ernie", "clientId": "c-killed"}, memo)
	st := s.openEvents(k, "", nil)
	clips := 0
	st.until(20*time.Second, func(f frame) bool {
		if f.is(agui.Custom, agui.Audio) {
			clips++
		}
		return clips == 2
	})
	if s.exists("audio/" + k + ".wav") {
		t.Fatal("the slow turn is already joined; it was not stopped mid-reply")
	}
	if !s.exists("tmp/" + k + ".wav") {
		t.Errorf("the converted memo is not in tmp/ while claude runs: %v", s.glob("tmp/*"))
	}

	var uploadDone chan struct{}
	var pw *io.PipeWriter
	if sig == syscall.SIGKILL {
		// An upload still coming in when the server dies leaves tmp/upload-*.
		var pr *io.PipeReader
		pr, pw = io.Pipe()
		uploadDone = make(chan struct{})
		go func() {
			defer close(uploadDone)
			req, _ := http.NewRequest(http.MethodPost, s.base+"/api/turn", pr)
			req.Header.Set("Content-Type", "multipart/form-data; boundary=itb")
			if resp, err := s.client.Do(req); err == nil {
				resp.Body.Close()
				t.Errorf("the cut upload got an answer: %d", resp.StatusCode)
			}
		}()
		go pw.Write([]byte("--itb\r\nContent-Disposition: form-data; name=\"repo\"\r\n\r\nernie\r\n--itb\r\n" +
			"Content-Disposition: form-data; name=\"audio\"; filename=\"turn.m4a\"\r\n\r\nthe first bytes of a memo"))
		eventually(t, 5*time.Second, "the upload to reach tmp/", func() bool { return len(s.glob("tmp/upload-*")) == 1 })
	}

	before := len(s.logLines("ernie"))
	if sig == syscall.SIGKILL {
		s.crash()
		pw.CloseWithError(io.ErrUnexpectedEOF)
		<-uploadDone
	} else {
		s.signal(sig)
		if code, took := s.waitExit(75 * time.Second); code != 0 || took > 30*time.Second {
			t.Errorf("SIGTERM: exit %d after %v", code, took)
		}
	}
	rest := st.rest(10 * time.Second)
	lines := s.logLines("ernie")
	segsK := s.glob("audio/" + k + "_*.wav")
	if len(segsK) < 2 {
		t.Fatalf("the stopped turn left %v, want at least 2 segments", segsK)
	}
	if sig == syscall.SIGKILL {
		if len(rest) > 0 && isEnd(rest[len(rest)-1]) {
			t.Errorf("a killed server ended the stream with %s", rest[len(rest)-1].data)
		}
		if len(lines) != before {
			t.Errorf("a killed turn wrote a log line: %v", lines[before:])
		}
		if len(s.glob("tmp/*")) != 2 {
			t.Errorf("tmp/ after the kill: %v, want the converted memo and the cut upload", s.glob("tmp/*"))
		}
		// A crash in the middle of a write (power loss, a full disk) can
		// leave a partial last line; the next start must cope with it.
		f, err := os.OpenFile(filepath.Join(s.dataDir, "logs", "ernie.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(`{"type":"RUN_FINISHED","timestamp":1765600000000,"threadId":"ernie","runId":"t_20261213T000000_dead","result":{"sessionId":"sess-partial","transcr`)
		f.Close()
	} else {
		if len(rest) == 0 || rest[len(rest)-1].ev.Type != agui.RunError {
			t.Fatalf("SIGTERM: stream ended with %v, want RUN_ERROR", types(rest))
		}
		end := rest[len(rest)-1].ev
		if len(lines) != before+1 || lines[before] != rest[len(rest)-1].data || !strings.HasPrefix(end.Message, "server shutting down") {
			t.Errorf("SIGTERM: log lines %v, stream end %s", lines[before:], rest[len(rest)-1].data)
		}
		if n := len(s.glob("tmp/*")); n != 0 {
			t.Errorf("SIGTERM left tmp/ %v", s.glob("tmp/*"))
		}
	}

	// Start again on the same data dir.
	s.start()
	if left := s.glob("tmp/*"); len(left) != 0 {
		t.Errorf("startup left tmp/ %v", left)
	}
	for _, f := range segsA {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("startup kept %s, whose joined file exists", filepath.Base(f))
		}
	}
	if !s.exists("audio/" + a + ".wav") {
		t.Error("startup removed a joined reply that history plays")
	}
	// Prepare keeps segments that have no joined file: after a failed join,
	// history plays segment 0. The stopped turn's segments are such files.
	if got := s.glob("audio/" + k + "_*.wav"); len(got) != len(segsK) {
		t.Errorf("stopped turn's segments after startup: %v, had %v", got, segsK)
	}

	want := []string{"finished:c-good"}
	if sig == syscall.SIGTERM {
		want = []string{"error:c-killed", "finished:c-good"}
	}
	if got := historyIDs(s.history("ernie")); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("history after restart %v, want %v", got, want)
	}
	if sig == syscall.SIGKILL && !strings.Contains(s.log(), "turnlog: ernie line 2 skipped: not an event") {
		t.Errorf("the partial line was not reported as skipped:\n%s", s.log())
	}
	for _, id := range []string{k, a} {
		st := s.openEvents(id, "", nil)
		wantJSON(t, response{status: st.status, body: st.body}, 404, `{"error":"unknown or expired turn","stage":""}`)
	}

	// Not locked, and the next turn resumes the last good session.
	s.setClaude(map[string]string{"SESSION": "sess-after"})
	r := s.postTurn("", map[string]string{"repo": "ernie", "clientId": "c-after", "text": "Are you back?"}, nil, nil)
	if r.status != 200 {
		t.Fatalf("first turn after restart: %d %s", r.status, r.body)
	}
	if run := lastRun(t, s); resumeOf(run) != "sess-good" {
		t.Errorf("first turn after restart resumed %q, want sess-good", resumeOf(run))
	}
	if got := historyIDs(s.history("ernie")); len(got) == 0 || got[0] != "finished:c-after" {
		t.Errorf("history after the new turn %v, want finished:c-after first", got)
	}
	if r := s.postTurn("", map[string]string{"repo": "ernie", "text": "And again?"}, nil, nil); r.status != 200 {
		t.Fatalf("second turn after restart: %d %s", r.status, r.body)
	}
	if run := lastRun(t, s); resumeOf(run) != "sess-after" {
		t.Errorf("second turn after restart resumed %q, want sess-after", resumeOf(run))
	}
	s.setClaude(map[string]string{"STREAM_FILE": good, "STREAM_DELAY": "0.05"})
	id := s.startStream(map[string]string{"repo": "ernie", "clientId": "c-stream-after"}, memo)
	if fs := s.openEvents(id, "", nil).rest(20 * time.Second); len(fs) == 0 || fs[len(fs)-1].ev.Type != agui.RunFinished {
		t.Errorf("stream turn after restart: %v", types(fs))
	}
}
