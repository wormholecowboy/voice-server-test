package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const minimal = `{
  "repos": [{"id": "ernie", "path": "/src/ernie"}],
  "tools": {"ffmpeg": "/bin/ffmpeg", "whisper": "/bin/whisper-cli", "claude": "claude", "uv": "/bin/uv"},
  "whisper_model": "/m/w.bin",
  "kokoro": {"model": "/m/k.onnx", "voices": "/m/v.bin"}
}`

func write(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaults(t *testing.T) {
	c, err := Load(write(t, minimal))
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if c.Listen != DefaultListen {
		t.Errorf("listen = %q", c.Listen)
	}
	if c.DataDir != filepath.Join(home, ".voice-server") {
		t.Errorf("data_dir = %q", c.DataDir)
	}
	if c.Claude.TimeoutSeconds != 300 || c.MaxUploadMB != 25 {
		t.Errorf("timeout %d, max upload %d", c.Claude.TimeoutSeconds, c.MaxUploadMB)
	}
	if c.Kokoro.Voice != "af_heart" || c.Kokoro.Speed != 1.0 {
		t.Errorf("kokoro = %+v", c.Kokoro)
	}
	if c.Claude.PermissionMode != "acceptEdits" {
		t.Errorf("permission_mode = %q", c.Claude.PermissionMode)
	}
	if c.MinMaxVolumeDB != -40 {
		t.Errorf("min_max_volume_db = %v", c.MinMaxVolumeDB)
	}
	if len(c.AllowedLogins) != 0 {
		t.Errorf("allowed_logins = %v", c.AllowedLogins)
	}
	if c.Tools.Claude != "claude" {
		t.Errorf("bare tool name changed: %q", c.Tools.Claude)
	}
}

func TestEmptyPermissionModeMeansReadOnly(t *testing.T) {
	body := strings.Replace(minimal, `"whisper_model"`, `"claude": {"permission_mode": ""}, "whisper_model"`, 1)
	c, err := Load(write(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if c.Claude.PermissionMode != "" {
		t.Errorf("permission_mode = %q, want empty", c.Claude.PermissionMode)
	}
}

func TestTildeExpanded(t *testing.T) {
	body := strings.Replace(minimal, `"/src/ernie"`, `"~/code/ernie"`, 1)
	c, err := Load(write(t, body))
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if got := c.Repos[0].Path; got != filepath.Join(home, "code/ernie") {
		t.Errorf("path = %q", got)
	}
}

func TestDuplicateIDRejected(t *testing.T) {
	body := strings.Replace(minimal, `[{"id": "ernie", "path": "/src/ernie"}]`,
		`[{"id": "ernie", "path": "/a"}, {"id": "ernie", "path": "/b"}]`, 1)
	_, err := Load(write(t, body))
	if err == nil || !strings.Contains(err.Error(), "used twice") {
		t.Fatalf("err = %v", err)
	}
}

func TestBadIDRejected(t *testing.T) {
	for _, id := range []string{"../x", "Ernie", "-x", "", "a/b"} {
		body := strings.Replace(minimal, `"id": "ernie"`, `"id": "`+id+`"`, 1)
		_, err := Load(write(t, body))
		if err == nil || !strings.Contains(err.Error(), "repos[0].id") {
			t.Errorf("id %q: err = %v", id, err)
		}
	}
}

func TestRelativeRepoPathRejected(t *testing.T) {
	body := strings.Replace(minimal, `"/src/ernie"`, `"src/ernie"`, 1)
	if _, err := Load(write(t, body)); err == nil {
		t.Fatal("want error for relative repo path")
	}
}

func TestRepoOverrideWins(t *testing.T) {
	body := strings.Replace(minimal, `{"id": "ernie", "path": "/src/ernie"}`,
		`{"id": "ernie", "path": "/src/ernie", "permission_mode": "", "allowed_tools": "Bash(git log:*)"},
		 {"id": "other", "path": "/src/other"}`, 1)
	body = strings.Replace(body, `"whisper_model"`, `"claude": {"permission_mode": "auto", "allowed_tools": "Read"}, "whisper_model"`, 1)
	c, err := Load(write(t, body))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := c.Repo("ernie")
	pm, at := c.EffectiveClaude(r)
	if pm != "" || at != "Bash(git log:*)" {
		t.Errorf("ernie: %q %q", pm, at)
	}
	o, _ := c.Repo("other")
	pm, at = c.EffectiveClaude(o)
	if pm != "auto" || at != "Read" {
		t.Errorf("other: %q %q", pm, at)
	}
	if _, ok := c.Repo("missing"); ok {
		t.Error("missing repo found")
	}
}

func TestDotPathsResolveAgainstConfigFolder(t *testing.T) {
	body := strings.Replace(minimal, `"/bin/ffmpeg"`, `"./bin/ffmpeg"`, 1)
	body = strings.Replace(body, `"/src/ernie"`, `".."`, 1)
	body = strings.Replace(body, `"whisper_model"`, `"data_dir": "./.data", "whisper_model"`, 1)
	p := write(t, body)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(p)
	if c.Tools.FFmpeg != filepath.Join(dir, "bin/ffmpeg") {
		t.Errorf("ffmpeg = %q", c.Tools.FFmpeg)
	}
	if c.Repos[0].Path != filepath.Dir(dir) {
		t.Errorf("repo = %q", c.Repos[0].Path)
	}
	if c.DataDir != filepath.Join(dir, ".data") {
		t.Errorf("data_dir = %q", c.DataDir)
	}
}

func TestMissingFieldNamed(t *testing.T) {
	body := strings.Replace(minimal, `"whisper": "/bin/whisper-cli", `, ``, 1)
	_, err := Load(write(t, body))
	if err == nil || !strings.Contains(err.Error(), "tools.whisper") {
		t.Fatalf("err = %v", err)
	}
}

func TestUnknownFieldRejected(t *testing.T) {
	body := strings.Replace(minimal, `"whisper_model"`, `"whsper_model": "x", "whisper_model"`, 1)
	if _, err := Load(write(t, body)); err == nil {
		t.Fatal("want error for unknown field")
	}
}

func TestExampleConfigLoads(t *testing.T) {
	c, err := Load("../../config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if c.Claude.PermissionMode != "acceptEdits" || c.Repos[0].ID != "ernie" {
		t.Errorf("example: %+v", c)
	}
}

func TestListenMustBeLoopback(t *testing.T) {
	for addr, ok := range map[string]bool{"127.0.0.1:9000": true, "localhost:8080": true, "[::1]:8080": true,
		"0.0.0.0:8080": false, ":8080": false, "100.64.0.1:8080": false, "nonsense": false} {
		body := strings.Replace(minimal, `"whisper_model"`, `"listen": "`+addr+`", "whisper_model"`, 1)
		_, err := Load(write(t, body))
		if (err == nil) != ok {
			t.Errorf("%s: err = %v", addr, err)
		}
	}
}

func TestAllowedLoginsLoad(t *testing.T) {
	body := strings.Replace(minimal, `"whisper_model"`, `"allowed_logins": ["brian@example.com", "Other@Example.com"], "whisper_model"`, 1)
	c, err := Load(write(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.AllowedLogins) != 2 || c.AllowedLogins[0] != "brian@example.com" {
		t.Errorf("allowed_logins = %v", c.AllowedLogins)
	}
}

// Start-up deletes files under data_dir and sets it to 0700, so / and the
// home folder or a folder above it are refused (security review S6).
func TestDataDirNotHomeOrAbove(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	t.Setenv("HOME", home)
	const root, above = `must not be "/"`, "home folder or a folder above it"
	// want is the error text for a refused value, or the exact resolved
	// path for an accepted one; CFG stands for the config file's folder.
	for _, c := range []struct{ dir, wantErr, want string }{
		{"/", root, ""},
		{"~", above, ""},
		{"~/", above, ""},
		{"~/..", above, ""},
		{home, above, ""},
		{home + "/.", above, ""},
		{home + "/", above, ""},
		{strings.ToUpper(home), above, ""}, // the default macOS file system ignores case
		{base, above, ""},                  // a folder above home
		{strings.ToUpper(base), above, ""}, // above home, other case
		{"~/.voice-server", "", home + "/.voice-server"},
		{"./data", "", "CFG/data"},
		{home + "/data/", "", home + "/data"},         // cleaned
		{base + "/x/../data", "", base + "/data"},     // cleaned
		{filepath.Join(base, "ho"), "", base + "/ho"}, // a name prefix of home, not a folder above it
	} {
		file := write(t, strings.Replace(minimal, `"whisper_model"`, `"data_dir": "`+c.dir+`", "whisper_model"`, 1))
		cfg, err := Load(file)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), "data_dir") || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("data_dir %q: err = %v, want one with %q", c.dir, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("data_dir %q: %v", c.dir, err)
			continue
		}
		if want := strings.Replace(c.want, "CFG", filepath.Dir(file), 1); cfg.DataDir != want {
			t.Errorf("data_dir %q: resolved to %q, want %q", c.dir, cfg.DataDir, want)
		}
	}
}
