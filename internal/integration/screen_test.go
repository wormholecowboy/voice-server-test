//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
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
