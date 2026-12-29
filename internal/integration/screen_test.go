//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/audio"
	"github.com/wormholecowboy/voice-server-test/internal/turnlog"
)

// TestTwoBlockTurns sends a reply with a voice block and a screen block
// through the real binary. The voice says only the voice block, the screen
// text has its own event, and no block tag gets out of the server.
func TestTwoBlockTurns(t *testing.T) {
	t.Parallel()
	s := newServer(t, opts{})
	s.start()
	noTags := func(t *testing.T, what, text string) {
		t.Helper()
		// Go's JSON writes < as \u003c.
		for _, tag := range []string{"spoken>", "screen>", `spoken\u003e`, `screen\u003e`} {
			if strings.Contains(text, tag) {
				t.Errorf("%s holds a block tag: %s", what, text)
			}
		}
	}

	s.run(t, "stream", func(t *testing.T) {
		s.setClaude(map[string]string{"STREAM_FILE": testdata("claude-stream-screen-tool.jsonl"), "STREAM_DELAY": "0.02", "SLEEP": "0.4"})
		id := s.startStream(map[string]string{"repo": "ernie", "text": "Do the tests pass?"}, nil)
		st := s.openEvents(id, "", nil)
		frames := st.rest(30 * time.Second)
		noTags(t, "the stream", st.rawText())

		var screen strings.Builder
		var clips, steps []string
		text := ""
		for _, f := range frames {
			switch {
			case f.is(agui.Custom, agui.Screen):
				var v agui.ScreenValue
				json.Unmarshal(f.ev.Value, &v)
				if v.MessageID != id+"_m1" {
					t.Errorf("screen text of message %q", v.MessageID)
				}
				screen.WriteString(v.Delta)
			case f.is(agui.Custom, agui.Audio):
				var v agui.AudioValue
				json.Unmarshal(f.ev.Value, &v)
				clips = append(clips, v.Text)
			case f.is(agui.Custom, agui.Step):
				var v agui.StepValue
				json.Unmarshal(f.ev.Value, &v)
				steps = append(steps, v.Text)
			}
			text += f.ev.Delta
		}
		wantScreen := "[failed] 2 of 40 tests fail\n\n## Facts\n- ✓ `TestJoin` fails\n- ✓ `TestCut` fails\n\n## Next\nFix `TestJoin` first."
		if got := strings.TrimSpace(screen.String()); got != wantScreen {
			t.Errorf("screen %q", got)
		}
		wantSpoken := "Let me run the tests first. Two of forty tests fail. Their names are on screen."
		if got := strings.Join(clips, " "); got != wantSpoken {
			t.Errorf("clips say %q", got)
		}
		if want := []string{"Run the tests", "Reading wav.go"}; !reflect.DeepEqual(steps, want) {
			t.Errorf("steps %q", steps)
		}
		ev, _ := lastEvent(t, s, "ernie")
		if ev.Type != agui.RunFinished || ev.Result == nil || ev.Result.Spoken != wantSpoken || ev.Result.Reply != "" || ev.Result.SpokenFallback {
			t.Errorf("log line %+v", ev.Result)
		}
		// The deltas are the tool arguments only: no text outside the blocks.
		if strings.Contains(text, "TestJoin") || strings.Contains(text, "forty") {
			t.Errorf("block text sent as message text: %q", text)
		}
	})

	s.run(t, "stream with no tags", func(t *testing.T) {
		recorded, err := os.ReadFile(testdata("claude-stream-noscreen.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		untagged := filepath.Join(t.TempDir(), "stream.jsonl")
		if err := os.WriteFile(untagged, regexp.MustCompile(`</?spoken>`).ReplaceAll(recorded, nil), 0o600); err != nil {
			t.Fatal(err)
		}
		s.setClaude(map[string]string{"STREAM_FILE": untagged, "STREAM_DELAY": "0.02"})
		id := s.startStream(map[string]string{"repo": "ernie", "text": "What changed?"}, nil)
		s.openEvents(id, "", nil).rest(30 * time.Second)
		ev, _ := lastEvent(t, s, "ernie")
		if ev.Result == nil || !ev.Result.SpokenFallback || ev.Result.Spoken != "Nothing changed since yesterday. The last commit is 59ce2f6." || ev.Result.Segments < 1 {
			t.Errorf("log line %+v", ev.Result)
		}
	})

	s.run(t, "plain", func(t *testing.T) {
		s.setClaude(map[string]string{"RESULT": "<spoken>Two tests fail.</spoken><screen>[failed] 2 tests</screen> More text."})
		r := s.postTurn("", map[string]string{"repo": "ernie", "text": "Do the tests pass?"}, nil, nil)
		noTags(t, "the answer", string(r.body))
		if r.status != 200 || r.json(t)["reply"] != "More text." {
			t.Errorf("answer %d %s", r.status, r.body)
		}
		if ev, _ := lastEvent(t, s, "ernie"); ev.Result == nil || ev.Result.Spoken != "Two tests fail." || ev.Result.SpokenFallback {
			t.Errorf("log line %+v", ev.Result)
		}
		// Two forgotten tags: the voice still stops at the status.
		s.setClaude(map[string]string{"RESULT": "<spoken>Two tests fail. [failed] 2 tests - TestJoin - TestCut"})
		r = s.postTurn("", map[string]string{"repo": "ernie", "text": "Do the tests pass?"}, nil, nil)
		noTags(t, "the answer", string(r.body))
		if ev, _ := lastEvent(t, s, "ernie"); r.status != 200 || ev.Result == nil || ev.Result.Spoken != "Two tests fail." {
			t.Errorf("answer %d %s, log line %+v", r.status, r.body, ev.Result)
		}
	})
}

// TestScreenTurns checks where the screen goes at the end of a turn: into the
// log line, into the last event of a stream turn and into the answer of a plain
// one. All of it is still there after a restart.
func TestScreenTurns(t *testing.T) {
	t.Parallel()
	s := newServer(t, opts{})
	s.start()
	const repo = "ernie"
	question := map[string]string{"repo": repo, "text": "Do the tests pass?"}
	var logged []string // each turn's log line

	// streamTurn returns the log line of a stream turn that Claude answers with
	// a recording. The last event must be the same line.
	streamTurn := func(t *testing.T, recording string, audioFile []byte) agui.Event {
		t.Helper()
		s.setClaude(map[string]string{"STREAM_FILE": recording, "STREAM_DELAY": "0.01"})
		fields := question
		if audioFile != nil {
			fields = map[string]string{"repo": repo}
		}
		frames := s.openEvents(s.startStream(fields, audioFile), "", nil).rest(30 * time.Second)
		ev, line := lastEvent(t, s, repo)
		if len(frames) == 0 || frames[len(frames)-1].data != line {
			t.Errorf("last events %v, want the log line %s", types(frames), line)
		}
		logged = append(logged, line)
		return ev
	}
	// plainTurn returns the answer and the log line of a plain turn. The answer
	// must hold the fields of the line that the app reads.
	plainTurn := func(t *testing.T, recording string, audioFile []byte) (map[string]any, *agui.TurnResult) {
		t.Helper()
		s.setClaude(map[string]string{"RESULT_FILE": recording})
		fields := question
		if audioFile != nil {
			fields = map[string]string{"repo": repo}
		}
		r := s.postTurn("", fields, audioFile, nil)
		ev, line := lastEvent(t, s, repo)
		if r.status != 200 || ev.Result == nil {
			t.Fatalf("answer %d %s, log line %s", r.status, r.body, line)
		}
		logged = append(logged, line)
		answer := r.json(t)
		var event struct{ Result map[string]any }
		json.Unmarshal([]byte(line), &event)
		for _, field := range []string{"screen", "spoken", "reply", "screenAudio", "followUp"} {
			if answer[field] != event.Result[field] {
				t.Errorf("%s: answer %v, log line %v", field, answer[field], event.Result[field])
			}
		}
		return answer, ev.Result
	}
	wantResult := func(t *testing.T, mode string, got *agui.TurnResult, want agui.TurnResult) {
		t.Helper()
		if got == nil {
			t.Errorf("%s: no result", mode)
			return
		}
		picked := agui.TurnResult{Reply: got.Reply, Spoken: got.Spoken, SpokenFallback: got.SpokenFallback, Screen: got.Screen,
			ScreenFallback: got.ScreenFallback, ScreenSpoken: got.ScreenSpoken, Steps: got.Steps, FollowUp: got.FollowUp}
		if !reflect.DeepEqual(picked, want) {
			t.Errorf("%s: result\n%+v, want\n%+v", mode, picked, want)
		}
	}

	s.run(t, "two blocks", func(t *testing.T) {
		recording := testdata("claude-stream-screen-tool.jsonl")
		want := agui.TurnResult{
			Spoken:       "Two of forty tests fail. Their names are on screen.",
			ScreenSpoken: "Two of forty tests fail. Their names are on screen.",
			Screen:       "[failed] 2 of 40 tests fail\n\n## Facts\n- ✓ `TestJoin` fails\n- ✓ `TestCut` fails\n\n## Next\nFix `TestJoin` first.",
		}
		answer, result := plainTurn(t, recording, nil)
		wantResult(t, "plain", result, want)
		if answer["screen"] != want.Screen {
			t.Errorf("the answer's screen is %q", answer["screen"])
		}
		// Only a stream shows the messages before the last one and the tool calls.
		want.Spoken = "Let me run the tests first. " + want.Spoken
		want.Steps = []string{"Run the tests", "Reading wav.go"}
		wantResult(t, "stream", streamTurn(t, recording, nil).Result, want)
	})

	s.run(t, "no screen block", func(t *testing.T) {
		recording := testdata("claude-stream-noscreen.jsonl")
		want := agui.TurnResult{
			Reply:          "The last commit is `59ce2f6`. The work tree is clean.",
			Spoken:         "Nothing changed since yesterday.",
			ScreenSpoken:   "Nothing changed since yesterday.",
			Screen:         "[info]\nNothing changed since yesterday.\n\nThe last commit is `59ce2f6`. The work tree is clean.",
			ScreenFallback: true,
		}
		_, result := plainTurn(t, recording, nil)
		wantResult(t, "plain", result, want)
		wantResult(t, "stream", streamTurn(t, recording, nil).Result, want)
	})

	s.run(t, "failed turn", func(t *testing.T) {
		recorded, err := os.ReadFile(testdata("claude-stream-screen-tool.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		// Claude reports an error after it has worked.
		lines := strings.Split(strings.TrimSpace(string(recorded)), "\n")
		lines[len(lines)-1] = `{"type":"result","subtype":"success","is_error":true,"num_turns":3,"result":"Usage limit reached","session_id":"sess-fake-1"}`
		failing := filepath.Join(t.TempDir(), "stream.jsonl")
		if err := os.WriteFile(failing, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		ev := streamTurn(t, failing, nil)
		if ev.Type != agui.RunError || ev.Metadata == nil || !reflect.DeepEqual(ev.Metadata.Steps, []string{"Run the tests", "Reading wav.go"}) {
			t.Errorf("log line %+v %+v", ev, ev.Metadata)
		}
	})

	s.run(t, "silent memo", func(t *testing.T) {
		writeScript(t, filepath.Join(s.dir, "bin", "ffmpeg"), "FAKE_FFMPEG_MAX_VOLUME=-60.0 exec "+shQuote(testdata("bin", "ffmpeg"))+" \"$@\"\n")
		runs := len(s.claudeRuns())
		recording := testdata("claude-stream-screen.jsonl") // claude would send a screen
		want := agui.TurnResult{Reply: "I didn't catch that. Try again?", Spoken: "I didn't catch that. Try again?"}
		answer, result := plainTurn(t, recording, memo)
		wantResult(t, "plain", result, want)
		if screen, has := answer["screen"]; has {
			t.Errorf("the answer has the screen %q", screen)
		}
		wantResult(t, "stream", streamTurn(t, recording, memo).Result, want)
		if got := len(s.claudeRuns()); got != runs {
			t.Errorf("claude ran %d times for a silent memo", got-runs)
		}
	})

	// The tool for Gate A reads the log that the server wrote.
	s.run(t, "the shape check", func(t *testing.T) {
		if len(logged) == 0 {
			t.Skip("needs the turns of the other subtests")
		}
		if len(logged) != 7 {
			t.Fatalf("%d turns are in the log: this needs all 7 turns of the other subtests", len(logged))
		}
		cmd := exec.Command(goTool(), "run", "./tools/screencheck", s.dataDir, repo)
		cmd.Dir = repoRoot
		report, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, report)
		}
		for _, part := range []string{"SHAPE: NOT DONE. 2 of 4 are good", "1 failed turn(s)", "Said before the answer: Let me run the tests first.\n",
			"\n    | [failed] 2 of 40 tests fail\n", "BAD: no <screen> block\n"} {
			if !strings.Contains(string(report), part) {
				t.Errorf("no %q in\n%s", part, report)
			}
		}
	})

	s.run(t, "after a restart", func(t *testing.T) {
		if len(logged) == 0 {
			t.Skip("needs the turns of the other subtests")
		}
		s.signal(syscall.SIGTERM)
		s.waitExit(30 * time.Second)
		s.start()
		var history []json.RawMessage
		r := s.get("/api/history?repo="+repo, nil)
		if err := json.Unmarshal(r.body, &history); err != nil || len(history) != len(logged) {
			t.Fatalf("history %d %v: %d lines, want %d", r.status, err, len(history), len(logged))
		}
		for i, line := range history { // newest first
			if want := logged[len(logged)-1-i]; string(line) != want {
				t.Errorf("history line %d is %s, want %s", i, line, want)
			}
		}
	})
}

// TestScreenAudio checks the file that Replay plays: the voice of the final
// message, without the lines before tool calls. The Kokoro fake writes the text
// of a clip as its samples, so the test can read what a file says.
func TestScreenAudio(t *testing.T) {
	t.Parallel()
	const beforeTool, answer = "Let me run the tests first.", "Two of forty tests fail. Their names are on screen."
	withTool := testdata("claude-stream-screen-tool.jsonl")
	question := map[string]string{"repo": "ernie", "text": "Do the tests pass?"}

	// said is the text in an audio file, one string for each clip in it.
	said := func(t *testing.T, s *instance, name string) []string {
		t.Helper()
		r := s.get("/audio/"+name, nil)
		if r.status != 200 {
			t.Errorf("GET /audio/%s: %d", name, r.status)
			return nil
		}
		copied := filepath.Join(t.TempDir(), "copied.wav")
		if err := os.WriteFile(copied, r.body, 0o600); err != nil {
			t.Fatal(err)
		}
		wav, err := audio.ReadWAV(copied)
		if err != nil {
			t.Fatal(err)
		}
		const clipBytes = 4800 // see fake_tts.sh
		var clips []string
		for data := wav.Data; len(data) >= clipBytes; data = data[clipBytes:] {
			clips = append(clips, strings.TrimRight(string(data[:clipBytes]), "\x00"))
		}
		return clips
	}
	delay := "0.02" // between the lines of a stream
	turn := func(t *testing.T, s *instance, mode, recording string, audioFile []byte) *agui.TurnResult {
		t.Helper()
		s.setClaude(map[string]string{"STREAM_FILE": recording, "STREAM_DELAY": delay, "RESULT_FILE": recording})
		fields := question
		if audioFile != nil {
			fields = map[string]string{"repo": "ernie"}
		}
		var shown any // screenAudio, as the app gets it
		if mode == "plain" {
			shown = s.postTurn("", fields, audioFile, nil).json(t)["screenAudio"]
		} else {
			s.openEvents(s.startStream(fields, audioFile), "", nil).rest(30 * time.Second)
		}
		ev, line := lastEvent(t, s, "ernie")
		if ev.Result == nil {
			t.Fatalf("%s: log line %s", mode, line)
		}
		if mode == "plain" && shown != ev.Result.ScreenAudio && !(shown == nil && ev.Result.ScreenAudio == "") {
			t.Errorf("the answer has the screen audio %v, the log line %q", shown, ev.Result.ScreenAudio)
		}
		return ev.Result
	}
	// wantReplay checks the screen audio and that the turn has nothing to say about it.
	wantReplay := func(t *testing.T, s *instance, mode string, result *agui.TurnResult, want string) {
		t.Helper()
		if got := strings.Join(said(t, s, result.ScreenAudio), " "); got != want || got != result.ScreenSpoken {
			t.Errorf("%s: %s says %q, want %q (screenSpoken %q)", mode, result.ScreenAudio, got, want, result.ScreenSpoken)
		}
		if result.Note != "" {
			t.Errorf("%s: note %q", mode, result.Note)
		}
	}

	s := newServer(t, opts{tts: []string{"FAKE_TTS_SAY_TEXT=1"}})
	s.start()
	s.run(t, "a line before a tool", func(t *testing.T) {
		result := turn(t, s, "stream", withTool, nil)
		wantReplay(t, s, "stream", result, answer)
		if got := strings.Join(said(t, s, result.Audio), " "); got != beforeTool+" "+answer {
			t.Errorf("the audio of the turn says %q", got)
		}
		result = turn(t, s, "plain", withTool, nil)
		wantReplay(t, s, "plain", result, answer)
		if result.ScreenAudio != result.Audio {
			t.Errorf("plain: screen audio %q, audio %q", result.ScreenAudio, result.Audio)
		}
	})

	s.run(t, "only the answer", func(t *testing.T) {
		before := len(s.glob("audio/*_screen.wav"))
		result := turn(t, s, "stream", testdata("claude-stream-screen.jsonl"), nil)
		wantReplay(t, s, "stream", result, "The server listens on port 8080. The details are on screen.")
		if result.ScreenAudio != result.Audio || len(s.glob("audio/*_screen.wav")) != before {
			t.Errorf("screen audio %q, audio %q, files %v: want one file", result.ScreenAudio, result.Audio, s.glob("audio/*"))
		}
	})

	s.run(t, "fallback voice", func(t *testing.T) {
		recorded, err := os.ReadFile(withTool)
		if err != nil {
			t.Fatal(err)
		}
		// The answer loses its voice block. The line before the tool keeps its own.
		text := string(recorded)
		for _, piece := range []string{"<spoken>Two of forty tests fail. ", "Their names are on screen.</spoken>\\n"} {
			if strings.Count(text, piece) != 3 {
				t.Fatalf("the recording has %q %d times", piece, strings.Count(text, piece))
			}
			text = strings.ReplaceAll(text, piece, "")
		}
		noVoice := filepath.Join(t.TempDir(), "stream.jsonl")
		if err := os.WriteFile(noVoice, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, mode := range []string{"stream", "plain"} {
			result := turn(t, s, mode, noVoice, nil)
			wantReplay(t, s, mode, result, "2 of 40 tests fail.")
			if !result.SpokenFallback {
				t.Errorf("%s: not the fallback voice", mode)
			}
		}
	})

	s.run(t, "silent memo", func(t *testing.T) {
		writeScript(t, filepath.Join(s.dir, "bin", "ffmpeg"), "FAKE_FFMPEG_MAX_VOLUME=-60.0 exec "+shQuote(testdata("bin", "ffmpeg"))+" \"$@\"\n")
		for _, mode := range []string{"stream", "plain"} {
			if result := turn(t, s, mode, withTool, memo); result.ScreenAudio != "" || result.Audio == "" {
				t.Errorf("%s: screen audio %q, audio %q", mode, result.ScreenAudio, result.Audio)
			}
		}
	})

	// No two clips can be joined. The first clip of the answer must stay, also
	// after a restart. The delay gives each sentence a clip of its own.
	delay = "0.1"
	s = newServer(t, opts{tts: []string{"FAKE_TTS_SAY_TEXT=1", "FAKE_TTS_NEW_RATES=1"}})
	s.start()
	s.run(t, "failed join", func(t *testing.T) {
		result := turn(t, s, "stream", withTool, nil)
		if result.Segments != 3 || !strings.Contains(result.Note, "Replay has only the first part of the voice") {
			t.Errorf("result %+v", result)
		}
		s.signal(syscall.SIGTERM)
		s.waitExit(30 * time.Second)
		s.start()
		if got := said(t, s, result.ScreenAudio); !reflect.DeepEqual(got, []string{"Two of forty tests fail."}) || !strings.HasSuffix(result.ScreenAudio, "_screen.wav") {
			t.Errorf("%s says %q", result.ScreenAudio, got)
		}
		if got := said(t, s, result.Audio); !reflect.DeepEqual(got, []string{beforeTool}) {
			t.Errorf("%s says %q", result.Audio, got)
		}
	})
}

// TestScreensQuery asks for the lines of a log that the main tab shows. Between
// the screens stand lines of every other kind, more of them than of screens.
func TestScreensQuery(t *testing.T) {
	t.Parallel()
	s := newServer(t, opts{repos: []string{"ernie", "second", "damaged", "broken"}})
	s.start()
	write := func(t *testing.T, repo string, events ...agui.Event) {
		t.Helper()
		for _, ev := range events {
			if err := turnlog.Append(s.dataDir, repo, ev); err != nil {
				t.Fatal(err)
			}
		}
	}
	ended := func(clientID string, result agui.TurnResult) agui.Event {
		result.ClientID, result.SessionID = clientID, "sess-1"
		return agui.Event{Type: agui.RunFinished, ThreadID: "ernie", RunID: turnlog.NewTurnID(), Result: &result}
	}
	failed := func(clientID, stage string, followUp bool) agui.Event {
		return agui.Event{Type: agui.RunError, Message: "it broke", Code: stage,
			Metadata: &agui.ErrorMetadata{ThreadID: "ernie", RunID: turnlog.NewTurnID(), ClientID: clientID, FollowUp: followUp}}
	}
	notScreens := func(repo string) []agui.Event {
		return []agui.Event{
			agui.NewSessionReset(repo),
			ended("silent", agui.TurnResult{Reply: "I didn't catch that. Try again?", Note: agui.NoteNoSpeech + "; no audio: x"}),
			ended("follow-up", agui.TurnResult{Spoken: "Port 8080.", FollowUp: true}),
			failed("failed follow-up", "claude", true),
		}
	}
	others := []string{"error:failed follow-up", "finished:follow-up", "finished:silent", agui.Custom} // newest first
	const screens, repeats = 60, 3                                                                     // the newest 50 screens stand in 650 lines, more than any query reads
	var newestFirst []string
	for i := range screens {
		id := strconv.Itoa(i)
		kinds := []struct {
			line string
			ev   agui.Event
		}{
			{"finished:" + id, ended(id, agui.TurnResult{Spoken: "Done.", Screen: "[done] It works"})},
			{"finished:" + id, ended(id, agui.TurnResult{Reply: "An answer from before screens existed."})},
			{"finished:" + id, ended(id, agui.TurnResult{Spoken: "Done.", Screen: "[info]\nDone.", ScreenFallback: true, Note: "no audio: x"})},
			{"error:" + id, failed(id, "claude", false)},
			{"error:" + id, failed(id, "stt", false)},
		}
		kind := kinds[i%len(kinds)]
		write(t, "ernie", kind.ev)
		for range repeats {
			write(t, "ernie", notScreens("ernie")...)
		}
		newestFirst = append([]string{kind.line}, newestFirst...)
	}
	query := func(t *testing.T, query string) []string {
		t.Helper()
		var evs []agui.Event
		r := s.get("/api/history?"+query, nil)
		if err := json.Unmarshal(r.body, &evs); err != nil || r.status != 200 || evs == nil {
			t.Fatalf("%s: %d %.300s", query, r.status, r.body)
		}
		return historyIDs(evs)
	}
	want := func(t *testing.T, params string, lines []string) {
		t.Helper()
		if got := query(t, params); !slices.Equal(got, lines) {
			t.Errorf("%s: %d lines\n%v\nwant %d\n%v", params, len(got), got, len(lines), lines)
		}
	}

	s.run(t, "the newest screens", func(t *testing.T) {
		want(t, "repo=ernie&screens=1", newestFirst[:50])
		want(t, "repo=ernie&screens=1&n=500", newestFirst[:50])
		want(t, "repo=ernie&screens=1&n=3", newestFirst[:3])
	})
	s.run(t, "all lines", func(t *testing.T) {
		for _, params := range []string{"repo=ernie&n=13", "repo=ernie&n=13&screens=0"} {
			want(t, params, append(append(append(slices.Clone(others), others...), others...), newestFirst[0]))
		}
		if got := query(t, "repo=ernie&n=900"); len(got) != 500 {
			t.Errorf("%d lines", len(got))
		}
	})
	s.run(t, "no screens", func(t *testing.T) {
		want(t, "repo=second&screens=1", []string{})
		write(t, "second", notScreens("second")...)
		want(t, "repo=second&screens=1", []string{})
		want(t, "repo=second", others)
	})
	s.run(t, "a damaged log", func(t *testing.T) {
		// A line that is too long does not hide the lines before it.
		write(t, "damaged", ended("good", agui.TurnResult{Screen: "[done] It works"}), ended("too long", agui.TurnResult{Reply: strings.Repeat("x", 5<<20)}))
		want(t, "repo=damaged", []string{"finished:good"})
		want(t, "repo=damaged&screens=1", []string{"finished:good"})
		// A log that cannot be read is an empty list, never null (Task 11 makes it an error).
		if err := os.Mkdir(turnlog.Path(s.dataDir, "broken"), 0o700); err != nil {
			t.Fatal(err)
		}
		want(t, "repo=broken", []string{})
		want(t, "repo=broken&screens=1", []string{})
	})
	s.run(t, "bad requests", func(t *testing.T) {
		wantJSON(t, s.get("/api/history?repo=nope&screens=1", nil), 404, `{"error":"unknown repo","stage":""}`)
		wantJSON(t, s.get("/api/history?repo=ernie&screens=1&n=0", nil), 400, `{"error":"n must be a positive number","stage":""}`)
	})
	// The lines above are made by hand. These come from real turns.
	s.run(t, "real turns", func(t *testing.T) {
		turn := func(clientID string, claude map[string]string, text string, memo []byte, status int) {
			t.Helper()
			s.setClaude(claude)
			fields := map[string]string{"repo": "ernie", "clientId": clientID}
			if text != "" {
				fields["text"] = text
			}
			if r := s.postTurn("", fields, memo, nil); r.status != status {
				t.Errorf("%s: %d %s", clientID, r.status, r.body)
			}
		}
		turn("answer", map[string]string{"RESULT_FILE": testdata("claude-stream-screen.jsonl")}, "Which port?", nil, 200)
		turn("broken", map[string]string{"MODE": "error"}, "Which port?", nil, 502)
		writeScript(t, filepath.Join(s.dir, "bin", "ffmpeg"), "FAKE_FFMPEG_MAX_VOLUME=-60.0 exec "+shQuote(testdata("bin", "ffmpeg"))+" \"$@\"\n")
		turn("quiet", nil, "", memo, 200)
		want(t, "repo=ernie&n=3", []string{"finished:quiet", "error:broken", "finished:answer"})
		want(t, "repo=ernie&screens=1&n=3", []string{"error:broken", "finished:answer", newestFirst[0]})
		var evs []agui.Event
		json.Unmarshal(s.get("/api/history?repo=ernie&screens=1&n=2", nil).body, &evs)
		if len(evs) != 2 || evs[1].Result == nil || !strings.HasPrefix(evs[1].Result.Screen, "[info] It listens on port 8080\n") {
			t.Errorf("the lines have lost their screen: %+v", evs)
		}
	})
}
