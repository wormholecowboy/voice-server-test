package doctor

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/config"
)

func bin(name string) string {
	p, _ := filepath.Abs(filepath.Join("../../testdata/bin", name))
	return p
}

// sparse makes a file of the given size without writing its bytes.
func sparse(t *testing.T, path string, n int64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(n); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func goodSetup(t *testing.T) (*config.Config, Opts, *bytes.Buffer) {
	t.Helper()
	models := t.TempDir()
	sparse(t, filepath.Join(models, "w.bin"), 470<<20)
	sparse(t, filepath.Join(models, "k.onnx"), 310<<20)
	sparse(t, filepath.Join(models, "v.bin"), 27<<20)
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	work := t.TempDir()
	os.MkdirAll(filepath.Join(work, "tts"), 0o700)
	os.WriteFile(filepath.Join(work, "tts", "pyproject.toml"), []byte("[project]\n"), 0o600)
	cfg := &config.Config{
		DataDir:      filepath.Join(t.TempDir(), "data"),
		Repos:        []config.Repo{{ID: "ernie", Path: repo}},
		Tools:        config.Tools{FFmpeg: bin("ffmpeg"), Whisper: bin("whisper-cli"), Claude: bin("claude"), UV: bin("fake_tts.sh")},
		WhisperModel: filepath.Join(models, "w.bin"),
		Kokoro:       config.Kokoro{Model: filepath.Join(models, "k.onnx"), Voices: filepath.Join(models, "v.bin"), Voice: "af_heart", Speed: 1},
	}
	var out bytes.Buffer
	return cfg, Opts{WorkDir: work, Out: &out, SidecarReady: 2 * time.Second}, &out
}

func TestGoodSetupAllPass(t *testing.T) {
	cfg, o, out := goodSetup(t)
	if n := Run(context.Background(), cfg, o); n != 0 {
		t.Fatalf("%d failed:\n%s", n, out)
	}
	if strings.Contains(out.String(), "FAIL") || !strings.Contains(out.String(), "All checks passed.") {
		t.Errorf("output:\n%s", out)
	}
}

func TestMissingToolNamed(t *testing.T) {
	cfg, o, out := goodSetup(t)
	cfg.Tools.Whisper = "/nonexistent/whisper-cli"
	if n := Run(context.Background(), cfg, o); n != 1 {
		t.Fatalf("failed = %d:\n%s", n, out)
	}
	if !strings.Contains(out.String(), "FAIL  whisper-cli runs") {
		t.Errorf("output:\n%s", out)
	}
}

func TestTinyModelFails(t *testing.T) {
	cfg, o, out := goodSetup(t)
	os.WriteFile(cfg.WhisperModel, []byte("<html>Not Found</html>"), 0o600)
	if n := Run(context.Background(), cfg, o); n != 1 {
		t.Fatalf("failed = %d:\n%s", n, out)
	}
	if !strings.Contains(out.String(), "FAIL  whisper model") || !strings.Contains(out.String(), "download it again") {
		t.Errorf("output:\n%s", out)
	}
}

func TestOldClaudeFails(t *testing.T) {
	cfg, o, out := goodSetup(t)
	t.Setenv("FAKE_CLAUDE_VERSION", "2.1.289")
	if n := Run(context.Background(), cfg, o); n != 1 {
		t.Fatalf("failed = %d:\n%s", n, out)
	}
	if !strings.Contains(out.String(), "older than 2.1.290") {
		t.Errorf("output:\n%s", out)
	}
	out.Reset()
	t.Setenv("FAKE_CLAUDE_VERSION", "2.1.290")
	if n := Run(context.Background(), cfg, o); n != 0 {
		t.Fatalf("2.1.290 failed = %d:\n%s", n, out)
	}
}

func TestToolPaths(t *testing.T) {
	cfg, o, out := goodSetup(t)
	if Run(context.Background(), cfg, o); !strings.Contains(out.String(), "PASS  tool paths: all absolute") || strings.Contains(out.String(), "WARN  tool paths") {
		t.Errorf("absolute paths:\n%s", out)
	}
	// A bare name that is on PATH still runs, but gets a WARN.
	out.Reset()
	t.Setenv("PATH", filepath.Dir(bin("claude"))+string(os.PathListSeparator)+os.Getenv("PATH"))
	cfg.Tools.Claude = "claude"
	if n := Run(context.Background(), cfg, o); n != 0 {
		t.Fatalf("WARN counted as a failure: %d\n%s", n, out)
	}
	want := `WARN  tool paths: claude is "claude", not an absolute path; launchd's PATH may not find it`
	if !strings.Contains(out.String(), want) || strings.Count(out.String(), "tool paths") != 1 {
		t.Errorf("output:\n%s", out)
	}
}

func TestNotAGitRepoFails(t *testing.T) {
	cfg, o, out := goodSetup(t)
	cfg.Repos[0].Path = t.TempDir()
	if n := Run(context.Background(), cfg, o); n != 1 || !strings.Contains(out.String(), "FAIL  repo ernie") {
		t.Fatalf("failed = %d:\n%s", n, out)
	}
}

func TestMissingPyprojectFails(t *testing.T) {
	cfg, o, out := goodSetup(t)
	o.WorkDir = t.TempDir()
	if n := Run(context.Background(), cfg, o); n != 1 || !strings.Contains(out.String(), "FAIL  tts/pyproject.toml") {
		t.Fatalf("failed = %d:\n%s", n, out)
	}
}

func TestSidecarNotReadyFails(t *testing.T) {
	cfg, o, out := goodSetup(t)
	t.Setenv("FAKE_TTS_NO_READY", "1")
	o.SidecarReady = 300 * time.Millisecond
	if n := Run(context.Background(), cfg, o); n != 1 || !strings.Contains(out.String(), "FAIL  kokoro sidecar") {
		t.Fatalf("failed = %d:\n%s", n, out)
	}
}

func TestLive(t *testing.T) {
	cfg, o, out := goodSetup(t)
	o.Live = true
	t.Setenv("FAKE_CLAUDE_RESULT", "ok")
	if n := Run(context.Background(), cfg, o); n != 0 || !strings.Contains(out.String(), "PASS  claude answers") {
		t.Fatalf("failed = %d:\n%s", n, out)
	}
	// A repo hook that prints first does not break the check.
	out.Reset()
	t.Setenv("FAKE_CLAUDE_HOOK_LINE", "hook: loaded project settings")
	if n := Run(context.Background(), cfg, o); n != 0 {
		t.Fatalf("with hook line, failed = %d:\n%s", n, out)
	}
	out.Reset()
	t.Setenv("FAKE_CLAUDE_MODE", "error")
	if n := Run(context.Background(), cfg, o); n != 1 || !strings.Contains(out.String(), "Not logged in") {
		t.Fatalf("failed = %d:\n%s", n, out)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{{"2.1.290", "2.1.290", 0}, {"2.1.300", "2.1.290", 1}, {"2.10.0", "2.9.9", 1}, {"1.99.999", "2.0.0", -1}}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("%s vs %s = %d", c.a, c.b, got)
		}
	}
}

func TestAllowedLogins(t *testing.T) {
	cfg, o, out := goodSetup(t)
	cfg.AllowedLogins = []string{" "}
	if n := Run(context.Background(), cfg, o); n != 0 {
		t.Fatalf("WARN counted as a failure: %d\n%s", n, out)
	}
	if !strings.Contains(out.String(), "WARN  allowed logins: empty") {
		t.Errorf("no WARN line:\n%s", out)
	}
	out.Reset()
	cfg.AllowedLogins = []string{"brian@example.com"}
	Run(context.Background(), cfg, o)
	if !strings.Contains(out.String(), "PASS  allowed logins: 1 login(s)") {
		t.Errorf("no PASS line:\n%s", out)
	}
}
