package tts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/stage"
)

var fakeSidecar, _ = filepath.Abs("../../testdata/bin/fake_tts.sh")

func newFake(t *testing.T) *Sidecar {
	t.Helper()
	s := New(Config{UV: fakeSidecar, WorkDir: t.TempDir(), Model: "m", Voices: "v", Voice: "af_heart", Speed: 1,
		ReadyTimeout: 2 * time.Second, RequestTimeout: 2 * time.Second})
	t.Cleanup(func() { s.Close() })
	return s
}

func TestReadyAndSpeak(t *testing.T) {
	s := newFake(t)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "a.wav")
	secs, err := s.Speak(context.Background(), `He said "hi" and left.`, out)
	if err != nil || secs != 0.5 {
		t.Fatalf("secs %v, err %v", secs, err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal(err)
	}
	// A second request on the same process.
	out2 := filepath.Join(t.TempDir(), "b.wav")
	if _, err := s.Speak(context.Background(), "again", out2); err != nil {
		t.Fatal(err)
	}
}

func TestSpeakStartsLazily(t *testing.T) {
	s := newFake(t)
	if _, err := s.Speak(context.Background(), "hello", filepath.Join(t.TempDir(), "a.wav")); err != nil {
		t.Fatal(err)
	}
}

func TestCrashRestartsOnce(t *testing.T) {
	crash := filepath.Join(t.TempDir(), "crash")
	os.WriteFile(crash, nil, 0o600)
	t.Setenv("FAKE_TTS_CRASH_FILE", crash)
	s := newFake(t)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "a.wav")
	if _, err := s.Speak(context.Background(), "hello", out); err != nil {
		t.Fatalf("after restart: %v", err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal(err)
	}
}

func TestNotReadyTimesOut(t *testing.T) {
	t.Setenv("FAKE_TTS_NO_READY", "1")
	s := New(Config{UV: fakeSidecar, WorkDir: t.TempDir(), ReadyTimeout: 300 * time.Millisecond})
	defer s.Close()
	start := time.Now()
	err := s.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not ready") || stage.Of(err) != stage.TTS {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("took %s", time.Since(start))
	}
}

func TestKokoroErrorNotRetried(t *testing.T) {
	t.Setenv("FAKE_TTS_FAIL", "unknown voice")
	s := newFake(t)
	_, err := s.Speak(context.Background(), "hello", filepath.Join(t.TempDir(), "a.wav"))
	if err == nil || !strings.Contains(err.Error(), "unknown voice") || stage.Of(err) != stage.TTS {
		t.Fatalf("err = %v", err)
	}
}

func TestMissingUV(t *testing.T) {
	s := New(Config{UV: "/nonexistent/uv", WorkDir: t.TempDir()})
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("want error")
	}
}

func TestArgs(t *testing.T) {
	got := strings.Join(Config{Model: "/m.onnx", Voices: "/v.bin"}.Args(), " ")
	if got != "run --project tts python tts/kokoro_server.py --model /m.onnx --voices /v.bin" {
		t.Errorf("args = %q", got)
	}
}

func TestSpeechText(t *testing.T) {
	cases := map[string]string{
		"## Summary\nThe **main** file is `cmd/main.go`.":   "Summary. The main file is cmd/main.go.",
		"#1 is the first issue.\n# Two\n#\n##Three":         "#1 is the first issue. Two. Three.",
		"Run this:\n```sh\ngo test ./...\n```\nThen check.": "Run this: Code block omitted. Then check.",
		"See [the docs](https://example.com/x) now.":        "See the docs now.",
		"- one\n- two\n1. three":                            "one. two. three.",
		"plain   text\n\nhere":                              "plain text. here.",
		"> quoted line":                                     "quoted line.",
		"Unclosed ```fence\nstuff":                          "Unclosed. Code block omitted.",
		"my_file.go and __init__":                           "my_file.go and init.",
	}
	for in, want := range cases {
		if got := SpeechText(in); got != want {
			t.Errorf("SpeechText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSpeechTextCapped(t *testing.T) {
	long := strings.Repeat("This is one sentence. ", 200)
	got := SpeechText(long)
	if len(got) > MaxSpeechChars || !strings.HasSuffix(got, ".") {
		t.Errorf("len %d, ends %q", len(got), got[len(got)-10:])
	}
	noStops := strings.Repeat("word ", 400)
	if got := SpeechText(noStops); len(got) > MaxSpeechChars+1 {
		t.Errorf("len %d", len(got))
	}
}

// Two turns share the sidecar: the second waits for the first, and its
// reported work time leaves that wait out.
func TestSpeakTimedLeavesOutTheWait(t *testing.T) {
	t.Setenv("FAKE_TTS_DELAY", "0.3")
	s := newFake(t)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	type res struct {
		wall, work time.Duration
		err        error
	}
	ch := make(chan res, 2)
	for i := range 2 {
		go func() {
			t0 := time.Now()
			_, work, err := s.SpeakTimed(context.Background(), "hello", filepath.Join(t.TempDir(), "x"+string(rune('a'+i))+".wav"))
			ch <- res{time.Since(t0), work, err}
		}()
	}
	a, b := <-ch, <-ch
	if a.err != nil || b.err != nil {
		t.Fatal(a.err, b.err)
	}
	second := b // the one that finished last waited for the other
	if second.wall < 550*time.Millisecond {
		t.Fatalf("second call took %v; it should have waited for the first", second.wall)
	}
	if second.work > second.wall-200*time.Millisecond {
		t.Errorf("work %v of wall %v: the wait was counted", second.work, second.wall)
	}
	if second.work < 250*time.Millisecond {
		t.Errorf("work %v: the request itself was not counted", second.work)
	}
}

// A first clip cut at a dash keeps the dash as its pause: no full stop is
// added after it, which Kokoro would read as the end of a sentence.
func TestSpeechTextKeepsDashEnding(t *testing.T) {
	for _, in := range []string{"The opening sentence is long —", "The opening sentence is long –", "The opening sentence is long -"} {
		if got := SpeechText(in); got != in {
			t.Errorf("SpeechText(%q) = %q", in, got)
		}
	}
	if got := SpeechText("No mark at the end"); got != "No mark at the end." {
		t.Errorf("plain line: %q", got)
	}
	// Only a dash after a space keeps its pause; other dash endings in a
	// longer reply still end their line with a full stop.
	for in, want := range map[string]string{
		"Step one —\nStep two":       "Step one — Step two.",
		"Intro\n\n---\n\nSecond":     "Intro. ---. Second.",
		"Use the flag --\nnext line": "Use the flag --. next line.",
		"a <-\nb":                    "a <-. b.",
	} {
		if got := SpeechText(in); got != want {
			t.Errorf("SpeechText(%q) = %q, want %q", in, got, want)
		}
	}
}
