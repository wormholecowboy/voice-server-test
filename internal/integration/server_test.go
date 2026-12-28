//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agent"
	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/config"
	"github.com/wormholecowboy/voice-server-test/internal/server"
)

// fakeTranscript is what testdata/bin/whisper-cli hears in every memo.
const fakeTranscript = "What changed in the last commit?"

// fakeReply is the fake claude's plain (json) answer.
const fakeReply = "Fake reply about **the repo**."

var runIDPattern = regexp.MustCompile(`^t_[0-9]{8}T[0-9]{6}_[0-9a-f]{4}$`)

func msKeys(t *testing.T, ms any, want ...string) {
	t.Helper()
	m, ok := ms.(map[string]any)
	if !ok {
		t.Fatalf("ms is %T, not an object", ms)
	}
	var got []string
	for k, v := range m {
		got = append(got, k)
		if n, _ := v.(float64); n <= 0 {
			t.Errorf("ms.%s = %v, want above 0", k, v)
		}
	}
	if !sameSet(got, want) {
		t.Errorf("ms keys %v, want %v", got, want)
	}
}

func sameSet(a, b []string) bool {
	m := map[string]int{}
	for _, x := range a {
		m[x]++
	}
	for _, x := range b {
		m[x]--
	}
	for _, n := range m {
		if n != 0 {
			return false
		}
	}
	return true
}

func lastEvent(t *testing.T, s *instance, repo string) (agui.Event, string) {
	t.Helper()
	lines := s.logLines(repo)
	if len(lines) == 0 {
		t.Fatalf("no log lines for %s", repo)
	}
	l := lines[len(lines)-1]
	return decodeEvent(t, l), l
}

func lastRun(t *testing.T, s *instance) []string {
	t.Helper()
	runs := s.claudeRuns()
	if len(runs) == 0 {
		t.Fatal("claude never ran")
	}
	return runs[len(runs)-1]
}

// runWith returns the claude run whose prompt was text.
func runWith(t *testing.T, s *instance, text string) []string {
	t.Helper()
	for _, run := range s.claudeRuns() {
		if has(run, "STDIN:"+text) {
			return run
		}
	}
	t.Fatalf("no claude run with the prompt %q", text)
	return nil
}

func wantJSON(t *testing.T, r response, status int, want string) {
	t.Helper()
	if r.status != status {
		t.Errorf("status %d, want %d (body %s)", r.status, status, r.body)
	}
	var got, exp any
	if err := json.Unmarshal(r.body, &got); err != nil {
		t.Errorf("body is not JSON: %s", r.body)
		return
	}
	json.Unmarshal([]byte(want), &exp)
	if !reflect.DeepEqual(got, exp) {
		t.Errorf("body %s, want %s", bytes.TrimSpace(r.body), want)
	}
}

// TestServerScripted drives one server over real HTTP through every route.
// Subtests run in order and share the server and its log.
func TestServerScripted(t *testing.T) {
	t.Parallel()
	s := newServer(t, opts{repos: []string{"ernie", "second"}})
	s.start()
	if !strings.Contains(s.log(), "allowed_logins is empty") {
		t.Errorf("no warning about empty allowed_logins in the log:\n%s", s.log())
	}
	ids := map[string]string{} // clientId -> runId

	s.run(t, "info", func(t *testing.T) {
		r := s.get("/api/info", nil)
		want := (server.TurnBudget(config.DefaultTimeoutSeconds) + 30*time.Second).Milliseconds()
		wantJSON(t, r, 200, `{"turnTimeoutMs":`+strconv.FormatInt(want, 10)+`}`)
		if ct := r.header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type %q", ct)
		}
	})

	s.run(t, "repos", func(t *testing.T) {
		r := s.get("/api/repos", nil)
		wantJSON(t, r, 200, `[{"id":"ernie"},{"id":"second"}]`)
		if bytes.Contains(r.body, []byte(s.dir)) {
			t.Errorf("repos sends a local path: %s", r.body)
		}
	})

	s.run(t, "plain audio turn", func(t *testing.T) {
		r := s.postTurn("", map[string]string{"repo": "ernie", "clientId": "c-audio"}, memo, nil)
		if r.status != 200 {
			t.Fatalf("status %d: %s", r.status, r.body)
		}
		m := r.json(t)
		id, _ := m["runId"].(string)
		if !runIDPattern.MatchString(id) {
			t.Fatalf("runId %q", id)
		}
		ids["c-audio"] = id
		if m["transcript"] != fakeTranscript || m["reply"] != fakeReply || m["audioUrl"] != "/audio/"+id+".wav" {
			t.Errorf("answer %s", r.body)
		}
		if _, ok := m["note"]; ok {
			t.Errorf("note on a clean turn: %s", r.body)
		}
		msKeys(t, m["ms"], "convert", "loudness", "stt", "claude", "tts", "total")
		s.fetchWAV("/audio/" + id + ".wav")

		run := lastRun(t, s)
		if !has(run, "--output-format", "json") || !has(run, "--permission-mode", "acceptEdits") || resumeOf(run) != "" ||
			!has(run, "STDIN:"+fakeTranscript) {
			t.Errorf("claude args %q", run)
		}
		ev, _ := lastEvent(t, s, "ernie")
		if ev.Type != agui.RunFinished || ev.RunID != id || ev.ThreadID != "ernie" || ev.Result == nil ||
			ev.Result.ClientID != "c-audio" || ev.Result.SessionID != "sess-fake-1" || ev.Result.MaxVolumeDB == nil || *ev.Result.MaxVolumeDB != -12.3 {
			t.Errorf("log line %+v", ev)
		}
	})

	s.run(t, "plain text turn", func(t *testing.T) {
		r := s.postTurn("", map[string]string{"repo": "ernie", "clientId": "c-text", "text": "Say hi in one line."}, nil, nil)
		if r.status != 200 {
			t.Fatalf("status %d: %s", r.status, r.body)
		}
		m := r.json(t)
		ids["c-text"], _ = m["runId"].(string)
		if m["transcript"] != "Say hi in one line." || m["reply"] != fakeReply {
			t.Errorf("answer %s", r.body)
		}
		msKeys(t, m["ms"], "claude", "tts", "total")
		if run := lastRun(t, s); resumeOf(run) != "sess-fake-1" || !has(run, "STDIN:Say hi in one line.") {
			t.Errorf("second turn does not resume the first one's session: %q", run)
		}
	})

	var all []frame // the stream turn's frames, for the resume checks
	var runID string
	s.run(t, "stream turn", func(t *testing.T) {
		s.setClaude(map[string]string{"STREAM_FILE": testdata("claude-stream-tool.jsonl"), "STREAM_DELAY": "0.05", "SLEEP": "0.4"})
		defer s.setClaude(nil)
		runID = s.startStream(map[string]string{"repo": "ernie", "clientId": "c-stream"}, memo)
		ids["c-stream"] = runID
		st := s.openEvents(runID, "", nil)
		all = st.rest(30 * time.Second)
		raw := st.rawText()
		if !strings.HasPrefix(raw, "retry: 2000\n\n") {
			t.Errorf("stream starts %q", tail(raw, 40))
		}
		checkStreamFrames(t, all, runID)
		last := all[len(all)-1]
		if last.ev.Type != agui.RunFinished {
			t.Fatalf("last event %s", last.data)
		}
		// The log line is the last event, byte for byte.
		if _, line := lastEvent(t, s, "ernie"); line != last.data {
			t.Errorf("log line\n%s\nlast event\n%s", line, last.data)
		}

		res := last.ev.Result
		if res == nil {
			t.Fatalf("RUN_FINISHED without a result: %s", last.data)
		}
		var texts []string
		var segData int
		var fmtChunk []byte
		for _, f := range all {
			if !f.is(agui.Custom, agui.Audio) {
				continue
			}
			var v agui.AudioValue
			json.Unmarshal(f.ev.Value, &v)
			if v.URL != "/audio/"+runID+"_"+strconv.Itoa(v.Seq)+".wav" {
				t.Errorf("segment url %q", v.URL)
			}
			texts = append(texts, v.Text)
			w := s.fetchWAV(v.URL)
			segData += len(w.Data)
			fmtChunk = w.Fmt
		}
		if res.Spoken != strings.Join(texts, " ") || res.Segments != len(texts) || len(texts) < 2 {
			t.Errorf("result spoken %q, %d segments; clips said %q", res.Spoken, res.Segments, texts)
		}
		if !strings.HasPrefix(res.Spoken, "Let me check the config files. The server listens on port 8080.") {
			t.Errorf("spoken %q", res.Spoken)
		}
		if res.ClientID != "c-stream" || res.Transcript != fakeTranscript || res.Audio != runID+".wav" || res.SpokenFallback ||
			!reflect.DeepEqual(res.ToolCalls, []string{"Read"}) || res.SessionID != "sess-fake-1" ||
			res.Reply != "The config sets `listen` to `127.0.0.1:8080`. Tailscale Serve forwards HTTPS to it." {
			t.Errorf("result %+v", res)
		}
		if res.MS.FirstAudio <= 0 || res.MS.FirstAudio > res.MS.Total || res.MS.Claude <= 0 || res.MS.TTS <= 0 || len(last.ev.Usage) != 1 {
			t.Errorf("ms %+v usage %+v", res.MS, last.ev.Usage)
		}
		// P18: the joined file is the segments one after the other.
		joined := s.fetchWAV("/audio/" + res.Audio)
		if len(joined.Data) != segData || !bytes.Equal(joined.Fmt, fmtChunk) {
			t.Errorf("joined wav has %d data bytes, segments %d", len(joined.Data), segData)
		}
		run := lastRun(t, s)
		if !has(run, "--output-format", "stream-json", "--verbose", "--include-partial-messages") || resumeOf(run) != "sess-fake-1" {
			t.Errorf("claude args %q", run)
		}
	})

	s.run(t, "resume and 204", func(t *testing.T) {
		if len(all) == 0 {
			t.Skip("no stream turn")
		}
		var idFrames []frame
		for _, f := range all {
			if f.id >= 0 {
				idFrames = append(idFrames, f)
			}
		}
		lastID := idFrames[len(idFrames)-1].id
		k := lastID / 2
		check := func(name, query string, hdr map[string]string, from int) {
			t.Helper()
			st := s.openEvents(runID, query, hdr)
			if st.status != 200 {
				t.Fatalf("%s: status %d %s", name, st.status, st.body)
			}
			got := st.rest(10 * time.Second)
			want := idFrames[from+1:]
			if len(got) != len(want) {
				t.Fatalf("%s: %d frames, want %d: %v", name, len(got), len(want), types(got))
			}
			for i := range got {
				if got[i].id != want[i].id || got[i].data != want[i].data {
					t.Errorf("%s: frame %d is id %d %s, want id %d %s", name, i, got[i].id, got[i].data, want[i].id, want[i].data)
				}
			}
		}
		check("Last-Event-ID", "", map[string]string{"Last-Event-ID": strconv.Itoa(k)}, k)
		check("after", "?after="+strconv.Itoa(k), nil, k)
		check("header larger", "?after=1", map[string]string{"Last-Event-ID": strconv.Itoa(k)}, k)
		check("after larger", "?after="+strconv.Itoa(k), map[string]string{"Last-Event-ID": "1"}, k)
		check("from the start", "", nil, -1)
		for _, c := range []struct {
			query string
			hdr   map[string]string
		}{
			{"", map[string]string{"Last-Event-ID": strconv.Itoa(lastID)}},
			{"?after=" + strconv.Itoa(lastID), nil},
			{"?after=" + strconv.Itoa(lastID+5), nil},
		} {
			st := s.openEvents(runID, c.query, c.hdr)
			if st.status != http.StatusNoContent || len(st.body) != 0 {
				t.Errorf("after the end %q %v: %d %q, want 204", c.query, c.hdr, st.status, st.body)
			}
		}
		for _, id := range []string{"t_20000101T000000_beef", "nope"} {
			st := s.openEvents(id, "", nil)
			wantJSON(t, response{status: st.status, body: st.body}, 404, `{"error":"unknown or expired turn","stage":""}`)
		}
	})

	s.run(t, "history", func(t *testing.T) {
		r := s.get("/api/history?repo=ernie", nil)
		var evs []agui.Event
		if err := json.Unmarshal(r.body, &evs); err != nil || r.status != 200 {
			t.Fatalf("%d %s", r.status, r.body)
		}
		var got []string
		for _, ev := range evs {
			if ev.Type != agui.RunFinished || ev.Result == nil {
				t.Fatalf("history line %+v", ev)
			}
			got = append(got, ev.Result.ClientID+"="+ev.RunID)
		}
		want := []string{"c-stream=" + ids["c-stream"], "c-text=" + ids["c-text"], "c-audio=" + ids["c-audio"]}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("history %v, want newest first %v", got, want)
		}
		r = s.get("/api/history?repo=ernie&n=1", nil)
		if json.Unmarshal(r.body, &evs); len(evs) != 1 || evs[0].RunID != ids["c-stream"] {
			t.Errorf("n=1: %s", r.body)
		}
		if r := s.get("/api/history?repo=second", nil); r.status != 200 || string(bytes.TrimSpace(r.body)) != "[]" {
			t.Errorf("empty history: %d %s", r.status, r.body)
		}
		wantJSON(t, s.get("/api/history?repo=nope", nil), 404, `{"error":"unknown repo","stage":""}`)
		wantJSON(t, s.get("/api/history?repo=ernie&n=0", nil), 400, `{"error":"n must be a positive number","stage":""}`)
	})

	s.run(t, "busy repo 409", func(t *testing.T) {
		s.setClaude(map[string]string{"SLEEP": "2"})
		defer s.setClaude(nil)
		id := s.startStream(map[string]string{"repo": "ernie", "clientId": "c-busy", "text": "A slow one."}, nil)
		a := s.openEvents(id, "", nil)
		got := a.until(10*time.Second, func(f frame) bool { return f.is(agui.StepStarted, "") && f.ev.StepName == "claude" })
		k := got[len(got)-1].id

		busy := `{"error":"still working on the last message for this repo","stage":""}`
		wantJSON(t, s.postTurn("", map[string]string{"repo": "ernie", "text": "again"}, nil, nil), 409, busy)
		wantJSON(t, s.postTurn("?stream=1", map[string]string{"repo": "ernie", "text": "again"}, nil, nil), 409, busy)
		wantJSON(t, s.do(http.MethodPost, "/api/repos/ernie/new-session", nil, nil), 409, busy)

		// A reconnect mid-turn gets the events after its id, then caughtUp
		// (nothing new while claude sleeps), then the live events.
		b := s.openEvents(id, "", map[string]string{"Last-Event-ID": strconv.Itoa(k)})
		first, ok := b.next(5 * time.Second)
		var cu agui.CaughtUpValue
		json.Unmarshal(first.ev.Value, &cu)
		if !ok || !first.caughtUp() || first.id != -1 || cu.LastID != k {
			t.Errorf("reconnect starts with %+v, want voice.caughtUp with no id and lastId %d", first, k)
		}

		// Another repo has its own lock.
		if r := s.postTurn("", map[string]string{"repo": "second", "text": "other repo"}, nil, nil); r.status != 200 {
			t.Errorf("turn in another repo while ernie is busy: %d %s", r.status, r.body)
		}
		restA, restB := a.rest(20*time.Second), b.rest(20*time.Second)
		for _, fs := range [][]frame{restA, restB} {
			if len(fs) == 0 || !isEnd(fs[len(fs)-1]) {
				t.Fatalf("stream did not end with the turn: %v", types(fs))
			}
		}
		var liveA []frame
		for _, f := range restA {
			if f.id > k {
				liveA = append(liveA, f)
			}
		}
		if len(liveA) != len(restB) {
			t.Fatalf("reconnected stream has %d events, the first one %d after id %d", len(restB), len(liveA), k)
		}
		for i := range restB {
			if restB[i].id != liveA[i].id || restB[i].data != liveA[i].data {
				t.Errorf("event %d differs between the two connections", restB[i].id)
			}
		}
	})

	s.run(t, "new session", func(t *testing.T) {
		if run := runWith(t, s, "A slow one."); resumeOf(run) != "sess-fake-1" {
			t.Errorf("turn before the reset did not resume: %q", run)
		}
		r := s.do(http.MethodPost, "/api/repos/ernie/new-session", nil, nil)
		if r.status != http.StatusNoContent || len(r.body) != 0 {
			t.Fatalf("new-session: %d %q", r.status, r.body)
		}
		ev, _ := lastEvent(t, s, "ernie")
		if ev.ResetThread() != "ernie" || ev.Name != agui.SessionReset || ev.Timestamp == 0 {
			t.Errorf("last log line %+v, want voice.sessionReset", ev)
		}
		var evs []agui.Event
		json.Unmarshal(s.get("/api/history?repo=ernie&n=2", nil).body, &evs)
		if len(evs) != 2 || evs[0].ResetThread() != "ernie" || evs[1].Type != agui.RunFinished {
			t.Errorf("history after the reset: %+v", evs)
		}
		if r := s.postTurn("", map[string]string{"repo": "ernie", "text": "Fresh start."}, nil, nil); r.status != 200 {
			t.Fatalf("turn after reset: %d %s", r.status, r.body)
		}
		if run := lastRun(t, s); resumeOf(run) != "" {
			t.Errorf("turn after the reset resumed: %q", run)
		}
		wantJSON(t, s.do(http.MethodPost, "/api/repos/nope/new-session", nil, nil), 404, `{"error":"unknown repo","stage":""}`)
	})

	// Only a lost conversation runs a turn again (Task 3 review A4).
	s.run(t, "failed resume", func(t *testing.T) {
		defer s.setClaude(nil)
		turn := map[string]func() agui.Event{
			"plain": func() agui.Event {
				s.postTurn("", map[string]string{"repo": "ernie", "text": "Edit the file."}, nil, nil)
				ev, _ := lastEvent(t, s, "ernie")
				return ev
			},
			"stream": func() agui.Event {
				runID := s.startStream(map[string]string{"repo": "ernie", "text": "Edit the file."}, nil)
				frames := s.openEvents(runID, "", nil).rest(30 * time.Second)
				if len(frames) == 0 {
					t.Fatal("stream: no events")
				}
				return frames[len(frames)-1].ev
			},
		}
		for mode, runTurn := range turn {
			s.setClaude(map[string]string{"MODE": "error", "ERROR": "API Error: 529 overloaded", "STDERR": "tmux session work not found"})
			before := len(s.claudeRuns())
			if ev := runTurn(); ev.Type != agui.RunError || ev.Code != "claude" {
				t.Errorf("%s: another error gives %+v", mode, ev)
			}
			if runs := s.claudeRuns()[before:]; len(runs) != 1 || resumeOf(runs[0]) == "" {
				t.Errorf("%s: another error gives the runs %q, want one that resumes", mode, runs)
			}

			s.setClaude(map[string]string{"MODE": "resume_fail"})
			before = len(s.claudeRuns())
			if ev := runTurn(); ev.Type != agui.RunFinished || ev.Result == nil || ev.Result.Note != agent.NoteNewSession {
				t.Errorf("%s: a lost conversation gives %+v", mode, ev)
			}
			if runs := s.claudeRuns()[before:]; len(runs) != 2 || resumeOf(runs[0]) == "" || resumeOf(runs[1]) != "" {
				t.Errorf("%s: a lost conversation gives the runs %q, want a resume and a new one", mode, runs)
			}
		}
	})

	s.run(t, "cross-site", func(t *testing.T) {
		refused := `{"error":"cross-site request refused"}`
		before := len(s.logLines("ernie"))
		text := map[string]string{"repo": "ernie", "text": "From a page."}
		for _, hdr := range []map[string]string{
			{"Sec-Fetch-Site": "cross-site"},
			{"Sec-Fetch-Site": "same-site"},
			{"Origin": "https://evil.example"},
			{"Origin": "null"},
		} {
			wantJSON(t, s.postTurn("", text, nil, hdr), 403, refused)
			wantJSON(t, s.postTurn("?stream=1", text, nil, hdr), 403, refused)
			wantJSON(t, s.do(http.MethodPost, "/api/repos/ernie/new-session", nil, hdr), 403, refused)
		}
		if n := len(s.logLines("ernie")); n != before {
			t.Errorf("a refused request was logged: %d lines, had %d", n, before)
		}
		if r := s.get("/api/repos", map[string]string{"Sec-Fetch-Site": "cross-site"}); r.status != 200 {
			t.Errorf("cross-site GET: %d", r.status)
		}
		for _, hdr := range []map[string]string{
			nil, // curl and scripts send neither header
			{"Sec-Fetch-Site": "same-origin"},
			{"Sec-Fetch-Site": "none"},
			{"Origin": "http://" + s.addr},
		} {
			if r := s.postTurn("", text, nil, hdr); r.status != 200 {
				t.Errorf("same-site POST %v: %d %s", hdr, r.status, r.body)
			}
		}
		// This server has no allowed_logins, so a same-site POST through
		// Serve passes sameSite but meets the login check (review A1).
		// TestLoginCheck sends it with a login.
		wantJSON(t, s.postTurn("", text, nil, map[string]string{"Origin": "https://mini.tailnet.ts.net", "X-Forwarded-Host": "mini.tailnet.ts.net"}),
			403, `{"error":"not allowed: allowed_logins is empty on the server"}`)
		if _, err := exec.LookPath("curl"); err == nil {
			out, err := exec.Command("curl", "-s", "--max-time", "30", "--form-string", "repo=ernie",
				"--form-string", "text=From curl.", s.base+"/api/turn").Output()
			var m map[string]any
			if err != nil || json.Unmarshal(out, &m) != nil || m["transcript"] != "From curl." {
				t.Errorf("curl turn: %v %s", err, out)
			}
		}
	})

	// Runs last: it checks every turn that the subtests above made. With only
	// some of them (-run), it can fail for want of a plain, stream or resumed run.
	s.run(t, "system prompt of every turn", func(t *testing.T) {
		runs := s.claudeRuns()
		if len(runs) == 0 {
			t.Skip("no earlier subtest ran a turn")
		}
		var plain, stream, resumed int
		for i, run := range runs {
			if has(run, "--output-format", "stream-json") {
				stream++
			} else {
				plain++
			}
			if resumeOf(run) != "" {
				resumed++
			}
			if !has(run, "--system-prompt-snapshot", "off") || !has(run, "--append-system-prompt", agent.SystemPrompt) {
				t.Errorf("claude run %d does not get the new prompt: %q", i+1, run)
			}
			if has(run, "STDIN:[follow-up]") {
				t.Errorf("claude run %d is marked as a follow-up: %q", i+1, run)
			}
		}
		if plain == 0 || stream == 0 || resumed == 0 {
			t.Errorf("%d plain, %d stream and %d resumed runs, want some of each", plain, stream, resumed)
		}
	})
}

// checkStreamFrames checks a whole stream turn's frames: ids, order, the
// one voice.caughtUp, steps, the tool call and the text messages.
func checkStreamFrames(t *testing.T, all []frame, runID string) {
	t.Helper()
	if len(all) == 0 {
		t.Fatal("no events")
	}
	next, caught := 0, 0
	var ids []frame
	for i, f := range all {
		if f.ev.Type == "" || f.ev.Timestamp <= 0 {
			t.Errorf("event without type or timestamp: %s", f.data)
		}
		if f.caughtUp() {
			caught++
			var v agui.CaughtUpValue
			json.Unmarshal(f.ev.Value, &v)
			prev := -1
			if i > 0 {
				prev = all[i-1].id
			}
			if f.id != -1 || v.LastID != prev || i == len(all)-1 {
				t.Errorf("voice.caughtUp %+v at %d: want no id, lastId %d, not last", f, i, prev)
			}
			continue
		}
		if f.id != next {
			t.Fatalf("event %d has id %d, want %d", i, f.id, next)
		}
		next++
		ids = append(ids, f)
	}
	if caught != 1 {
		t.Errorf("%d voice.caughtUp events, want 1", caught)
	}
	if len(ids) == 0 {
		t.Fatal("no events with an id")
	}
	if ids[0].ev.Type != agui.RunStarted || ids[0].ev.ThreadID != "ernie" || ids[0].ev.RunID != runID {
		t.Errorf("first event %s", ids[0].data)
	}
	open := map[string]bool{}
	steps := []string{}
	texts := map[string]string{}
	var args, transcriptAt, firstText, toolStart, toolResult int
	transcriptAt, firstText, toolStart, toolResult = -1, -1, -1, -1
	var argText string
	stepTexts := 0
	for i, f := range ids {
		ev := f.ev
		switch ev.Type {
		case agui.StepStarted:
			if open[ev.StepName] {
				t.Errorf("step %s started twice", ev.StepName)
			}
			open[ev.StepName] = true
			steps = append(steps, ev.StepName)
		case agui.StepFinished:
			if !open[ev.StepName] {
				t.Errorf("step %s finished before it started", ev.StepName)
			}
			delete(open, ev.StepName)
		case agui.Custom:
			if ev.Name == agui.Step {
				var v agui.StepValue
				json.Unmarshal(ev.Value, &v)
				if v.ToolCallID != "toolu_01" || v.Text != "Reading config.json" || i == 0 || ids[i-1].ev.Type != agui.ToolCallEnd {
					t.Errorf("voice.step %s", f.data)
				}
				stepTexts++
			}
			if ev.Name == agui.Transcript {
				var v map[string]string
				json.Unmarshal(ev.Value, &v)
				if v["text"] != fakeTranscript {
					t.Errorf("transcript %s", ev.Value)
				}
				transcriptAt = i
			}
		case agui.TextMessageStart:
			if firstText < 0 {
				firstText = i
			}
			if ev.Role != "assistant" || !strings.HasPrefix(ev.MessageID, runID+"_m") {
				t.Errorf("text start %s", f.data)
			}
		case agui.TextMessageContent:
			if ev.Delta == "" {
				t.Errorf("empty delta %s", f.data)
			}
			texts[ev.MessageID] += ev.Delta
		case agui.ToolCallStart:
			toolStart = i
			if ev.ToolCallName != "Read" || ev.ToolCallID != "toolu_01" || ev.ParentMessageID != runID+"_m0" {
				t.Errorf("tool start %s", f.data)
			}
		case agui.ToolCallArgs:
			args++
			argText += ev.Delta
		case agui.ToolCallResult:
			toolResult = i
			if ev.ToolCallID != "toolu_01" || !strings.Contains(ev.Content, "listen") || ev.Role != "tool" {
				t.Errorf("tool result %s", f.data)
			}
		}
	}
	if len(open) > 0 {
		t.Errorf("steps never finished: %v", open)
	}
	if !sameSet(steps, []string{"convert", "loudness", "stt", "claude", "tts"}) {
		t.Errorf("steps %v", steps)
	}
	if transcriptAt < 0 || transcriptAt > firstText {
		t.Errorf("voice.transcript at %d, first text at %d", transcriptAt, firstText)
	}
	if toolStart < 0 || toolResult < toolStart || args != 2 || argText != `{"file_path": "/repo/config.json"}` {
		t.Errorf("tool call: start %d result %d, %d args %q", toolStart, toolResult, args, argText)
	}
	if got := strings.TrimSpace(texts[runID+"_m1"]); got != "The config sets `listen` to `127.0.0.1:8080`. Tailscale Serve forwards HTTPS to it." {
		t.Errorf("second message shows %q", got)
	}
	if texts[runID+"_m0"] != "" {
		t.Errorf("first message is only a spoken block, but sends the text %q", texts[runID+"_m0"])
	}
	if stepTexts != 1 {
		t.Errorf("%d voice.step events, want 1", stepTexts)
	}
}

// TestLoginCheck runs a server with allowed_logins set.
func TestLoginCheck(t *testing.T) {
	t.Parallel()
	s := newServer(t, opts{logins: []string{"brian@example.com"}})
	s.start()
	if strings.Contains(s.log(), "allowed_logins is empty") {
		t.Error("warned about empty allowed_logins although it is set")
	}
	me := map[string]string{"Tailscale-User-Login": " Brian@Example.COM "}
	notAllowed := `{"error":"not allowed"}`

	if r := s.get("/healthz", nil); r.status != 200 {
		t.Errorf("healthz without a login: %d", r.status)
	}
	for _, p := range []string{"/", "/api/info", "/api/repos", "/api/history?repo=ernie", "/audio/t_1.wav"} {
		wantJSON(t, s.get(p, nil), 403, notAllowed)
		wantJSON(t, s.get(p, map[string]string{"Tailscale-User-Login": "mallory@example.com"}), 403, notAllowed)
	}
	if r := s.get("/api/repos", me); r.status != 200 {
		t.Errorf("repos with the login: %d %s", r.status, r.body)
	}
	if r := s.get("/", me); r.status != 200 || !bytes.Contains(r.body, []byte("<html")) {
		t.Errorf("app with the login: %d", r.status)
	}
	text := map[string]string{"repo": "ernie", "text": "Who am I?"}
	wantJSON(t, s.postTurn("", text, nil, nil), 403, notAllowed)
	wantJSON(t, s.do(http.MethodPost, "/api/repos/ernie/new-session", nil, nil), 403, notAllowed)
	if n := len(s.logLines("ernie")); n != 0 {
		t.Errorf("refused requests wrote %d log lines", n)
	}
	if r := s.postTurn("", text, nil, me); r.status != 200 {
		t.Errorf("turn with the login: %d %s", r.status, r.body)
	}
	// The shape Tailscale Serve sends for the app's POST.
	serve := map[string]string{"Tailscale-User-Login": "brian@example.com", "Host": "mini.tailnet.ts.net",
		"Origin": "https://mini.tailnet.ts.net", "X-Forwarded-Host": "mini.tailnet.ts.net", "X-Forwarded-For": "100.64.0.7"}
	if r := s.postTurn("", text, nil, serve); r.status != 200 {
		t.Errorf("turn through Serve with the login: %d %s", r.status, r.body)
	}

	r := s.postTurn("?stream=1", text, nil, me)
	if r.status != 202 {
		t.Fatalf("stream turn with the login: %d %s", r.status, r.body)
	}
	id, _ := r.json(t)["runId"].(string)
	st := s.openEvents(id, "", nil)
	wantJSON(t, response{status: st.status, body: st.body}, 403, notAllowed)
	st = s.openEvents(id, "", me)
	if fs := st.rest(20 * time.Second); st.status != 200 || len(fs) == 0 || fs[len(fs)-1].ev.Type != agui.RunFinished {
		t.Errorf("events with the login: %d %v", st.status, types(fs))
	}

	log := s.log()
	for _, want := range []string{`refused login "(no login header)"`, `refused login "mallory@example.com"`} {
		if strings.Count(log, want) != 1 {
			t.Errorf("log has %q %d times, want once:\n%s", want, strings.Count(log, want), log)
		}
	}
}

// TestHostAndEmptyLoginCheck runs the real binary with no allowed_logins
// (security review S1 and S2): a rebinding Host and anything that came
// through Tailscale are refused, health and local requests are not.
func TestHostAndEmptyLoginCheck(t *testing.T) {
	t.Parallel()
	s := newServer(t, opts{})
	s.start()
	wantJSON(t, s.get("/api/repos", map[string]string{"Host": "rebind.evil.example:8090"}), 403, `{"error":"unknown host"}`)
	serve := map[string]string{"Tailscale-User-Login": "stranger@github"}
	for i := 0; i < 2; i++ {
		wantJSON(t, s.get("/api/repos", serve), 403, `{"error":"not allowed: allowed_logins is empty on the server"}`)
	}
	// Review A1: Serve with no identity header (a tagged device, a failed
	// WhoIs) is refused too.
	noID := map[string]string{"Host": "mini.tail1234.ts.net", "X-Forwarded-For": "100.64.0.7", "X-Forwarded-Host": "mini.tail1234.ts.net"}
	wantJSON(t, s.get("/api/repos", noID), 403, `{"error":"not allowed: allowed_logins is empty on the server"}`)
	// Review A5: a list in X-Forwarded-Host is refused.
	wantJSON(t, s.get("/api/repos", map[string]string{"X-Forwarded-Host": "rebind.evil.example,mini.tail1234.ts.net"}), 403, `{"error":"unknown host"}`)
	if r := s.get("/healthz", serve); r.status != 200 {
		t.Errorf("healthz through Serve: %d", r.status)
	}
	if r := s.get("/api/repos", nil); r.status != 200 {
		t.Errorf("local request: %d %s", r.status, r.body)
	}
	if n := strings.Count(s.log(), "refused a request not made straight from this machine"); n != 1 {
		t.Errorf("refusal logged %d times, want once:\n%s", n, s.log())
	}
}

// TestSigintDuringTurn stops the server while a stream turn and a plain
// turn are waiting on claude.
func TestSigintDuringTurn(t *testing.T) {
	t.Parallel()
	s := newServer(t, opts{repos: []string{"ernie", "second"}})
	s.start()
	s.setClaude(map[string]string{"SLEEP": "30"})

	id := s.startStream(map[string]string{"repo": "ernie", "clientId": "c-sig-stream"}, memo)
	st := s.openEvents(id, "", nil)
	st.until(10*time.Second, func(f frame) bool { return f.is(agui.StepStarted, "") && f.ev.StepName == "claude" })
	plain := make(chan response, 1)
	go func() {
		body, ct := turnForm(map[string]string{"repo": "second", "clientId": "c-sig-plain", "text": "Take your time."}, nil)
		req, _ := http.NewRequest(http.MethodPost, s.base+"/api/turn", body)
		req.Header.Set("Content-Type", ct)
		resp, err := s.client.Do(req)
		if err != nil {
			plain <- response{status: -1, body: []byte(err.Error())}
			return
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		buf.ReadFrom(resp.Body)
		plain <- response{status: resp.StatusCode, body: buf.Bytes()}
	}()
	eventually(t, 10*time.Second, "both claude runs to start", func() bool { return len(s.claudeRuns()) == 2 })

	s.signal(syscall.SIGINT)
	code, took := s.waitExit(75 * time.Second) // launchd's ExitTimeOut
	t.Logf("exited %d in %v", code, took.Round(time.Millisecond))
	// Wait (30 s) and Shutdown (30 s) have their own limits; the fake claude
	// ends at once on SIGINT, so neither is reached.
	if code != 0 || took > 30*time.Second {
		t.Errorf("exit %d after %v, want 0 well within 30 s", code, took)
	}
	log := s.log()
	if !strings.Contains(log, "shutting down: stopping running turns") || strings.Contains(log, "still running") ||
		strings.Contains(log, "shutdown:") {
		t.Errorf("shutdown log:\n%s", log)
	}

	fs := st.rest(10 * time.Second)
	if len(fs) == 0 || fs[len(fs)-1].ev.Type != agui.RunError {
		t.Fatalf("stream ended with %v, want RUN_ERROR", types(fs))
	}
	end := fs[len(fs)-1].ev
	if !strings.HasPrefix(end.Message, "server shutting down") || end.Code != "claude" || end.Metadata == nil ||
		end.Metadata.RunID != id || end.Metadata.ClientID != "c-sig-stream" || end.Metadata.Transcript != fakeTranscript {
		t.Errorf("stream RUN_ERROR %+v %+v", end, end.Metadata)
	}
	if ev, line := lastEvent(t, s, "ernie"); line != fs[len(fs)-1].data || ev.Type != agui.RunError {
		t.Errorf("ernie log line %s, want the stream's RUN_ERROR", line)
	}

	r := <-plain
	m := r.json(t)
	if msg, _ := m["error"].(string); r.status != http.StatusServiceUnavailable || !strings.HasPrefix(msg, "server shutting down") ||
		m["stage"] != "claude" || m["transcript"] != "Take your time." {
		t.Errorf("plain turn answer %d %s", r.status, r.body)
	}
	ev, _ := lastEvent(t, s, "second")
	if ev.Type != agui.RunError || ev.Metadata == nil || ev.Metadata.RunID != m["runId"] || ev.Metadata.ClientID != "c-sig-plain" {
		t.Errorf("second log line %+v", ev)
	}
}

// TestRealFFmpeg runs audio turns through the real ffmpeg, when there is one.
func TestRealFFmpeg(t *testing.T) {
	t.Parallel()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg on PATH")
	}
	if out, err := exec.Command(ff, "-version").Output(); err != nil || bytes.Contains(out, []byte("fake")) {
		t.Skip("ffmpeg on PATH is not a real one")
	}
	s := newServer(t, opts{ffmpeg: ff})
	makeMemo := func(name, src string) []byte {
		p := filepath.Join(s.dir, name)
		out, err := exec.Command(ff, "-nostdin", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", src,
			"-t", "1", "-c:a", "aac", p).CombinedOutput()
		if err != nil {
			t.Fatalf("make %s: %v %s", name, err, out)
		}
		b, _ := os.ReadFile(p)
		return b
	}
	tone := makeMemo("tone.m4a", "sine=frequency=440:sample_rate=48000")
	silence := makeMemo("silence.m4a", "anullsrc=r=48000:cl=mono")
	s.start()

	r := s.postTurn("", map[string]string{"repo": "ernie"}, tone, nil)
	if r.status != 200 || r.json(t)["transcript"] != fakeTranscript {
		t.Fatalf("tone: %d %s", r.status, r.body)
	}
	msKeys(t, r.json(t)["ms"], "convert", "loudness", "stt", "claude", "tts", "total")
	ev, _ := lastEvent(t, s, "ernie")
	if ev.Result == nil {
		t.Fatalf("tone: last log line %+v", ev)
	}
	if v := ev.Result.MaxVolumeDB; v == nil || *v < -30 || *v > 0 {
		t.Errorf("tone max volume %v", v)
	}

	runs := len(s.claudeRuns())
	r = s.postTurn("", map[string]string{"repo": "ernie"}, silence, nil)
	m := r.json(t)
	if u, _ := m["audioUrl"].(string); r.status != 200 || m["reply"] != server.NoSpeechReply || m["note"] != agui.NoteNoSpeech || u == "" {
		t.Errorf("silence: %d %s", r.status, r.body)
	}
	msKeys(t, m["ms"], "convert", "loudness", "tts", "total")
	if len(s.claudeRuns()) != runs {
		t.Error("a silent memo ran claude")
	}

	id := s.startStream(map[string]string{"repo": "ernie"}, silence)
	fs := s.openEvents(id, "", nil).rest(20 * time.Second)
	var clips, said int
	for _, f := range fs {
		if f.is(agui.Custom, agui.Audio) {
			clips++
		}
		if f.ev.Type == agui.TextMessageContent && f.ev.Delta == server.NoSpeechReply {
			said++
		}
	}
	if clips != 1 || said != 1 || fs[len(fs)-1].ev.Type != agui.RunFinished {
		t.Errorf("silent stream turn: %d clips, %d texts, %v", clips, said, types(fs))
	}

	r = s.postTurn("", map[string]string{"repo": "ernie", "clientId": "c-garbage"}, []byte("not audio at all"), nil)
	if m := r.json(t); r.status != 422 || m["stage"] != "convert" || m["runId"] == nil {
		t.Errorf("garbage upload: %d %s", r.status, r.body)
	}
	if ev, _ := lastEvent(t, s, "ernie"); ev.Type != agui.RunError || ev.Code != "convert" || ev.Metadata == nil || ev.Metadata.ClientID != "c-garbage" {
		t.Errorf("garbage upload log line %+v", ev)
	}
}
