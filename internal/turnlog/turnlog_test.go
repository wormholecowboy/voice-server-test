package turnlog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
)

func finished(repo, run, session string) agui.Event {
	return agui.Event{Type: agui.RunFinished, ThreadID: repo, RunID: run,
		Result: &agui.TurnResult{SessionID: session, Transcript: "q " + run, Reply: "a", Audio: run + ".wav",
			MS: agui.Timings{Convert: 1, STT: 2, Claude: 3, TTS: 4, Total: 10}, SessionCostUSD: 0.03}}
}

func failed(repo, run string) agui.Event {
	return agui.Event{Type: agui.RunError, Message: "whisper-cli exited 1", Code: "stt",
		Metadata: &agui.ErrorMetadata{ThreadID: repo, RunID: run, MS: agui.Timings{Convert: 1, Total: 1}}}
}

func TestAppendAndRecentNewestFirst(t *testing.T) {
	d := t.TempDir()
	for _, ev := range []agui.Event{finished("ernie", "t1", "s1"), failed("ernie", "t2"), finished("ernie", "t3", "s1")} {
		if err := Append(d, "ernie", ev); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Recent(d, "ernie", 50)
	if err != nil || len(got) != 3 {
		t.Fatalf("got %d, %v", len(got), err)
	}
	if got[0].RunID != "t3" || got[1].Metadata.RunID != "t2" || got[2].RunID != "t1" {
		t.Errorf("order: %+v", got)
	}
	if got, _ := Recent(d, "ernie", 2); len(got) != 2 {
		t.Errorf("n=2 gave %d", len(got))
	}
	if got, err := Recent(d, "missing", 5); err != nil || len(got) != 0 {
		t.Errorf("missing repo: %v %v", got, err)
	}
}

func TestLastSessionSkipsErrors(t *testing.T) {
	d := t.TempDir()
	Append(d, "ernie", finished("ernie", "t1", "s1"))
	Append(d, "ernie", failed("ernie", "t2"))
	if s, _ := LastSession(d, "ernie"); s != "s1" {
		t.Errorf("session = %q", s)
	}
	if s, _ := LastSession(d, "other"); s != "" {
		t.Errorf("empty log session = %q", s)
	}
}

func TestCorruptLineSkipped(t *testing.T) {
	d := t.TempDir()
	Append(d, "ernie", finished("ernie", "t1", "s1"))
	f, _ := os.OpenFile(Path(d, "ernie"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("{not json\n\n[1,2]\n")
	f.Close()
	Append(d, "ernie", finished("ernie", "t2", "s2"))
	got, err := Recent(d, "ernie", 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %d, %v", len(got), err)
	}
	if s, _ := LastSession(d, "ernie"); s != "s2" {
		t.Errorf("session = %q", s)
	}
}

// A partial last line (a crash mid-write) must not swallow the next event.
func TestPartialLastLineKeepsNextEvent(t *testing.T) {
	d := t.TempDir()
	if err := Append(d, "ernie", finished("ernie", "t1", "s1")); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(Path(d, "ernie"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"type":"RUN_FINISHED","threadId":"ernie","result":{"sessionId":"cut`)
	f.Close()
	if s, _ := LastSession(d, "ernie"); s != "s1" {
		t.Errorf("session before the next append = %q", s)
	}
	if err := Append(d, "ernie", finished("ernie", "t2", "s2")); err != nil {
		t.Fatal(err)
	}
	got, err := Recent(d, "ernie", 10)
	if err != nil || len(got) != 2 || got[0].RunID != "t2" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if s, _ := LastSession(d, "ernie"); s != "s2" {
		t.Errorf("session = %q", s)
	}
	b, _ := os.ReadFile(Path(d, "ernie"))
	if lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"); len(lines) != 3 {
		t.Errorf("want 3 lines, got %q", lines)
	}
}

// An empty file gets no leading blank line; a file cut inside a multi-byte
// character gets a new line before the next event.
func TestAppendAfterEmptyAndCutRune(t *testing.T) {
	for _, c := range []struct{ name, before, wantStart string }{
		{"empty", "", `{"type":"RUN_FINISHED"`},
		{"cut rune", `{"reply":"caf` + "\xc3", `{"reply":"caf` + "\xc3\n" + `{"type":"RUN_FINISHED"`},
	} {
		d := t.TempDir()
		os.MkdirAll(filepath.Dir(Path(d, "ernie")), 0o700)
		if err := os.WriteFile(Path(d, "ernie"), []byte(c.before), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Append(d, "ernie", finished("ernie", "t1", "s1")); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(Path(d, "ernie"))
		if !strings.HasPrefix(string(b), c.wantStart) || !strings.HasSuffix(string(b), "}\n") {
			t.Errorf("%s: file %q", c.name, b)
		}
		if s, _ := LastSession(d, "ernie"); s != "s1" {
			t.Errorf("%s: session %q", c.name, s)
		}
	}
}

func TestSessionReset(t *testing.T) {
	d := t.TempDir()
	Append(d, "ernie", finished("ernie", "t1", "s1"))
	if err := ResetSession(d, "ernie"); err != nil {
		t.Fatal(err)
	}
	if s, _ := LastSession(d, "ernie"); s != "" {
		t.Errorf("after reset session = %q", s)
	}
	Append(d, "ernie", finished("ernie", "t2", "s2"))
	if s, _ := LastSession(d, "ernie"); s != "s2" {
		t.Errorf("after new turn session = %q", s)
	}
	// History includes the reset line, between the two turns, newest first.
	got, _ := Recent(d, "ernie", 10)
	if len(got) != 3 || got[0].RunID != "t2" || got[1].ResetThread() != "ernie" || got[2].RunID != "t1" {
		t.Errorf("recent = %+v", got)
	}
	// The reset line counts toward n.
	if got, _ := Recent(d, "ernie", 2); len(got) != 2 || got[1].ResetThread() != "ernie" {
		t.Errorf("recent n=2 = %+v", got)
	}
	// Another repo's reset line in this file is not shown.
	Append(d, "ernie", agui.NewSessionReset("other"))
	if got, _ := Recent(d, "ernie", 10); len(got) != 3 {
		t.Errorf("recent with other repo's reset = %d", len(got))
	}
}

func TestLineShape(t *testing.T) {
	d := t.TempDir()
	vol := -12.5
	ev := finished("ernie", "t_1", "s1")
	ev.Result.MaxVolumeDB = &vol
	ev.Usage = agui.TokenUsageList{{InputTokens: 10, OutputTokens: 5}}
	Append(d, "ernie", ev)
	Append(d, "ernie", failed("ernie", "t_2"))
	ResetSession(d, "ernie")
	data, _ := os.ReadFile(Path(d, "ernie"))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %d", len(lines))
	}
	var m map[string]any
	json.Unmarshal([]byte(lines[0]), &m)
	res := m["result"].(map[string]any)
	for _, k := range []string{"sessionId", "transcript", "reply", "audio", "ms", "sessionCostUsd", "note", "maxVolumeDb"} {
		if _, ok := res[k]; !ok {
			t.Errorf("RUN_FINISHED result lacks %s: %s", k, lines[0])
		}
	}
	for _, k := range []string{"type", "timestamp", "threadId", "runId", "usage"} {
		if _, ok := m[k]; !ok {
			t.Errorf("RUN_FINISHED lacks %s", k)
		}
	}
	if !strings.Contains(lines[0], `"usage":[{"inputTokens":10,"outputTokens":5}]`) {
		t.Errorf("usage is not a list: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"type":"RUN_ERROR"`) || !strings.Contains(lines[1], `"code":"stt"`) ||
		!strings.Contains(lines[1], `"metadata":{"threadId":"ernie","runId":"t_2"`) {
		t.Errorf("RUN_ERROR line: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"type":"CUSTOM"`) || !strings.Contains(lines[2], `"name":"voice.sessionReset","value":{"threadId":"ernie"}`) {
		t.Errorf("reset line: %s", lines[2])
	}
	// Round trip.
	var back agui.Event
	if err := json.Unmarshal([]byte(lines[0]), &back); err != nil || back.Result.SessionID != "s1" || *back.Result.MaxVolumeDB != -12.5 {
		t.Errorf("round trip: %+v %v", back, err)
	}
}

func TestNewTurnID(t *testing.T) {
	re := regexp.MustCompile(`^t_[0-9]{8}T[0-9]{6}_[0-9a-f]{4}$`)
	a, b := NewTurnID(), NewTurnID()
	if !re.MatchString(a) || a == b {
		t.Errorf("ids %q %q", a, b)
	}
}

// Lines from before screens existed have none of the new fields. They must
// still load, and "no screen" is how the app knows them (PRD W4).
func TestLinesFromBeforeScreensStillLoad(t *testing.T) {
	d := t.TempDir()
	lines := []string{
		`{"type":"RUN_FINISHED","timestamp":1766700000000,"threadId":"ernie","runId":"t_20251225T000000_0001",` +
			`"result":{"sessionId":"s1","transcript":"hi","reply":"The **answer**.","audio":"a.wav","ms":{"total":5},"sessionCostUsd":0.01,"note":"",` +
			`"spoken":"The answer.","segments":1,"spokenFallback":true,"toolCalls":["Read"]},"usage":[{"inputTokens":1,"outputTokens":2}]}`,
		`{"type":"RUN_FINISHED","timestamp":1766700000001,"threadId":"ernie","runId":"t_20251225T000000_0002",` +
			`"result":{"sessionId":"","transcript":"","reply":"I didn't catch that. Try again?","audio":"b.wav","ms":{"total":5},"sessionCostUsd":0,"note":"no speech; no audio: x",` +
			`"spoken":"I didn't catch that. Try again?","segments":0,"spokenFallback":false}}`,
		`{"type":"RUN_ERROR","timestamp":1766700000002,"message":"claude: timed out","code":"claude",` +
			`"metadata":{"threadId":"ernie","runId":"t_20251225T000000_0003","transcript":"hi","ms":{"total":5}}}`,
	}
	os.MkdirAll(filepath.Dir(Path(d, "ernie")), 0o700)
	os.WriteFile(Path(d, "ernie"), []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	got, err := Recent(d, "ernie", 10)
	if err != nil || len(got) != 3 {
		t.Fatalf("recent = %+v, %v", got, err)
	}
	failedTurn, silent, answered := got[0], got[1], got[2]
	if answered.Result.Reply != "The **answer**." || answered.Result.Screen != "" || answered.Result.ScreenFallback || answered.Result.Steps != nil || answered.NoSpeech() {
		t.Errorf("answered turn %+v", answered.Result)
	}
	if !silent.NoSpeech() || silent.Result.Screen != "" {
		t.Errorf("silent turn %+v", silent.Result)
	}
	if failedTurn.Metadata.Transcript != "hi" || failedTurn.Metadata.Steps != nil || failedTurn.Metadata.FollowUp || failedTurn.NoSpeech() {
		t.Errorf("failed turn %+v", failedTurn.Metadata)
	}
	// Written again, an old line gets no new field.
	for i, ev := range []agui.Event{answered, silent, failedTurn} {
		b, _ := json.Marshal(ev)
		if string(b) != lines[i] {
			t.Errorf("line %d\n was %s\n now %s", i, lines[i], b)
		}
	}
}

// Another note can follow "no speech", but not every note that holds the words is one.
func TestNoSpeech(t *testing.T) {
	for note, want := range map[string]bool{
		"no speech":                      true,
		"no speech; no audio: sidecar":   true,
		"no speechless":                  false,
		"no audio: no speech; no speech": false,
		"":                               false,
	} {
		ev := finished("ernie", "t1", "s1")
		ev.Result.Note = note
		if ev.NoSpeech() != want {
			t.Errorf("note %q: NoSpeech = %v", note, !want)
		}
	}
}

// A line written before Phase 3 has usage as one object. It must still
// load, or history and --resume would lose it (review P15).
func TestPhase1UsageObjectStillLoads(t *testing.T) {
	d := t.TempDir()
	old := `{"type":"RUN_FINISHED","timestamp":1765500000000,"threadId":"ernie","runId":"t_20251212T000000_abcd",` +
		`"result":{"sessionId":"sess-old","transcript":"hi","reply":"yo","audio":"t_20251212T000000_abcd.wav","ms":{"total":5},"sessionCostUsd":0.01,"note":""},` +
		`"usage":{"inputTokens":120,"outputTokens":30,"cachedInputTokens":1000}}`
	os.MkdirAll(filepath.Dir(Path(d, "ernie")), 0o700)
	os.WriteFile(Path(d, "ernie"), []byte(old+"\n"), 0o600)
	got, err := Recent(d, "ernie", 10)
	if err != nil || len(got) != 1 || len(got[0].Usage) != 1 || got[0].Usage[0].CachedInputTokens != 1000 {
		t.Fatalf("recent = %+v, %v", got, err)
	}
	if s, _ := LastSession(d, "ernie"); s != "sess-old" {
		t.Errorf("session = %q", s)
	}
	// A new line next to it writes a list.
	ev := finished("ernie", "t_2", "sess-new")
	ev.Usage = agui.TokenUsageList{{InputTokens: 1}}
	Append(d, "ernie", ev)
	data, _ := os.ReadFile(Path(d, "ernie"))
	if !strings.Contains(string(data), `"usage":[{"inputTokens":1,"outputTokens":0}]`) {
		t.Errorf("new line: %s", data)
	}
	if got, _ := Recent(d, "ernie", 10); len(got) != 2 {
		t.Errorf("recent = %d lines", len(got))
	}
}

// The server never writes such lines, but a damaged log can hold them.
func TestIsScreenOfDamagedLines(t *testing.T) {
	if IsScreen(agui.Event{Type: agui.RunFinished}) {
		t.Error("a finished turn with no result has nothing to show")
	}
	if !IsScreen(agui.Event{Type: agui.RunError, Message: "it broke"}) {
		t.Error("a failed turn with no metadata still has its message")
	}
}
