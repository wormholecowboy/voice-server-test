// Package doctor checks that a machine is ready to run the server.
package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agent"
	"github.com/wormholecowboy/voice-server-test/internal/config"
	"github.com/wormholecowboy/voice-server-test/internal/run"
	"github.com/wormholecowboy/voice-server-test/internal/tts"
)

// MinClaudeVersion is the oldest Claude Code the server supports: from
// 2.1.290 a cut stream-json stream always ends with message_stop (2.1.259
// added --permission-prompts none).
const MinClaudeVersion = "2.1.290"

// Smallest believable sizes for the model files, to catch an HTML error
// page or a half download saved under the right name.
const (
	minWhisperModel = 100 << 20 // ggml-small.en.bin is about 465 MB
	minKokoroModel  = 100 << 20 // kokoro-v1.0.onnx is about 310 MB
	minKokoroVoices = 10 << 20  // voices-v1.0.bin is about 27 MB
)

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// Opts controls a doctor run.
type Opts struct {
	Live    bool   // also make one real claude call
	WorkDir string // where tts/ must be; "" = current directory
	Out     io.Writer
	// SidecarReady overrides the sidecar's ready wait (0 = tts default).
	SidecarReady time.Duration
}

// warning is a check result worth reading that does not count as a failure.
type warning struct{ msg string }

func (w warning) Error() string { return w.msg }

type check struct {
	name string
	fn   func(ctx context.Context) (string, error)
}

// Run prints one PASS, WARN or FAIL line per check and returns how many
// failed. A WARN is not a failure.
func Run(ctx context.Context, cfg *config.Config, o Opts) int {
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.WorkDir == "" {
		o.WorkDir, _ = os.Getwd()
	}
	checks := []check{
		{"ffmpeg runs", toolCheck(cfg.Tools.FFmpeg, "-version", "")},
		{"whisper-cli runs", toolCheck(cfg.Tools.Whisper, "--help", "usage")},
		{"uv runs", toolCheck(cfg.Tools.UV, "--version", "")},
		{"claude runs, version >= " + MinClaudeVersion, claudeVersion(cfg.Tools.Claude)},
		{"whisper model", fileCheck(cfg.WhisperModel, minWhisperModel)},
		{"kokoro model", fileCheck(cfg.Kokoro.Model, minKokoroModel)},
		{"kokoro voices", fileCheck(cfg.Kokoro.Voices, minKokoroVoices)},
	}
	checks = append(checks, toolPathChecks(cfg.Tools)...)
	for _, r := range cfg.Repos {
		checks = append(checks, check{"repo " + r.ID + " is a git checkout", repoCheck(r.Path)})
	}
	checks = append(checks,
		check{"data dir writable", dataDirCheck(cfg.DataDir)},
		check{"tts/pyproject.toml in working directory", func(context.Context) (string, error) {
			p := filepath.Join(o.WorkDir, "tts", "pyproject.toml")
			if _, err := os.Stat(p); err != nil {
				return "", fmt.Errorf("%s missing; run the server from this repo's checkout", p)
			}
			return p, nil
		}},
		check{"kokoro sidecar reaches ready", sidecarCheck(cfg, o)},
		check{"allowed logins", loginsCheck(cfg.AllowedLogins)},
	)
	if o.Live {
		checks = append(checks, check{"claude answers (live call)", liveCheck(cfg)})
	}

	failed := 0
	for _, c := range checks {
		detail, err := c.fn(ctx)
		var warn warning
		if errors.As(err, &warn) {
			fmt.Fprintf(o.Out, "WARN  %s: %s\n", c.name, oneLine(warn.msg))
			continue
		}
		if err != nil {
			failed++
			fmt.Fprintf(o.Out, "FAIL  %s: %s\n", c.name, oneLine(err.Error()))
			continue
		}
		if detail != "" {
			fmt.Fprintf(o.Out, "PASS  %s: %s\n", c.name, oneLine(detail))
		} else {
			fmt.Fprintf(o.Out, "PASS  %s\n", c.name)
		}
	}
	if failed == 0 {
		fmt.Fprintln(o.Out, "All checks passed.")
	} else {
		fmt.Fprintf(o.Out, "%d check(s) failed.\n", failed)
	}
	return failed
}

// loginsCheck warns when no login is allowed, because then the server has
// no login check and any device on the tailnet can use it.
func loginsCheck(logins []string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		n := 0
		for _, l := range logins {
			if strings.TrimSpace(l) != "" {
				n++
			}
		}
		if n == 0 {
			return "", warning{"empty, so only this machine can use the server and requests through Tailscale Serve in HTTP mode are refused (set allowed_logins before tailscale serve; never use --tcp or --tls-terminated-tcp)"}
		}
		return fmt.Sprintf("%d login(s)", n), nil
	}
}

// toolPathChecks warns for each tool given as a bare name. launchd does
// not read shell profiles, so its PATH may not find it.
func toolPathChecks(t config.Tools) []check {
	var out []check
	for _, tool := range []struct{ key, value string }{
		{"ffmpeg", t.FFmpeg}, {"whisper", t.Whisper}, {"claude", t.Claude}, {"uv", t.UV},
	} {
		if !filepath.IsAbs(tool.value) {
			msg := fmt.Sprintf("%s is %q, not an absolute path; launchd's PATH may not find it", tool.key, tool.value)
			out = append(out, check{"tool paths", func(context.Context) (string, error) { return "", warning{msg} }})
		}
	}
	if len(out) == 0 {
		out = append(out, check{"tool paths", func(context.Context) (string, error) { return "all absolute", nil }})
	}
	return out
}

// toolCheck runs path with one probe flag. If okWord is set, output that
// contains it counts as success even with a non-zero exit (some --help
// screens exit 1).
func toolCheck(path, flag, okWord string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		out, stderr, err := run.CmdOutput(ctx, run.Opts{Path: path, Args: []string{flag}, Timeout: 15 * time.Second})
		text := string(out) + string(stderr)
		if err != nil && (okWord == "" || !strings.Contains(strings.ToLower(text), okWord)) {
			return "", err
		}
		return path + ": " + firstLine(text), nil
	}
}

func claudeVersion(path string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		out, err := run.Cmd(ctx, run.Opts{Path: path, Args: []string{"--version"}, Timeout: 15 * time.Second})
		if err != nil {
			return "", err
		}
		v := versionPattern.FindString(string(out))
		if v == "" {
			return "", fmt.Errorf("no version in %q", firstLine(string(out)))
		}
		if compareVersions(v, MinClaudeVersion) < 0 {
			return "", fmt.Errorf("version %s is older than %s; run `claude update`", v, MinClaudeVersion)
		}
		return path + ": " + v, nil
	}
}

// compareVersions compares two x.y.z strings.
func compareVersions(a, b string) int {
	pa, pb := versionPattern.FindStringSubmatch(a), versionPattern.FindStringSubmatch(b)
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func fileCheck(path string, minSize int64) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		fi, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		if fi.IsDir() {
			return "", fmt.Errorf("%s is a folder", path)
		}
		if fi.Size() < minSize {
			return "", fmt.Errorf("%s is %s, expected at least %s; download it again", path, size(fi.Size()), size(minSize))
		}
		return fmt.Sprintf("%s (%s)", path, size(fi.Size())), nil
	}
}

func repoCheck(path string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		fi, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		if !fi.IsDir() {
			return "", fmt.Errorf("%s is not a folder", path)
		}
		if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
			return "", fmt.Errorf("%s has no .git, so edits could not be undone with git", path)
		}
		return path, nil
	}
}

func dataDirCheck(dir string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		f, err := os.CreateTemp(dir, ".doctor-*")
		if err != nil {
			return "", err
		}
		name := f.Name()
		f.Close()
		os.Remove(name)
		return dir, nil
	}
}

func sidecarCheck(cfg *config.Config, o Opts) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		sc := tts.New(tts.Config{UV: cfg.Tools.UV, WorkDir: o.WorkDir, Model: cfg.Kokoro.Model,
			Voices: cfg.Kokoro.Voices, Voice: cfg.Kokoro.Voice, Speed: cfg.Kokoro.Speed, ReadyTimeout: o.SidecarReady})
		defer sc.Close()
		start := time.Now()
		if err := sc.Start(ctx); err != nil {
			return "", err
		}
		return fmt.Sprintf("ready in %.1fs", time.Since(start).Seconds()), nil
	}
}

func liveCheck(cfg *config.Config) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		if len(cfg.Repos) == 0 {
			return "", errors.New("no repos")
		}
		out, err := run.Cmd(ctx, run.Opts{Path: cfg.Tools.Claude,
			Args: []string{"-p", "Reply with the word ok.", "--output-format", "json"},
			Dir:  cfg.Repos[0].Path, Timeout: 2 * time.Minute, WaitDelay: 10 * time.Second})
		var res struct {
			Result  string `json:"result"`
			IsError bool   `json:"is_error"`
		}
		jerr := json.Unmarshal(agent.LastJSONLine(out), &res)
		if err != nil {
			if jerr == nil && res.Result != "" {
				return "", fmt.Errorf("%s (is the subscription login current? run `claude` once)", res.Result)
			}
			return "", err
		}
		if jerr != nil {
			return "", fmt.Errorf("no JSON result: %v", jerr)
		}
		if res.IsError {
			return "", errors.New(res.Result)
		}
		if !strings.Contains(strings.ToLower(res.Result), "ok") {
			return "", fmt.Errorf("unexpected reply %q", res.Result)
		}
		return fmt.Sprintf("replied %q in %s", res.Result, cfg.Repos[0].ID), nil
	}
}

func size(n int64) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d bytes", n)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
