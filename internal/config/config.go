// Package config loads and validates the server's config.json.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// DefaultPath is where the server looks for its config when -config is not given.
const DefaultPath = "~/.voice-server/config.json"

// Default values applied when a field is absent.
const (
	DefaultListen         = "127.0.0.1:8080"
	DefaultDataDir        = "~/.voice-server"
	DefaultTimeoutSeconds = 300
	DefaultMaxUploadMB    = 25
	DefaultVoice          = "af_heart"
	DefaultSpeed          = 1.0
	DefaultPermissionMode = "acceptEdits"
	DefaultMinMaxVolumeDB = -40.0
)

var repoIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Config is the loaded, validated server config. All paths are expanded.
type Config struct {
	Listen         string
	DataDir        string
	Repos          []Repo
	Tools          Tools
	WhisperModel   string
	Kokoro         Kokoro
	Claude         Claude
	MaxUploadMB    int
	MinMaxVolumeDB float64
	AllowedLogins  []string

	// File is the absolute path of the config file this was loaded from.
	File string
}

// Repo is one repository the phone can talk to.
type Repo struct {
	ID   string
	Path string
	// PermissionMode and AllowedTools override the global claude settings
	// when the matching *Set field is true (an empty string is a real value).
	PermissionMode    string
	PermissionModeSet bool
	AllowedTools      string
	AllowedToolsSet   bool
}

// Tools holds the paths of the external programs. A bare name is looked up on PATH.
type Tools struct {
	FFmpeg  string
	Whisper string
	Claude  string
	UV      string
}

// Kokoro holds the TTS model files and voice settings.
type Kokoro struct {
	Model  string
	Voices string
	Voice  string
	Speed  float64
}

// Claude holds the global claude -p settings.
type Claude struct {
	TimeoutSeconds int
	// PermissionMode is "acceptEdits" when absent from the file; "" means read-only.
	PermissionMode string
	AllowedTools   string
}

// raw mirrors config.json. Pointers tell "absent" from "empty".
type raw struct {
	Listen  *string `json:"listen"`
	DataDir *string `json:"data_dir"`
	Repos   []struct {
		ID             string  `json:"id"`
		Path           string  `json:"path"`
		PermissionMode *string `json:"permission_mode"`
		AllowedTools   *string `json:"allowed_tools"`
	} `json:"repos"`
	Tools struct {
		FFmpeg  string `json:"ffmpeg"`
		Whisper string `json:"whisper"`
		Claude  string `json:"claude"`
		UV      string `json:"uv"`
	} `json:"tools"`
	WhisperModel string `json:"whisper_model"`
	Kokoro       struct {
		Model  string   `json:"model"`
		Voices string   `json:"voices"`
		Voice  *string  `json:"voice"`
		Speed  *float64 `json:"speed"`
	} `json:"kokoro"`
	Claude struct {
		TimeoutSeconds *int    `json:"timeout_seconds"`
		PermissionMode *string `json:"permission_mode"`
		AllowedTools   string  `json:"allowed_tools"`
	} `json:"claude"`
	MaxUploadMB    *int     `json:"max_upload_mb"`
	MinMaxVolumeDB *float64 `json:"min_max_volume_db"`
	AllowedLogins  []string `json:"allowed_logins"`
}

// Load reads, expands and validates the config at path. path may start with ~.
func Load(path string) (*Config, error) {
	p, err := ExpandHome(path)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	var r raw
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("config %s: %w", abs, err)
	}
	return build(&r, abs)
}

func build(r *raw, file string) (*Config, error) {
	dir := filepath.Dir(file)
	c := &Config{File: file}

	c.Listen = DefaultListen
	if r.Listen != nil && *r.Listen != "" {
		c.Listen = *r.Listen
	}
	// Tailscale Serve (Phase 2) is the only way in from the phone, so the
	// server listens on this machine only.
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return nil, fieldErr("listen", err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fieldErr("listen", fmt.Errorf("%q must be a loopback address such as 127.0.0.1:8080", c.Listen))
	}
	dataDir := DefaultDataDir
	if r.DataDir != nil && *r.DataDir != "" {
		dataDir = *r.DataDir
	}

	if c.DataDir, err = resolve(dataDir, dir); err != nil {
		return nil, fieldErr("data_dir", err)
	}
	if !filepath.IsAbs(c.DataDir) {
		return nil, fieldErr("data_dir", errors.New("must be an absolute path, ~/..., or ./..."))
	}
	c.DataDir = filepath.Clean(c.DataDir)
	if err := checkDataDirNotHome(c.DataDir); err != nil {
		return nil, fieldErr("data_dir", err)
	}

	tools := []struct {
		name string
		in   string
		out  *string
	}{
		{"tools.ffmpeg", r.Tools.FFmpeg, &c.Tools.FFmpeg},
		{"tools.whisper", r.Tools.Whisper, &c.Tools.Whisper},
		{"tools.claude", r.Tools.Claude, &c.Tools.Claude},
		{"tools.uv", r.Tools.UV, &c.Tools.UV},
	}
	for _, t := range tools {
		if t.in == "" {
			return nil, fieldErr(t.name, errors.New("is required"))
		}
		if *t.out, err = resolve(t.in, dir); err != nil {
			return nil, fieldErr(t.name, err)
		}
	}

	files := []struct {
		name string
		in   string
		out  *string
	}{
		{"whisper_model", r.WhisperModel, &c.WhisperModel},
		{"kokoro.model", r.Kokoro.Model, &c.Kokoro.Model},
		{"kokoro.voices", r.Kokoro.Voices, &c.Kokoro.Voices},
	}
	for _, f := range files {
		if f.in == "" {
			return nil, fieldErr(f.name, errors.New("is required"))
		}
		if *f.out, err = resolve(f.in, dir); err != nil {
			return nil, fieldErr(f.name, err)
		}
	}

	c.Kokoro.Voice = DefaultVoice
	if r.Kokoro.Voice != nil && *r.Kokoro.Voice != "" {
		c.Kokoro.Voice = *r.Kokoro.Voice
	}
	c.Kokoro.Speed = DefaultSpeed
	if r.Kokoro.Speed != nil {
		if *r.Kokoro.Speed <= 0 {
			return nil, fieldErr("kokoro.speed", errors.New("must be above 0"))
		}
		c.Kokoro.Speed = *r.Kokoro.Speed
	}

	c.Claude.TimeoutSeconds = DefaultTimeoutSeconds
	if r.Claude.TimeoutSeconds != nil {
		if *r.Claude.TimeoutSeconds <= 0 {
			return nil, fieldErr("claude.timeout_seconds", errors.New("must be above 0"))
		}
		c.Claude.TimeoutSeconds = *r.Claude.TimeoutSeconds
	}
	c.Claude.PermissionMode = DefaultPermissionMode
	if r.Claude.PermissionMode != nil {
		c.Claude.PermissionMode = *r.Claude.PermissionMode
	}
	c.Claude.AllowedTools = r.Claude.AllowedTools

	c.MaxUploadMB = DefaultMaxUploadMB
	if r.MaxUploadMB != nil {
		if *r.MaxUploadMB <= 0 {
			return nil, fieldErr("max_upload_mb", errors.New("must be above 0"))
		}
		c.MaxUploadMB = *r.MaxUploadMB
	}
	c.MinMaxVolumeDB = DefaultMinMaxVolumeDB
	if r.MinMaxVolumeDB != nil {
		c.MinMaxVolumeDB = *r.MinMaxVolumeDB
	}
	c.AllowedLogins = r.AllowedLogins

	if len(r.Repos) == 0 {
		return nil, fieldErr("repos", errors.New("needs at least one repo"))
	}
	seen := map[string]bool{}
	for i, rr := range r.Repos {
		name := fmt.Sprintf("repos[%d]", i)
		if !repoIDPattern.MatchString(rr.ID) {
			return nil, fieldErr(name+".id", fmt.Errorf("%q must match %s", rr.ID, repoIDPattern))
		}
		if seen[rr.ID] {
			return nil, fieldErr(name+".id", fmt.Errorf("%q is used twice", rr.ID))
		}
		seen[rr.ID] = true
		if rr.Path == "" {
			return nil, fieldErr(name+".path", errors.New("is required"))
		}
		p, err := resolve(rr.Path, dir)
		if err != nil {
			return nil, fieldErr(name+".path", err)
		}
		if !filepath.IsAbs(p) {
			return nil, fieldErr(name+".path", errors.New("must be an absolute path, ~/..., or ./..."))
		}
		repo := Repo{ID: rr.ID, Path: p}
		if rr.PermissionMode != nil {
			repo.PermissionMode, repo.PermissionModeSet = *rr.PermissionMode, true
		}
		if rr.AllowedTools != nil {
			repo.AllowedTools, repo.AllowedToolsSet = *rr.AllowedTools, true
		}
		c.Repos = append(c.Repos, repo)
	}
	return c, nil
}

// Repo returns the repo with the given id.
func (c *Config) Repo(id string) (Repo, bool) {
	for _, r := range c.Repos {
		if r.ID == id {
			return r, true
		}
	}
	return Repo{}, false
}

// EffectiveClaude returns the permission mode and allowed tools for a repo:
// the repo's own value when set, else the global one.
func (c *Config) EffectiveClaude(r Repo) (permissionMode, allowedTools string) {
	permissionMode, allowedTools = c.Claude.PermissionMode, c.Claude.AllowedTools
	if r.PermissionModeSet {
		permissionMode = r.PermissionMode
	}
	if r.AllowedToolsSet {
		allowedTools = r.AllowedTools
	}
	return permissionMode, allowedTools
}

// ExpandHome replaces a leading ~ or ~/ with the user's home folder.
func ExpandHome(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("expand ~: %w", err)
	}
	return filepath.Join(home, strings.TrimPrefix(p, "~")), nil
}

// checkDataDirNotHome refuses / and the home folder or any folder above
// it as data_dir, because start-up deletes files in <data_dir>/tmp and
// <data_dir>/audio and sets data_dir to 0700 (security review S6). The
// match ignores case, as the default macOS file system does.
func checkDataDirNotHome(dataDir string) error {
	if dataDir == "/" {
		return errors.New(`must not be "/"`)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	home = filepath.Clean(home)
	if strings.EqualFold(home, dataDir) || strings.HasPrefix(strings.ToLower(home), strings.ToLower(dataDir)+"/") {
		return fmt.Errorf("%q must not be the home folder or a folder above it; use a folder of its own such as ~/.voice-server", dataDir)
	}
	return nil
}

// resolve expands ~ and resolves ./ and ../ against dir. Other values,
// such as absolute paths and bare program names, are returned unchanged.
func resolve(p, dir string) (string, error) {
	p, err := ExpandHome(p)
	if err != nil {
		return "", err
	}
	if p == "." || p == ".." || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") {
		return filepath.Clean(filepath.Join(dir, p)), nil
	}
	return p, nil
}

func fieldErr(field string, err error) error {
	return fmt.Errorf("config: %s %w", field, err)
}
