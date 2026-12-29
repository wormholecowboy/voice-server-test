//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
)

// The golden files are what the real server sent for one plain and two
// stream turns, with volatile fields made fixed. tools/webtest/run.mjs feeds
// them into web/app.js (the files of the second stream turn, screen.sse,
// screen-accepted.json and history-screens.json, from two-channels Task 11 on); TestGolden records them again and compares, so a
// format change on either side fails a test until they are refreshed:
//
//	go test -tags integration -count=1 ./internal/integration/ -run TestGolden -update

// goldenEntry is one recorded request in manifest.json.
type goldenEntry struct {
	Method      string `json:"method"`
	Path        string `json:"path"`
	Status      int    `json:"status"`
	ContentType string `json:"contentType,omitempty"`
	File        string `json:"file,omitempty"` // the body; none for an empty one
}

func goldenDir() string { return filepath.Join(repoRoot, "tools", "webtest", "golden") }

// Normalising: every runId becomes t_20260101T000000_000N in order of first
// appearance, every timestamp one fixed time, every "ms" timing 1 (the keys
// stay: which stages ran is part of the format), the temp folder and the
// listen address fixed strings, and a keep-alive ": ping" comment (sent
// every 15 s, invisible to the app) is dropped. clientIds are fixed by the
// recording.
var (
	runIDRe     = regexp.MustCompile(`t_[0-9]{8}T[0-9]{6}_[0-9a-f]{4}`)
	timestampRe = regexp.MustCompile(`"timestamp":[0-9]+`)
	msRe        = regexp.MustCompile(`"ms":\{[^{}]*\}`)
	msValueRe   = regexp.MustCompile(`:[0-9]+`)
	pingRe      = regexp.MustCompile(`(?m)^: ping\n\n`)
)

type normaliser struct {
	ids  map[string]string
	repl *strings.Replacer
}

func newNormaliser(s *instance) *normaliser {
	return &normaliser{ids: map[string]string{}, repl: strings.NewReplacer(s.dir, "/tmp/voiceserver", s.addr, "127.0.0.1:8089")}
}

func (n *normaliser) apply(s string) string {
	s = n.repl.Replace(s)
	s = pingRe.ReplaceAllString(s, "")
	s = runIDRe.ReplaceAllStringFunc(s, func(id string) string {
		if v, ok := n.ids[id]; ok {
			return v
		}
		v := fmt.Sprintf("t_20260101T000000_%04d", len(n.ids)+1)
		n.ids[id] = v
		return v
	})
	s = timestampRe.ReplaceAllString(s, `"timestamp":1767225600000`)
	return msRe.ReplaceAllStringFunc(s, func(m string) string { return msValueRe.ReplaceAllString(m, ":1") })
}

// recordGolden runs the scripted session on the real binary and returns the
// golden files by name, normalised, manifest.json included.
func recordGolden(t *testing.T) map[string][]byte {
	t.Helper()
	s := newServer(t, opts{repos: []string{"ernie", "second"}})
	s.start()

	type rec struct {
		entry goldenEntry
		body  []byte
	}
	var recs []rec
	add := func(file, method, path string, r response) {
		t.Helper()
		if file == "" && len(r.body) > 0 {
			t.Fatalf("%s %s: body %q not recorded", method, path, r.body)
		}
		recs = append(recs, rec{goldenEntry{method, path, r.status, r.header.Get("Content-Type"), file}, r.body})
	}
	add("info.json", "GET", "/api/info", s.get("/api/info", nil))
	add("repos.json", "GET", "/api/repos", s.get("/api/repos", nil))
	add("history-empty.json", "GET", "/api/history?repo=ernie&n=50", s.get("/api/history?repo=ernie&n=50", nil))

	// A sleep of 50 ms keeps "ms.claude" above 0.
	s.setClaude(map[string]string{"SLEEP": "0.05"})
	add("plain-turn.json", "POST", "/api/turn", s.postTurn("", map[string]string{"repo": "ernie", "clientId": "golden-plain"}, memo, nil))
	add("", "POST", "/api/repos/ernie/new-session", s.do(http.MethodPost, "/api/repos/ernie/new-session", nil, nil))

	// A stream turn is timed so the recording is the same every time: the
	// steps before claude are done when the events are opened 0.7 s in,
	// claude says nothing for 1.5 s, then a line every 0.2 s, far longer
	// than the fake Kokoro takes for a clip.
	streamTurn := func(name, claudeStream string) {
		t.Helper()
		s.setClaude(map[string]string{"STREAM_FILE": testdata(claudeStream), "STREAM_DELAY": "0.2", "SLEEP": "1.5"})
		r := s.postTurn("?stream=1", map[string]string{"repo": "ernie", "clientId": "golden-" + name}, memo, nil)
		add(name+"-accepted.json", "POST", "/api/turn?stream=1", r)
		if r.status != http.StatusAccepted {
			t.Fatalf("%s turn: %d %s", name, r.status, r.body)
		}
		runID, _ := r.json(t)["runId"].(string)
		time.Sleep(700 * time.Millisecond)
		path := "/api/turns/" + runID + "/events"
		st := s.openEvents(runID, "", nil)
		frames := st.rest(30 * time.Second)
		add(name+".sse", "GET", path, response{st.status, st.header, []byte(st.rawText())})
		checkScripted(t, frames)
		lastID := -1
		for _, f := range frames {
			lastID = max(lastID, f.id)
		}
		after := fmt.Sprintf("%s?after=%d", path, lastID)
		end := s.openEvents(runID, fmt.Sprintf("?after=%d", lastID), nil)
		add("", "GET", after, response{end.status, end.header, end.body})
	}
	streamTurn("stream", "claude-stream-tool.jsonl")
	add("history.json", "GET", "/api/history?repo=ernie&n=50", s.get("/api/history?repo=ernie&n=50", nil))
	// A reply with a voice block and a screen block, for the app of stage B. The
	// recordings above stay until its Task 11.
	streamTurn("screen", "claude-stream-screen-tool.jsonl")
	add("history-screens.json", "GET", "/api/history?repo=ernie&screens=1", s.get("/api/history?repo=ernie&screens=1", nil))

	n := newNormaliser(s)
	files := map[string][]byte{}
	var manifest []goldenEntry
	for _, rc := range recs {
		e := rc.entry
		e.Path = n.apply(e.Path)
		if e.File != "" {
			files[e.File] = []byte(n.apply(string(rc.body)))
		}
		manifest = append(manifest, e)
	}
	m, _ := json.MarshalIndent(manifest, "", "  ")
	files["manifest.json"] = append(m, '\n')
	return files
}

// checkScripted fails early, with a clear message, when the recorded stream
// is not the scripted one (a machine too slow for the timing above).
func checkScripted(t *testing.T, frames []frame) {
	t.Helper()
	if problem := scriptProblem(frames); problem != "" {
		t.Fatal(problem)
	}
}

// scriptProblem says how the frames differ from the script, "" when they do not.
func scriptProblem(frames []frame) string {
	ts := types(frames)
	clips := 0
	shown := false // the current message has sent a text delta or screen text, or has ended
	for i, f := range frames {
		if f.caughtUp() && (i == 0 || ts[i-1] != "STEP_STARTED:claude") {
			return fmt.Sprintf("voice.caughtUp came after %v, not right after STEP_STARTED claude: the recording ran slower than scripted", ts[:i])
		}
		switch f.ev.Type {
		case agui.TextMessageStart:
			shown = false
		case agui.TextMessageContent, agui.TextMessageEnd:
			shown = true
		}
		shown = shown || f.is(agui.Custom, agui.Screen)
		if f.is(agui.Custom, agui.Audio) {
			clips++
			// Each message's spoken part ends 0.2 s or more before its other
			// text or its screen starts, or before its end when it has none. A clip later
			// than that is a slow Kokoro fake.
			if shown {
				return fmt.Sprintf("voice.audio came after its message's text, screen or end, at %v: the recording ran slower than scripted", ts[:i+1])
			}
		}
	}
	if clips != 3 || len(frames) == 0 || frames[len(frames)-1].ev.Type != agui.RunFinished {
		return fmt.Sprintf("recorded %d clips (want 3), events %v", clips, ts)
	}
	return ""
}

// TestScriptProblem moves a clip behind the text that comes after it, as a slow
// Kokoro does.
func TestScriptProblem(t *testing.T) {
	event := func(typ, name string) frame { return frame{ev: agui.Event{Type: typ, Name: name}} }
	start, end, clip := event(agui.TextMessageStart, ""), event(agui.TextMessageEnd, ""), event(agui.Custom, agui.Audio)
	content, screen, last := event(agui.TextMessageContent, ""), event(agui.Custom, agui.Screen), event(agui.RunFinished, "")
	caughtUp, claude := event(agui.Custom, agui.CaughtUp), frame{ev: agui.Event{Type: agui.StepStarted, StepName: "claude"}}
	for _, c := range []struct {
		name   string
		frames []frame
		want   string // the start of the problem
	}{
		{"on time", []frame{start, clip, end, start, clip, clip, screen, content, end, last}, ""},
		{"after the text", []frame{start, clip, end, start, clip, content, clip, end, last}, "voice.audio came after"},
		{"after the screen", []frame{start, clip, end, start, clip, screen, clip, end, last}, "voice.audio came after"},
		{"after the end", []frame{start, clip, end, start, clip, end, clip, last}, "voice.audio came after"},
		{"a catch-up on time", []frame{claude, caughtUp, start, clip, end, start, clip, clip, end, last}, ""},
		{"a late catch-up", []frame{claude, start, caughtUp, clip, end, start, clip, clip, end, last}, "voice.caughtUp came after"},
		{"a catch-up first", []frame{caughtUp, start, clip, end, start, clip, clip, end, last}, "voice.caughtUp came after"},
		{"no end", []frame{start, clip, end, start, clip, clip, end}, "recorded 3 clips"},
		{"two clips", []frame{start, clip, end, start, clip, end, last}, "recorded 2 clips"},
	} {
		if got := scriptProblem(c.frames); (got == "") != (c.want == "") || !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestGolden(t *testing.T) {
	// Not parallel: the recording's timing should not compete with other tests.
	files := recordGolden(t)
	dir := goldenDir()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	if *update {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		old, _ := os.ReadDir(dir)
		for _, e := range old {
			if _, keep := files[e.Name()]; !keep {
				os.Remove(filepath.Join(dir, e.Name()))
			}
		}
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(dir, name), files[name], 0o644); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("wrote %d golden files to %s", len(names), dir)
		return
	}

	refresh := "if the change is meant, refresh with: go test -tags integration -count=1 ./internal/integration/ -run TestGolden -update"
	for _, name := range names {
		want, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("golden %s: %v (%s)", name, err, refresh)
			continue
		}
		if got := files[name]; !bytes.Equal(got, want) {
			t.Errorf("golden %s differs from what the server sends now:\n%s\n%s", name, firstDiff(string(want), string(got)), refresh)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if _, ok := files[e.Name()]; !ok {
			t.Errorf("golden %s is no longer recorded (%s)", e.Name(), refresh)
		}
	}
}

// firstDiff shows the first line that differs.
func firstDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < max(len(w), len(g)); i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			return fmt.Sprintf("line %d\n  golden: %s\n  now:    %s", i+1, wl, gl)
		}
	}
	return "(only line endings differ)"
}
