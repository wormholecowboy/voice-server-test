package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/config"
	"github.com/wormholecowboy/voice-server-test/internal/tts"
	"github.com/wormholecowboy/voice-server-test/internal/turnlog"
)

func bin(name string) string {
	p, _ := filepath.Abs(filepath.Join("../../testdata/bin", name))
	return p
}

type env struct {
	cfg    *config.Config
	s      *Server
	srv    *httptest.Server
	argsFn string
}

func newEnv(t *testing.T, speaker Speaker) *env {
	t.Helper()
	data := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "claude-args")
	t.Setenv("FAKE_CLAUDE_ARGS_FILE", argsFile)
	cfg := &config.Config{
		Listen:         "127.0.0.1:0",
		DataDir:        data,
		Repos:          []config.Repo{{ID: "ernie", Path: t.TempDir()}, {ID: "other", Path: t.TempDir()}},
		Tools:          config.Tools{FFmpeg: bin("ffmpeg"), Whisper: bin("whisper-cli"), Claude: bin("claude"), UV: bin("fake_tts.sh")},
		Kokoro:         config.Kokoro{Voice: "af_heart", Speed: 1},
		Claude:         config.Claude{TimeoutSeconds: 10, PermissionMode: "acceptEdits"},
		MaxUploadMB:    1,
		MinMaxVolumeDB: -40,
	}
	if err := Prepare(data); err != nil {
		t.Fatal(err)
	}
	if speaker == nil {
		sc := tts.New(tts.Config{UV: cfg.Tools.UV, WorkDir: t.TempDir(), Voice: "af_heart", Speed: 1,
			ReadyTimeout: 2 * time.Second, RequestTimeout: 2 * time.Second})
		t.Cleanup(func() { sc.Close() })
		speaker = sc
	}
	s := New(cfg, speaker)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &env{cfg: cfg, s: s, srv: srv, argsFn: argsFile}
}

func form(t *testing.T, fields map[string]string, audio []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	if audio != nil {
		fw, _ := mw.CreateFormFile("audio", "memo.m4a")
		fw.Write(audio)
	}
	mw.Close()
	return &buf, mw.FormDataContentType()
}

func post(t *testing.T, e *env, fields map[string]string, audio []byte) (int, map[string]any) {
	t.Helper()
	body, ct := form(t, fields, audio)
	resp, err := http.Post(e.srv.URL+"/api/turn", ct, body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func get(t *testing.T, url string) (int, []byte) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestHealthAndRepos(t *testing.T) {
	e := newEnv(t, nil)
	if code, b := get(t, e.srv.URL+"/healthz"); code != 200 || !strings.Contains(string(b), `"ok":true`) {
		t.Errorf("healthz %d %s", code, b)
	}
	code, b := get(t, e.srv.URL+"/api/repos")
	if code != 200 || strings.TrimSpace(string(b)) != `[{"id":"ernie"},{"id":"other"}]` {
		t.Errorf("repos %d %s", code, b)
	}
}

func TestAudioTurnEndToEnd(t *testing.T) {
	e := newEnv(t, nil)
	code, m := post(t, e, map[string]string{"repo": "ernie"}, []byte("fake m4a bytes"))
	if code != 200 {
		t.Fatalf("code %d %v", code, m)
	}
	if m["transcript"] != "What changed in the last commit?" || m["reply"] != "Fake reply about **the repo**." {
		t.Errorf("resp = %v", m)
	}
	ms := m["ms"].(map[string]any)
	for _, k := range []string{"convert", "total"} {
		if _, ok := ms[k]; !ok {
			t.Errorf("ms lacks %s: %v", k, ms)
		}
	}
	url, _ := m["audioUrl"].(string)
	if !strings.HasPrefix(url, "/audio/t_") {
		t.Fatalf("audioUrl = %q", url)
	}
	code, b := get(t, e.srv.URL+url)
	if code != 200 || len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		t.Errorf("audio %d, %d bytes", code, len(b))
	}
	// Temp files are gone.
	if left, _ := filepath.Glob(filepath.Join(e.cfg.DataDir, "tmp", "*")); len(left) != 0 {
		t.Errorf("tmp not cleaned: %v", left)
	}
	// One RUN_FINISHED line, with the session for next time.
	evs, _ := turnlog.Recent(e.cfg.DataDir, "ernie", 10)
	if len(evs) != 1 || evs[0].Type != agui.RunFinished || evs[0].Result.SessionID != "sess-fake-1" || evs[0].Result.MaxVolumeDB == nil {
		t.Errorf("log = %+v", evs)
	}
}

func TestSecondTurnResumes(t *testing.T) {
	e := newEnv(t, nil)
	post(t, e, map[string]string{"repo": "ernie", "text": "first"}, nil)
	post(t, e, map[string]string{"repo": "ernie", "text": "second"}, nil)
	data, _ := os.ReadFile(e.argsFn)
	runs := strings.Split(string(data), "--END--\n")
	if strings.Contains(runs[0], "--resume") || !strings.Contains(runs[1], "--resume\nsess-fake-1\n") {
		t.Errorf("args = %q", data)
	}
	if !strings.Contains(runs[1], "--permission-mode\nacceptEdits\n") {
		t.Errorf("permission mode missing: %q", runs[1])
	}
}

func TestTextTurnSkipsConvertAndSTT(t *testing.T) {
	e := newEnv(t, nil)
	t.Setenv("FAKE_FFMPEG_FAIL", "should not run")
	code, m := post(t, e, map[string]string{"repo": "ernie", "text": " list the files "}, nil)
	if code != 200 || m["transcript"] != "list the files" {
		t.Fatalf("code %d %v", code, m)
	}
	if _, ok := m["ms"].(map[string]any)["convert"]; ok {
		t.Error("text turn ran convert")
	}
	if _, ok := m["maxVolumeDb"]; ok {
		t.Error("text turn has maxVolumeDb")
	}
}

func TestQuietMemoSkipsClaude(t *testing.T) {
	e := newEnv(t, nil)
	post(t, e, map[string]string{"repo": "ernie", "text": "first"}, nil)
	os.Remove(e.argsFn)
	t.Setenv("FAKE_FFMPEG_MAX_VOLUME", "-60.0")
	code, m := post(t, e, map[string]string{"repo": "ernie"}, []byte("quiet"))
	if code != 200 || m["reply"] != NoSpeechReply || m["note"] != agui.NoteNoSpeech || m["audioUrl"] == "" {
		t.Fatalf("code %d %v", code, m)
	}
	// The app reads maxVolumeDb to tell a silent mic from a quiet room.
	if v, ok := m["maxVolumeDb"].(float64); !ok || v != -60 {
		t.Errorf("maxVolumeDb = %v", m["maxVolumeDb"])
	}
	if _, err := os.Stat(e.argsFn); err == nil {
		t.Error("claude ran for a quiet memo")
	}
	// A no-speech turn does not lose the earlier session.
	if s, _ := turnlog.LastSession(e.cfg.DataDir, "ernie"); s != "sess-fake-1" {
		t.Errorf("session = %q", s)
	}
}

func TestBlankTranscriptSkipsClaude(t *testing.T) {
	e := newEnv(t, nil)
	t.Setenv("FAKE_WHISPER_OUTPUT", " [BLANK_AUDIO]")
	code, m := post(t, e, map[string]string{"repo": "ernie"}, []byte("x"))
	if code != 200 || m["reply"] != NoSpeechReply {
		t.Fatalf("code %d %v", code, m)
	}
	if _, err := os.Stat(e.argsFn); err == nil {
		t.Error("claude ran for blank audio")
	}
}

func TestUnknownRepo(t *testing.T) {
	e := newEnv(t, nil)
	code, m := post(t, e, map[string]string{"repo": "nope", "text": "hi"}, nil)
	if code != 404 || m["stage"] != "upload" {
		t.Errorf("code %d %v", code, m)
	}
	if code, _ := get(t, e.srv.URL+"/api/history?repo=nope"); code != 404 {
		t.Errorf("history code %d", code)
	}
}

func TestMissingFields(t *testing.T) {
	e := newEnv(t, nil)
	if code, _ := post(t, e, map[string]string{"text": "hi"}, nil); code != 400 {
		t.Errorf("no repo: %d", code)
	}
	if code, _ := post(t, e, map[string]string{"repo": "ernie"}, nil); code != 400 {
		t.Errorf("no audio or text: %d", code)
	}
	resp, _ := http.Post(e.srv.URL+"/api/turn", "application/json", strings.NewReader("{}"))
	if resp.StatusCode != 400 {
		t.Errorf("not multipart: %d", resp.StatusCode)
	}
}

func TestUploadTooLarge(t *testing.T) {
	e := newEnv(t, nil)
	code, m := post(t, e, map[string]string{"repo": "ernie"}, make([]byte, 2<<20))
	if code != http.StatusRequestEntityTooLarge || m["stage"] != "upload" {
		t.Errorf("code %d %v", code, m)
	}
	if left, _ := filepath.Glob(filepath.Join(e.cfg.DataDir, "tmp", "*")); len(left) != 0 {
		t.Errorf("tmp not cleaned: %v", left)
	}
}

func TestConcurrentTurnSameRepo409(t *testing.T) {
	e := newEnv(t, nil)
	t.Setenv("FAKE_CLAUDE_SLEEP", "1")
	var wg sync.WaitGroup
	codes := make(chan int, 3)
	for _, repo := range []string{"ernie", "ernie", "other"} {
		wg.Add(1)
		go func(repo string) {
			defer wg.Done()
			code, _ := post(t, e, map[string]string{"repo": repo, "text": "hi"}, nil)
			codes <- code
		}(repo)
		time.Sleep(100 * time.Millisecond)
	}
	wg.Wait()
	close(codes)
	count := map[int]int{}
	for c := range codes {
		count[c]++
	}
	if count[200] != 2 || count[409] != 1 {
		t.Errorf("codes = %v, want two 200 and one 409", count)
	}
}

func TestBadAudioName404(t *testing.T) {
	e := newEnv(t, nil)
	os.WriteFile(filepath.Join(e.cfg.DataDir, "secret.wav"), []byte("x"), 0o600)
	for _, name := range []string{"..%2Fsecret.wav", "secret.wav", "t_1.mp3", "t_missing.wav", "t_..wav"} {
		if code, _ := get(t, e.srv.URL+"/audio/"+name); code != 404 {
			t.Errorf("%s: %d", name, code)
		}
	}
}

func TestHistoryNewestFirst(t *testing.T) {
	e := newEnv(t, nil)
	post(t, e, map[string]string{"repo": "ernie", "text": "one"}, nil)
	post(t, e, map[string]string{"repo": "ernie", "text": "two"}, nil)
	code, b := get(t, e.srv.URL+"/api/history?repo=ernie&n=50")
	var evs []agui.Event
	json.Unmarshal(b, &evs)
	if code != 200 || len(evs) != 2 || evs[0].Result.Transcript != "two" {
		t.Fatalf("code %d %s", code, b)
	}
	if code, _ := get(t, e.srv.URL+"/api/history?repo=ernie&n=x"); code != 400 {
		t.Errorf("bad n: %d", code)
	}
	if code, b := get(t, e.srv.URL+"/api/history?repo=other"); code != 200 || strings.TrimSpace(string(b)) != "[]" {
		t.Errorf("empty history %d %s", code, b)
	}
}

func TestClaudeFailureLogged(t *testing.T) {
	e := newEnv(t, nil)
	t.Setenv("FAKE_CLAUDE_MODE", "error")
	code, m := post(t, e, map[string]string{"repo": "ernie", "text": "hi"}, nil)
	if code != http.StatusBadGateway || m["stage"] != "claude" || !strings.Contains(m["error"].(string), "Not logged in") {
		t.Fatalf("code %d %v", code, m)
	}
	evs, _ := turnlog.Recent(e.cfg.DataDir, "ernie", 10)
	if len(evs) != 1 || evs[0].Type != agui.RunError || evs[0].Code != "claude" || evs[0].Metadata.Transcript != "hi" {
		t.Errorf("log = %+v", evs)
	}
}

func TestConvertFailure(t *testing.T) {
	e := newEnv(t, nil)
	t.Setenv("FAKE_FFMPEG_FAIL", "Invalid data found when processing input")
	code, m := post(t, e, map[string]string{"repo": "ernie"}, []byte("x"))
	if code != http.StatusUnprocessableEntity || m["stage"] != "convert" {
		t.Fatalf("code %d %v", code, m)
	}
	evs, _ := turnlog.Recent(e.cfg.DataDir, "ernie", 10)
	if len(evs) != 1 || evs[0].Code != "convert" {
		t.Errorf("log = %+v", evs)
	}
}

type failSpeaker struct{}

func (failSpeaker) Speak(context.Context, string, string) (float64, error) {
	return 0, io.ErrUnexpectedEOF
}

func TestTTSFailureKeepsReplyAndSession(t *testing.T) {
	e := newEnv(t, failSpeaker{})
	code, m := post(t, e, map[string]string{"repo": "ernie", "text": "hi"}, nil)
	if code != 200 || m["reply"] == "" || m["audioUrl"] != "" || m["screenAudio"] != nil || !strings.Contains(m["note"].(string), "no audio") {
		t.Fatalf("code %d %v", code, m)
	}
	if s, _ := turnlog.LastSession(e.cfg.DataDir, "ernie"); s != "sess-fake-1" {
		t.Errorf("session lost: %q", s)
	}
}

func TestCleanOldAudio(t *testing.T) {
	dir := t.TempDir()
	old, fresh := filepath.Join(dir, "t_old.wav"), filepath.Join(dir, "t_new.wav")
	// Not a reply audio name: an old one stays (security review S6).
	other := filepath.Join(dir, "other.wav")
	past := time.Now().Add(-15 * 24 * time.Hour)
	for _, f := range []string{old, fresh, other} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{old, other} {
		if err := os.Chtimes(f, past, past); err != nil {
			t.Fatal(err)
		}
	}
	if err := CleanOldAudio(dir, AudioMaxAge, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("old audio kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("fresh audio deleted")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("old non-reply .wav deleted")
	}
}

func TestWriteTimeoutCoversWholeTurn(t *testing.T) {
	cfg := &config.Config{Listen: "127.0.0.1:8080", Claude: config.Claude{TimeoutSeconds: 300}}
	got := New(cfg, failSpeaker{}).HTTPServer().WriteTimeout
	// convert 30 + loudness 30 + stt 60 + claude 2x(300+10) + tts 60+60+60, plus 30 s margin.
	if want := 950 * time.Second; got != want {
		t.Errorf("WriteTimeout = %s, want %s", got, want)
	}
	if TurnBudget(300) >= got {
		t.Error("no margin over the turn budget")
	}
}

func TestAudioAndTextTogetherRejected(t *testing.T) {
	e := newEnv(t, nil)
	code, m := post(t, e, map[string]string{"repo": "ernie", "text": "typed"}, []byte("audio"))
	if code != 400 || m["stage"] != "upload" || !strings.Contains(m["error"].(string), "not both") {
		t.Fatalf("code %d %v", code, m)
	}
	if evs, _ := turnlog.Recent(e.cfg.DataDir, "ernie", 10); len(evs) != 0 {
		t.Errorf("rejected request was logged: %+v", evs)
	}
	if left, _ := filepath.Glob(filepath.Join(e.cfg.DataDir, "tmp", "*")); len(left) != 0 {
		t.Errorf("tmp not cleaned: %v", left)
	}
}

func TestStopEndsRunningTurnAndLogsIt(t *testing.T) {
	data := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "claude-args")
	t.Setenv("FAKE_CLAUDE_ARGS_FILE", argsFile)
	t.Setenv("FAKE_CLAUDE_SLEEP", "20")
	cfg := &config.Config{DataDir: data, Repos: []config.Repo{{ID: "ernie", Path: t.TempDir()}},
		Tools:  config.Tools{Claude: bin("claude")},
		Claude: config.Claude{TimeoutSeconds: 60}, MaxUploadMB: 1}
	Prepare(data)
	srv := New(cfg, failSpeaker{})
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()

	type result struct {
		code int
		m    map[string]any
	}
	done := make(chan result, 1)
	go func() {
		body, ct := form(t, map[string]string{"repo": "ernie", "text": "long job"}, nil)
		resp, err := http.Post(hs.URL+"/api/turn", ct, body)
		if err != nil {
			done <- result{}
			return
		}
		defer resp.Body.Close()
		var m map[string]any
		json.NewDecoder(resp.Body).Decode(&m)
		done <- result{resp.StatusCode, m}
	}()
	// Wait until claude has started.
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(argsFile); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	start := time.Now()
	srv.Stop()
	var r result
	select {
	case r = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("turn did not end after Stop")
	}
	if time.Since(start) > 12*time.Second {
		t.Errorf("took %s to stop", time.Since(start))
	}
	if r.code != http.StatusServiceUnavailable || r.m["stage"] != "claude" || !strings.Contains(r.m["error"].(string), "shutting down") {
		t.Errorf("response %d %v", r.code, r.m)
	}
	evs, _ := turnlog.Recent(data, "ernie", 10)
	if len(evs) != 1 || evs[0].Type != agui.RunError || evs[0].Code != "claude" || !strings.Contains(evs[0].Message, "shutting down") {
		t.Errorf("log = %+v", evs)
	}
	// New turns are refused once stopped.
	code, _ := func() (int, error) {
		body, ct := form(t, map[string]string{"repo": "ernie", "text": "x"}, nil)
		resp, err := http.Post(hs.URL+"/api/turn", ct, body)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		return resp.StatusCode, nil
	}()
	if code != http.StatusServiceUnavailable {
		t.Errorf("turn after Stop: %d", code)
	}
}

func TestStaticFiles(t *testing.T) {
	e := newEnv(t, failSpeaker{})
	resp, err := http.Get(e.srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "apple-touch-icon") {
		t.Fatalf("/ %d %.80s", resp.StatusCode, body)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("/ Cache-Control = %q", cc)
	}
	for path, want := range map[string]string{
		"/sw.js":                "javascript",
		"/app.js":               "javascript",
		"/manifest.webmanifest": "application/manifest+json",
		"/icons/icon-180.png":   "image/png",
		"/style.css":            "text/css",
	} {
		resp, err := http.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), want) {
			t.Errorf("%s: %d %q", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		if path == "/sw.js" && resp.Header.Get("Cache-Control") != "no-cache" {
			t.Errorf("sw.js Cache-Control = %q", resp.Header.Get("Cache-Control"))
		}
	}
	if code, _ := get(t, e.srv.URL+"/nope"); code != 404 {
		t.Errorf("unknown path %d", code)
	}
	if code, b := get(t, e.srv.URL+"/api/repos"); code != 200 || !strings.HasPrefix(string(b), "[") {
		t.Errorf("api still routed: %d %s", code, b)
	}
	if code, _ := get(t, e.srv.URL+"/audio/t_nope.wav"); code != 404 {
		t.Errorf("audio 404 = %d", code)
	}
}

func TestInfo(t *testing.T) {
	e := newEnv(t, failSpeaker{})
	code, b := get(t, e.srv.URL+"/api/info")
	var m struct {
		TurnTimeoutMS int64 `json:"turnTimeoutMs"`
	}
	json.Unmarshal(b, &m)
	want := New(e.cfg, failSpeaker{}).HTTPServer().WriteTimeout.Milliseconds()
	if code != 200 || m.TurnTimeoutMS != want || want <= 0 {
		t.Errorf("info %d %s, want %d", code, b, want)
	}
}

func newSession(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Post(url, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestNewSession(t *testing.T) {
	e := newEnv(t, failSpeaker{})
	if code, _ := post(t, e, map[string]string{"repo": "ernie", "text": "first"}, nil); code != 200 {
		t.Fatalf("first turn %d", code)
	}
	if code := newSession(t, e.srv.URL+"/api/repos/ernie/new-session"); code != 204 {
		t.Fatalf("new-session %d", code)
	}
	evs, _ := turnlog.Recent(e.cfg.DataDir, "ernie", 10)
	if len(evs) != 2 || evs[0].ResetThread() != "ernie" {
		t.Fatalf("history = %+v", evs)
	}
	// The next turn does not resume the old session.
	os.Remove(e.argsFn)
	if code, _ := post(t, e, map[string]string{"repo": "ernie", "text": "second"}, nil); code != 200 {
		t.Fatalf("second turn %d", code)
	}
	args, _ := os.ReadFile(e.argsFn)
	if strings.Contains(string(args), "--resume") {
		t.Errorf("turn after reset resumed:\n%s", args)
	}
	if code := newSession(t, e.srv.URL+"/api/repos/nope/new-session"); code != 404 {
		t.Errorf("unknown repo %d", code)
	}
}

func TestNewSessionBusyAndStopped(t *testing.T) {
	cfg := &config.Config{DataDir: t.TempDir(), Repos: []config.Repo{{ID: "ernie", Path: t.TempDir()}}}
	Prepare(cfg.DataDir)
	srv := New(cfg, failSpeaker{})
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	srv.locks["ernie"].Lock() // a turn is running
	if code := newSession(t, hs.URL+"/api/repos/ernie/new-session"); code != 409 {
		t.Errorf("busy %d", code)
	}
	srv.locks["ernie"].Unlock()
	srv.Stop()
	if code := newSession(t, hs.URL+"/api/repos/ernie/new-session"); code != 503 {
		t.Errorf("after Stop %d", code)
	}
	if evs, _ := turnlog.Recent(cfg.DataDir, "ernie", 10); len(evs) != 0 {
		t.Errorf("reset logged anyway: %+v", evs)
	}
}

func TestLoginCheck(t *testing.T) {
	cfg := &config.Config{DataDir: t.TempDir(), Repos: []config.Repo{{ID: "ernie", Path: t.TempDir()}},
		AllowedLogins: []string{" Brian@Example.com ", ""}}
	Prepare(cfg.DataDir)
	hs := httptest.NewServer(New(cfg, failSpeaker{}).Handler())
	defer hs.Close()
	do := func(method, path, login string, set bool) int {
		req, _ := http.NewRequest(method, hs.URL+path, nil)
		if set {
			req.Header.Set(LoginHeader, login)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	cases := []struct {
		method, path, login string
		set                 bool
		want                int
	}{
		{"GET", "/api/repos", "", false, 403},                 // no header
		{"GET", "/api/repos", "", true, 403},                  // empty header, though "" is in the list
		{"GET", "/api/repos", "  ", true, 403},                // blank header
		{"GET", "/api/repos", "someone@else.com", true, 403},  // wrong login
		{"GET", "/api/repos", "brian@example.com", true, 200}, // allowed
		{"GET", "/api/repos", "BRIAN@example.COM", true, 200}, // any case
		{"GET", "/", "", false, 403},                          // the app too
		{"GET", "/healthz", "", false, 200},                   // health stays open
		{"HEAD", "/healthz", "", false, 200},                  //
		{"GET", "/healthz/x", "", false, 403},                 // exact path only
		{"POST", "/healthz", "", false, 403},                  // GET and HEAD only
	}
	for _, c := range cases {
		if got := do(c.method, c.path, c.login, c.set); got != c.want {
			t.Errorf("%s %s login=%q set=%v: %d, want %d", c.method, c.path, c.login, c.set, got, c.want)
		}
	}
}

func TestLoginCheckEmptyRefusesTailscale(t *testing.T) {
	if HasAllowedLogins([]string{"", " "}) || HasAllowedLogins(nil) || !HasAllowedLogins([]string{"a@b"}) {
		t.Error("HasAllowedLogins")
	}
	e := newEnv(t, failSpeaker{}) // no allowed_logins
	if code, _ := get(t, e.srv.URL+"/api/repos"); code != 200 {
		t.Errorf("no list, a local request, but %d", code)
	}
	// With no list, only a plain local request gets in: a loopback Host and
	// no X-Forwarded-*, Forwarded or Tailscale-* header (security review
	// S2, review A1); /healthz stays open. A refusal must be the login
	// check's own, not the host check's.
	const emptyList = `{"error":"not allowed: allowed_logins is empty on the server"}`
	do := func(method, path string, hdr map[string]string) int {
		req, _ := http.NewRequest(method, e.srv.URL+path, nil)
		for k, v := range hdr {
			if k == "Host" {
				req.Host = v
				continue
			}
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == 403 && strings.TrimSpace(string(body)) != emptyList {
			t.Errorf("%s %s %v: 403 from another check: %s", method, path, hdr, body)
		}
		return resp.StatusCode
	}
	// A lowercase key on the wire still counts: net/http stores header
	// keys in canonical form, which the prefix test in nonLocalReason needs.
	raw, _ := http.NewRequest("GET", e.srv.URL+"/api/repos", nil)
	raw.Header["tailscale-user-login"] = []string{"stranger@github"}
	if resp, err := http.DefaultClient.Do(raw); err != nil {
		t.Fatal(err)
	} else if resp.Body.Close(); resp.StatusCode != 403 {
		t.Errorf("lowercase Tailscale header: %d, want 403", resp.StatusCode)
	}
	// A5: two X-Forwarded-Host headers, each allowed alone, are refused.
	two, _ := http.NewRequest("GET", e.srv.URL+"/api/repos", nil)
	two.Header["X-Forwarded-Host"] = []string{"localhost", "mini.tail1234.ts.net"}
	if resp, err := http.DefaultClient.Do(two); err != nil {
		t.Fatal(err)
	} else {
		// The login check would refuse it too, so look for the host
		// check's own answer.
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 403 || !strings.Contains(string(body), "unknown host") {
			t.Errorf("two X-Forwarded-Host headers: %d %s, want 403 unknown host", resp.StatusCode, body)
		}
	}
	for _, c := range []struct {
		name, method, path string
		hdr                map[string]string
		want               int
	}{
		// A1: Serve requests that carry no identity header (a tagged
		// device, a failed WhoIs) are still refused.
		{"Serve, no identity", "GET", "/api/repos", map[string]string{"Host": "mini.tail1234.ts.net", "X-Forwarded-For": "100.64.0.7", "X-Forwarded-Host": "mini.tail1234.ts.net", "X-Forwarded-Proto": "https"}, 403},
		{"ts.net Host, no headers", "GET", "/api/repos", map[string]string{"Host": "mini.tail1234.ts.net"}, 403},
		{"local Host, X-Forwarded-For", "GET", "/api/repos", map[string]string{"X-Forwarded-For": "100.64.0.7"}, 403},
		{"local Host, Forwarded", "GET", "/api/repos", map[string]string{"Forwarded": "for=100.64.0.7"}, 403},
		{"local Host, other Tailscale header", "GET", "/api/repos", map[string]string{"Tailscale-Headers-Info": "x"}, 403},
		{"health, Serve with no identity", "GET", "/healthz", map[string]string{"Host": "mini.tail1234.ts.net", "X-Forwarded-For": "100.64.0.7"}, 200},
		{"localhost Host", "GET", "/api/repos", map[string]string{"Host": "localhost:8090"}, 200},
		{"[::1] Host", "GET", "/api/repos", map[string]string{"Host": "[::1]:8090"}, 200},
		{"[::1] Host, no port", "GET", "/api/repos", map[string]string{"Host": "[::1]"}, 200},
		{"LOCALHOST Host", "GET", "/api/repos", map[string]string{"Host": "LOCALHOST:8090"}, 200},
		{"localhost. Host", "GET", "/api/repos", map[string]string{"Host": "localhost.:8090"}, 200},
		{"127.1.2.3 Host", "GET", "/api/repos", map[string]string{"Host": "127.1.2.3:8090"}, 200},
		{"Serve login", "GET", "/api/repos", map[string]string{LoginHeader: "stranger@github"}, 403},
		{"Serve name only", "GET", "/", map[string]string{"Tailscale-User-Name": "Stranger"}, 403},
		{"Funnel", "GET", "/api/repos", map[string]string{"Tailscale-Funnel-Request": "?1"}, 403},
		{"a turn through Serve", "POST", "/api/repos/ernie/new-session", map[string]string{LoginHeader: "stranger@github"}, 403},
		{"health through Serve", "GET", "/healthz", map[string]string{LoginHeader: "stranger@github"}, 200},
		{"local, no header", "GET", "/", nil, 200},
	} {
		if got := do(c.method, c.path, c.hdr); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// Only loopback names and *.ts.net names get in, on any port (security
// review S1: DNS rebinding puts another domain on 127.0.0.1).
func TestHostCheck(t *testing.T) {
	e := newEnv(t, failSpeaker{})
	// 200 means the host check let it through: with no allowed_logins, a
	// ts.net Host or a forwarded header then gets the login check's exact
	// 403 (review A1), which TestLoginCheckEmptyRefusesTailscale covers.
	do := func(method, path, host string, hdr map[string]string) int {
		req, _ := http.NewRequest(method, e.srv.URL+path, nil)
		req.Host = host
		for k, v := range hdr {
			req.Header.Add(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == 403 && strings.TrimSpace(string(body)) == `{"error":"not allowed: allowed_logins is empty on the server"}` {
			return 200
		}
		return resp.StatusCode
	}
	same := map[string]string{"Sec-Fetch-Site": "same-origin"}
	for _, c := range []struct {
		name, method, path, host string
		hdr                      map[string]string
		want                     int
	}{
		{"127.0.0.1 with port", "GET", "/api/repos", "127.0.0.1:8090", nil, 200},
		{"localhost", "GET", "/api/repos", "localhost:8090", nil, 200},
		{"LOCALHOST, no port", "GET", "/api/repos", "LOCALHOST", nil, 200},
		{"::1", "GET", "/api/repos", "[::1]:8090", nil, 200},
		{"::1, no port", "GET", "/api/repos", "[::1]", nil, 200},
		{"127.1.2.3", "GET", "/api/repos", "127.1.2.3:8090", nil, 200},
		{"ts.net name", "GET", "/api/repos", "mini.tail1234.ts.net", nil, 200},
		{"ts.net name, trailing dot", "GET", "/api/repos", "mini.tail1234.ts.net.:443", nil, 200},
		{"Serve: local Host, ts.net forwarded", "GET", "/api/repos", "127.0.0.1:8090", map[string]string{"X-Forwarded-Host": "mini.tail1234.ts.net"}, 200},
		{"rebinding: same-origin POST", "POST", "/api/repos/ernie/new-session", "rebind.evil.example:8090", same, 403},
		{"rebinding: read repos", "GET", "/api/repos", "rebind.evil.example:8090", same, 403},
		{"rebinding: health", "GET", "/healthz", "rebind.evil.example:8090", nil, 403},
		{"a name that only contains ts.net", "GET", "/api/repos", "ts.net.evil.example", nil, 403},
		{"bare ts.net", "GET", "/api/repos", "ts.net", nil, 403},
		{"dot ts.net", "GET", "/api/repos", ".ts.net", nil, 403},
		{"evilts.net", "GET", "/api/repos", "evilts.net", nil, 403},
		{"LAN address", "GET", "/api/repos", "192.168.1.20:8090", nil, 403},
		{"forwarded host from a page", "GET", "/api/repos", "127.0.0.1:8090", map[string]string{"X-Forwarded-Host": "rebind.evil.example"}, 403},
		{"A5: forwarded host list", "GET", "/api/repos", "127.0.0.1:8090", map[string]string{"X-Forwarded-Host": "rebind.evil.example, mini.tail1234.ts.net"}, 403},
		{"A5: forwarded host with a space", "GET", "/api/repos", "127.0.0.1:8090", map[string]string{"X-Forwarded-Host": "evil mini.tail1234.ts.net"}, 403},
		{"A5: Host list", "GET", "/api/repos", "evil.example,mini.tail1234.ts.net", nil, 403},
		{"empty forwarded host", "GET", "/api/repos", "127.0.0.1:8090", map[string]string{"X-Forwarded-Host": ""}, 403},
		{"F2: forwarded host with ';'", "GET", "/api/repos", "127.0.0.1:8090", map[string]string{"X-Forwarded-Host": "evil.example;mini.tail1234.ts.net"}, 403},
		// net/http checks Host bytes but not X-Forwarded-Host bytes, so the
		// ASCII check is the only guard here.
		{"F2: forwarded host with a Kelvin sign", "GET", "/api/repos", "127.0.0.1:8090", map[string]string{"X-Forwarded-Host": "mini\u212a.tail1234.ts.net"}, 403},
		{"F2: Host with a word for a port", "GET", "/api/repos", "mini.tail1234.ts.net:abc", nil, 403},
		{"F2: Host with IPv4 in brackets", "GET", "/api/repos", "[127.0.0.1]:8090", nil, 403},
	} {
		if got := do(c.method, c.path, c.host, c.hdr); got != c.want {
			t.Errorf("%s (Host %q): %d, want %d", c.name, c.host, got, c.want)
		}
	}
}

// allowedHost takes one real host name and nothing else (review F2).
func TestAllowedHost(t *testing.T) {
	long := strings.Repeat("a", 63)
	longest := strings.Repeat(long+".", 3) + strings.Repeat("c", 54) + ".ts.net" // 253 bytes
	if len(longest) != 253 {
		t.Fatalf("longest is %d bytes", len(longest))
	}
	for _, c := range []struct {
		h    string
		want bool
	}{
		{"127.0.0.1", true},
		{"127.0.0.1:8090", true},
		{"127.1.2.3:8090", true},
		{"localhost", true},
		{"LOCALHOST.:8090", true},
		{"[::1]", true},
		{"[::1]:8090", true},
		{"[::ffff:127.0.0.1]:8090", true},
		{" mini.tail1234.ts.net ", true},
		{"mini.tail1234.ts.net.:443", true},
		{"mini-1.tail-ab.ts.net:443", true},
		{long + ".tail1234.ts.net", true},
		{longest, true},
		{longest + ".", true},
		{"Mini.Tail1234.TS.NET:443", true},
		{"mini.tail1234.ts.net:65535", true},
		{"mini.tail1234.ts.net:0", false},
		{"mini.tail1234.ts.net:65536", false},
		{"mini.tail1234.ts.net:99999", false},
		{"mini.tail1234.ts.net:00443", false},
		{"mini.tail1234.ts.net:+443", false},
		{"mini\u212a.tail1234.ts.net", false}, // Kelvin sign lowers to 'k'
		{"\u00a0mini.tail1234.ts.net", false}, // no-break space
		{"::1", false},
		{"::ffff:7f00:1", false},
		{"[::1]:", false},
		{"127.0.0.1.", false},
		{"127.0.0.1.:8090", false},
		{"", false},
		{"ts.net", false},
		{".ts.net", false},
		{"evilts.net", false},
		{"ts.net.evil.example", false},
		{"192.168.1.20", false},
		{"100.64.0.7:443", false},
		{"evil.example;mini.tail1234.ts.net", false},
		{`evil.example"mini.tail1234.ts.net`, false},
		{"evil.example/mini.tail1234.ts.net", false},
		{"evil.example,mini.tail1234.ts.net", false},
		{"evil mini.tail1234.ts.net", false},
		{"mini_x.tail1234.ts.net", false},
		{"-mini.tail1234.ts.net", false},
		{"mini-.tail1234.ts.net", false},
		{"mini..tail1234.ts.net", false},
		{long + "a.tail1234.ts.net", false},
		{strings.Repeat("a.", 124) + "ts.net", false}, // 254 bytes
		{"mini.tail1234.ts.net:abc", false},
		{"mini.tail1234.ts.net:", false},
		{"mini.tail1234.ts.net:123456", false},
		{"[mini.tail1234.ts.net]", false},
		{"[mini.tail1234.ts.net]:443", false},
		{"[127.0.0.1]:8090", false},
		{"[localhost]", false},
		{"[::1", false},
	} {
		if got := allowedHost(c.h); got != c.want {
			t.Errorf("allowedHost(%q) = %v, want %v", c.h, got, c.want)
		}
	}
}

// normHost returns "" for anything that is not one host, and
// nonLocalReason then calls the request not local (review F2).
func TestNormHostRefusesMalformed(t *testing.T) {
	for _, h := range []string{"[mini:ts.net]", "[localhost]", "[127.0.0.1]:8090", "localhost:abc", "::1", "127.0.0.1.", "[::1", "", "localhost x"} {
		if got := normHost(h); got != "" {
			t.Errorf("normHost(%q) = %q, want empty", h, got)
		}
		r := httptest.NewRequest("GET", "/api/repos", nil)
		r.Host = h
		if nonLocalReason(r) == "" {
			t.Errorf("nonLocalReason with Host %q: local, want refused", h)
		}
	}
	for h, want := range map[string]string{"[::1]:8090": "::1", "LOCALHOST.:8090": "localhost", "127.1.2.3": "127.1.2.3"} {
		if got := normHost(h); got != want {
			t.Errorf("normHost(%q) = %q, want %q", h, got, want)
		}
	}
}

func TestCrossSiteRefused(t *testing.T) {
	e := newEnv(t, failSpeaker{})
	send := func(hdr map[string]string) int {
		body, ct := form(t, map[string]string{"repo": "ernie", "text": "hi"}, nil)
		req, _ := http.NewRequest("POST", e.srv.URL+"/api/turn", body)
		req.Header.Set("Content-Type", ct)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	host := strings.TrimPrefix(e.srv.URL, "http://")
	cases := []struct {
		name string
		hdr  map[string]string
		want int
	}{
		{"curl, no headers", nil, 200},
		{"the app (same-origin)", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": e.srv.URL}, 200},
		{"another site", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, 403},
		{"another tailnet host", map[string]string{"Sec-Fetch-Site": "same-site"}, 403},
		{"old browser, other origin", map[string]string{"Origin": "https://evil.example"}, 403},
		{"old browser, null origin", map[string]string{"Origin": "null"}, 403},
		{"old browser, own origin", map[string]string{"Origin": "http://" + host}, 200},
		// A Serve-shaped POST needs an allowed login now (review A1):
		// TestServeShapedRequest covers it, also with a local Host and the
		// ts.net name only in X-Forwarded-Host.
	}
	for _, c := range cases {
		if got := send(c.hdr); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	// New conversation is protected too; GETs are not affected.
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/repos/ernie/new-session", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, _ := http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Errorf("cross-site new-session %d", resp.StatusCode)
	}
	req, _ = http.NewRequest("GET", e.srv.URL+"/api/repos", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("cross-site GET %d", resp.StatusCode)
	}
}

func TestClientIDLogged(t *testing.T) {
	e := newEnv(t, failSpeaker{})
	if code, _ := post(t, e, map[string]string{"repo": "ernie", "text": "hi", "clientId": "c-123_abc"}, nil); code != 200 {
		t.Fatalf("turn %d", code)
	}
	t.Setenv("FAKE_CLAUDE_MODE", "error")
	if code, _ := post(t, e, map[string]string{"repo": "ernie", "text": "hi", "clientId": "c-456"}, nil); code != 502 {
		t.Fatalf("failing turn %d", code)
	}
	evs, _ := turnlog.Recent(e.cfg.DataDir, "ernie", 10)
	if len(evs) != 2 || evs[0].Metadata == nil || evs[0].Metadata.ClientID != "c-456" || evs[1].Result.ClientID != "c-123_abc" {
		t.Errorf("history = %+v", evs)
	}
	if code, m := post(t, e, map[string]string{"repo": "ernie", "text": "hi", "clientId": "bad id!"}, nil); code != 400 || m["stage"] != "upload" {
		t.Errorf("bad clientId %d %v", code, m)
	}
}

func TestStaticRefusesAPIAndFolders(t *testing.T) {
	e := newEnv(t, failSpeaker{})
	for _, p := range []string{"/api/nope", "/api/turn", "/audio/", "/icons/", "/audio/x/y"} {
		code, b := get(t, e.srv.URL+p)
		if code != 404 || !strings.Contains(string(b), `"error"`) {
			t.Errorf("%s: %d %s", p, code, b)
		}
	}
}

// The request shape Tailscale Serve sends in HTTP mode: Host is the ts.net
// name, with X-Forwarded-Host, X-Forwarded-For and the login added.
func TestServeShapedRequest(t *testing.T) {
	cfg := &config.Config{DataDir: t.TempDir(), Repos: []config.Repo{{ID: "ernie", Path: t.TempDir()}},
		AllowedLogins: []string{"brian@example.com"}}
	h := New(cfg, failSpeaker{}).Handler()
	const ts = "mini.tail1234.ts.net"
	for _, c := range []struct {
		name, method, path, host, login string
		allowed                         bool
	}{
		{"read, allowed login", "GET", "/api/repos", ts, "brian@example.com", true},
		{"read, other login", "GET", "/api/repos", ts, "mallory@example.com", false},
		// The app's own POST: sameSite, hostCheck and loginCheck together.
		{"POST, allowed login", "POST", "/api/repos/ernie/new-session", ts, "brian@example.com", true},
		{"POST, other login", "POST", "/api/repos/ernie/new-session", ts, "mallory@example.com", false},
		// A proxy that keeps the local address in Host: crossSite then
		// matches Origin with X-Forwarded-Host.
		{"POST, local Host, allowed login", "POST", "/api/repos/ernie/new-session", "127.0.0.1:8090", "brian@example.com", true},
	} {
		req := httptest.NewRequest(c.method, c.path, nil)
		req.Host = c.host
		req.Header.Set("X-Forwarded-Host", "mini.tail1234.ts.net")
		req.Header.Set("X-Forwarded-For", "100.64.0.7")
		req.Header.Set("X-Forwarded-Proto", "https")
		if c.method == "POST" {
			req.Header.Set("Origin", "https://mini.tail1234.ts.net")
		}
		req.Header.Set(LoginHeader, c.login)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Code != http.StatusForbidden; got != c.allowed || (c.allowed && rec.Code >= 400) {
			t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
	}
}

// With an empty list, the refusal of a request not made straight from
// this machine is logged once, with why and where it came from.
func TestEmptyListRefusalLoggedOnce(t *testing.T) {
	cfg := &config.Config{DataDir: t.TempDir(), Repos: []config.Repo{{ID: "ernie", Path: t.TempDir()}}}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	h := New(cfg, failSpeaker{}).Handler()
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest("GET", "/api/repos", nil)
		req.Host = "mini.tail1234.ts.net"
		req.Header.Set("X-Forwarded-For", "100.64.0.7")
		req.Header.Set(LoginHeader, strings.Repeat("x", 200)+"@example.com")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("request %d: %d, want 403", i, rec.Code)
		}
	}
	out := buf.String()
	if n := strings.Count(out, "allowed_logins is empty"); n != 1 {
		t.Errorf("logged the refusal %d times, want 1:\n%s", n, out)
	}
	if !strings.Contains(out, `Host "mini.tail1234.ts.net"`) {
		t.Errorf("log line does not say why:\n%s", out)
	}
	// A local Host with proxy headers: the reason names the first header
	// in sorted order, the same on every run.
	buf.Reset()
	h = New(cfg, failSpeaker{}).Handler()
	req := httptest.NewRequest("GET", "/api/repos", nil)
	req.Host = "127.0.0.1:8090"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "100.64.0.7")
	req.Header.Set("Tailscale-Headers-Info", "x")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if !strings.Contains(buf.String(), `header "Tailscale-Headers-Info"`) {
		t.Errorf("log line does not name the header:\n%s", buf.String())
	}
	if !strings.Contains(out, `"100.64.0.7"`) || !strings.Contains(out, `"`+strings.Repeat("x", 128)+`"`) {
		t.Errorf("log line lacks the address or keeps more than 128 bytes of the login:\n%s", out)
	}
}

func TestRefusedLoginLogCapped(t *testing.T) {
	cfg := &config.Config{DataDir: t.TempDir(), Repos: []config.Repo{{ID: "ernie", Path: t.TempDir()}},
		AllowedLogins: []string{"brian@example.com"}}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	h := New(cfg, failSpeaker{}).Handler()
	for i := 0; i < maxLoggedLogins+50; i++ {
		for j := 0; j < 2; j++ { // the same login twice is logged once
			req := httptest.NewRequest("GET", "/api/repos", nil)
			req.Host = "127.0.0.1:8090" // httptest's default example.com is refused by the host check
			req.Header.Set(LoginHeader, fmt.Sprintf("x%d@example.com", i))
			h.ServeHTTP(httptest.NewRecorder(), req)
		}
	}
	if n := strings.Count(buf.String(), "refused login"); n != maxLoggedLogins {
		t.Errorf("logged %d refused logins, want %d", n, maxLoggedLogins)
	}
}

// A refused login is cut to 128 bytes before the log and the dedupe map
// see it, so a local process cannot fill either (security review S8).
func TestRefusedLoginCutTo128Bytes(t *testing.T) {
	cfg := &config.Config{DataDir: t.TempDir(), Repos: []config.Repo{{ID: "ernie", Path: t.TempDir()}},
		AllowedLogins: []string{"brian@example.com"}}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	h := New(cfg, failSpeaker{}).Handler()
	long := strings.Repeat("x", 200<<10)
	// The last one matches the first in its first 128 bytes, so it is the
	// same map key and is not logged again.
	for _, login := range []string{"a" + long, "b" + long, "c" + long, "a" + long + "different tail"} {
		req := httptest.NewRequest("GET", "/api/repos", nil)
		req.Host = "127.0.0.1:8090"
		req.Header.Set(LoginHeader, login)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("login %.8q...: %d, want 403", login, rec.Code)
		}
	}
	// Count only these lines: a goroutine left by an earlier test may log too.
	var lines []string
	for _, l := range strings.Split(buf.String(), "\n") {
		if strings.Contains(l, "server: refused login") {
			lines = append(lines, l)
		}
	}
	if len(lines) != 3 {
		t.Fatalf("logged %d refused logins, want 3", len(lines))
	}
	for i, first := range []string{"a", "b", "c"} {
		want := `"` + first + strings.Repeat("x", 127) + `"`
		if !strings.Contains(lines[i], want) {
			t.Errorf("line %d does not hold the login cut to exactly 128 bytes: %.200s", i, lines[i])
		}
	}
}

// Prepare deletes only the names the server makes in tmp/ (security
// review S6) and sets the data folder to 0700 (security review S5).
func TestPrepareDeletesOnlyServerTmpNames(t *testing.T) {
	data := t.TempDir()
	if err := os.Chmod(data, 0o755); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(data, "tmp")
	if err := os.MkdirAll(filepath.Join(tmp, "keep"), 0o700); err != nil {
		t.Fatal(err)
	}
	gone := []string{"upload-123", "upload-4294967295", "t_20261223T120000_ab12.wav"}
	kept := []string{"notes.txt", "upload-", "upload-abc", "upload-12.txt", "x_20261223T120000_ab12.wav", "t_bad name.wav", "keep"}
	for _, n := range append(append([]string{}, gone...), kept[:len(kept)-1]...) {
		if err := os.WriteFile(filepath.Join(tmp, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Prepare(data); err != nil {
		t.Fatal(err)
	}
	for _, n := range gone {
		if _, err := os.Stat(filepath.Join(tmp, n)); !os.IsNotExist(err) {
			t.Errorf("%s kept, want deleted", n)
		}
	}
	for _, n := range kept {
		if _, err := os.Stat(filepath.Join(tmp, n)); err != nil {
			t.Errorf("%s deleted, want kept", n)
		}
	}
	fi, err := os.Stat(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o700 {
		t.Errorf("data folder mode %o, want 700", got)
	}
}

// TestFollowUpTurnHasNoScreen runs a follow-up in both modes. The turn is
// marked, and it leaves nothing that the main tab could show or replay. No
// form field asks for one yet, so the test starts the turn itself.
func TestFollowUpTurnHasNoScreen(t *testing.T) {
	recording := streamFile("claude-stream-screen.jsonl")
	t.Setenv("FAKE_CLAUDE_STREAM_FILE", recording)
	t.Setenv("FAKE_CLAUDE_STREAM_DELAY", "0")
	t.Setenv("FAKE_CLAUDE_RESULT_FILE", recording)
	e := newEnv(t, nil)
	repo, _ := e.cfg.Repo("ernie")
	turns := 0
	run := func(stream bool) (turnResponse, agui.Event) {
		t.Helper()
		turns++
		in := turnInput{repo: repo.ID, text: "Which port?", followUp: true, stream: stream}
		var ts *turnStream
		runID := fmt.Sprintf("t_20260101T000000_%04d", turns)
		if stream {
			ts = e.s.reg.add()
			runID = ts.id
		}
		resp, _, _ := e.s.runTurn(context.Background(), repo, in, runID, ts, func() {})
		evs, err := turnlog.Recent(e.cfg.DataDir, repo.ID, 1)
		isOurs := len(evs) == 1 && (evs[0].RunID == runID || evs[0].Metadata != nil && evs[0].Metadata.RunID == runID)
		if err != nil || !isOurs {
			t.Fatalf("log %+v %v", evs, err)
		}
		return resp, evs[0]
	}
	for _, stream := range []bool{false, true} {
		resp, ev := run(stream)
		r := ev.Result
		if r == nil || !r.FollowUp || r.Screen != "" || r.ScreenFallback || r.ScreenSpoken != "" || r.ScreenAudio != "" {
			t.Errorf("stream %v: result %+v", stream, r)
			continue
		}
		if r.Spoken != "The server listens on port 8080. The details are on screen." || !strings.Contains(r.Reply, "[info] It listens on port 8080") {
			t.Errorf("stream %v: spoken %q, reply %q", stream, r.Spoken, r.Reply)
		}
		if !resp.FollowUp || resp.Screen != "" || resp.Spoken != r.Spoken {
			t.Errorf("stream %v: answer %+v", stream, resp)
		}
	}
	if b, _ := os.ReadFile(e.argsFn); strings.Count(string(b), "STDIN:[follow-up]\n") != 2 {
		t.Errorf("claude was not told that the turns are follow-ups:\n%s", b)
	}

	t.Setenv("FAKE_CLAUDE_MODE", "error")
	for _, stream := range []bool{false, true} {
		if _, ev := run(stream); ev.Type != agui.RunError || ev.Metadata == nil || !ev.Metadata.FollowUp {
			t.Errorf("stream %v: failed follow-up %+v %+v", stream, ev, ev.Metadata)
		}
	}
}
