//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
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
