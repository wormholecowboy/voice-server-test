//go:build integration

package integration

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/audio"
)

var update = flag.Bool("update", false, "write the golden files in tools/webtest/golden instead of comparing with them")

var (
	binPath  string // the voiceserver built for this run
	repoRoot string // the module root
	runRoot  string // temp folder for everything this run writes
)

func TestMain(m *testing.M) {
	flag.Parse()
	os.Exit(mainRun(m))
}

func mainRun(m *testing.M) int {
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	repoRoot = filepath.Clean(filepath.Join(wd, "..", ".."))
	root, err := os.MkdirTemp("", "voiceserver-it-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r // macOS: /var is a link to /private/var
	}
	runRoot = root
	defer os.RemoveAll(root)

	binPath = filepath.Join(root, "voiceserver")
	args := []string{"build", "-o", binPath}
	if raceBuild {
		args = append(args, "-race")
	}
	args = append(args, "./cmd/voiceserver")
	build := exec.Command(goTool(), args...)
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build voiceserver: %v\n%s", err, out)
		return 1
	}

	// Ctrl-C, a SIGTERM or a closed terminal ends the test binary at once,
	// with no cleanup, and the servers run in process groups of their own,
	// so the terminal's SIGINT or SIGHUP does not reach them: stop them
	// here, or they keep running. (A panic or a -timeout still leaves them.)
	sigc := make(chan os.Signal, 1)
	signal.Notify(sigc, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		sig := <-sigc
		fmt.Fprintf(os.Stderr, "%v: stopping the servers under test\n", sig)
		killGroups()
		killPIDs(leftovers(root))
		// Tests still running may write into root meanwhile.
		for i := 0; i < 10; i++ {
			os.RemoveAll(root)
			if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		os.Exit(1)
	}()

	code := m.Run()
	if left := leftovers(root); len(left) > 0 {
		fmt.Fprintf(os.Stderr, "FAIL: processes still running after the tests: %v\n", left)
		killPIDs(left)
		code = 1
	}
	return code
}

func goTool() string {
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	return filepath.Join(runtime.GOROOT(), "bin", "go")
}

// leftovers returns the pids of processes whose command line names a path
// inside dir: the server (its -config) and the Kokoro fake (its --model).
// A fake claude does not: its wrapper execs testdata/bin/claude; the server's
// process group (killGroup) reaches it and its sleeps. Without pgrep it
// returns nothing.
func leftovers(dir string) []int {
	out, err := exec.Command("pgrep", "-f", regexp.QuoteMeta(dir+"/")).Output()
	if err != nil {
		return nil // exit 1: none; or no pgrep
	}
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		if n, err := strconv.Atoi(f); err == nil && n != os.Getpid() {
			pids = append(pids, n)
		}
	}
	return pids
}

func killPIDs(pids []int) {
	for _, p := range pids {
		syscall.Kill(p, syscall.SIGKILL)
	}
}

// groups holds the process groups of the servers started and not yet
// cleaned up, for the signal handler in mainRun.
var groups = struct {
	sync.Mutex
	m map[int]bool
}{m: map[int]bool{}}

func addGroup(pid int, on bool) {
	groups.Lock()
	defer groups.Unlock()
	if on {
		groups.m[pid] = true
	} else {
		delete(groups.m, pid)
	}
}

func killGroups() {
	groups.Lock()
	defer groups.Unlock()
	for pid := range groups.m {
		syscall.Kill(-pid, syscall.SIGKILL)
	}
}

// ---------- one server under test ----------

type opts struct {
	repos  []string // repo ids; default ernie
	logins []string // allowed_logins
	ffmpeg string   // tools.ffmpeg; default the fake, slowed by 10 ms
}

type instance struct {
	t        *testing.T
	o        opts
	dir      string // this server's temp folder, under runRoot
	dataDir  string
	cfgPath  string
	ctrlPath string // per-turn settings for the fake claude
	argsPath string // FAKE_CLAUDE_ARGS_FILE
	repoDirs map[string]string

	addr, base string
	logPath    string
	runs       int
	cmd        *exec.Cmd
	exited     chan struct{}
	pids       []int // every server process started, for cleanup
	client     *http.Client
}

// newServer prepares a server in a fresh temp folder: wrappers for the fake
// tools, git repos, a config based on testdata/config.fake.json. It does not
// start it. Cleanup stops it, kills what it left and fails on leftovers.
func newServer(t *testing.T, o opts) *instance {
	t.Helper()
	if len(o.repos) == 0 {
		o.repos = []string{"ernie"}
	}
	name := strings.NewReplacer("/", "-", " ", "_").Replace(t.Name())
	dir, err := os.MkdirTemp(runRoot, name+"-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s := &instance{t: t, o: o, dir: dir, dataDir: filepath.Join(dir, "data"),
		cfgPath: filepath.Join(dir, "config.json"), ctrlPath: filepath.Join(dir, "claude.env"),
		argsPath: filepath.Join(dir, "claude-args"), repoDirs: map[string]string{},
		client: &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{}}}
	s.writeWrappers()
	for _, id := range o.repos {
		s.repoDirs[id] = s.makeRepo(id)
	}
	t.Cleanup(s.cleanup)
	return s
}

// run runs a subtest with the instance reporting to it, so a harness Fatal
// ends that subtest only. With the parent's t, it would end the whole test
// ("subtest may have called FailNow on a parent test") and skip the rest.
func (s *instance) run(t *testing.T, name string, f func(t *testing.T)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		parent := s.t
		s.t = t
		defer func() { s.t = parent }()
		f(t)
	})
}

func testdata(p ...string) string {
	return filepath.Join(append([]string{repoRoot, "testdata"}, p...)...)
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// writeWrappers puts small scripts in front of the fakes: the claude one
// reads the per-turn settings file, so one server can run turns that
// behave differently; ffmpeg and whisper take 10 ms (the Kokoro fake too,
// see start), so no stage ever times 0 ms (an absent key in "ms") and the
// golden files stay stable.
func (s *instance) writeWrappers() {
	bin := filepath.Join(s.dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		s.t.Fatal(err)
	}
	writeScript(s.t, filepath.Join(bin, "claude"), fmt.Sprintf(
		"if [ -f %[1]s ]; then . %[1]s; fi\nexec %[2]s \"$@\"\n", shQuote(s.ctrlPath), shQuote(testdata("bin", "claude"))))
	for _, tool := range []string{"ffmpeg", "whisper-cli"} {
		writeScript(s.t, filepath.Join(bin, tool), fmt.Sprintf("sleep 0.01\nexec %s \"$@\"\n", shQuote(testdata("bin", tool))))
	}
}

func (s *instance) makeRepo(id string) string {
	dir := filepath.Join(s.dir, "repos", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("# "+id+"\n"), 0o644)
	if _, err := exec.LookPath("git"); err != nil {
		return dir
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "README.md"},
		{"-c", "user.name=it", "-c", "user.email=it@example.com", "commit", "-q", "-m", "init"},
	} {
		if out, err := git(dir, args...).CombinedOutput(); err != nil {
			s.t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// setClaude writes the fake claude's settings for the next runs (FAKE_CLAUDE_*
// without the prefix, e.g. "SLEEP": "2"). nil clears them.
func (s *instance) setClaude(env map[string]string) {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "export FAKE_CLAUDE_%s=%s\n", k, shQuote(env[k]))
	}
	tmp := s.ctrlPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		s.t.Fatal(err)
	}
	if err := os.Rename(tmp, s.ctrlPath); err != nil {
		s.t.Fatal(err)
	}
}

func (s *instance) writeConfig(addr string) {
	var cfg map[string]any
	b, err := os.ReadFile(testdata("config.fake.json"))
	if err != nil {
		s.t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		s.t.Fatal(err)
	}
	tools, _ := cfg["tools"].(map[string]any)
	for k, v := range tools {
		if p, ok := v.(string); ok && strings.HasPrefix(p, "./") {
			tools[k] = testdata(p)
		}
	}
	tools["claude"] = filepath.Join(s.dir, "bin", "claude")
	tools["whisper"] = filepath.Join(s.dir, "bin", "whisper-cli")
	tools["ffmpeg"] = filepath.Join(s.dir, "bin", "ffmpeg")
	if s.o.ffmpeg != "" {
		tools["ffmpeg"] = s.o.ffmpeg
	}
	var repos []map[string]string
	for _, id := range s.o.repos {
		repos = append(repos, map[string]string{"id": id, "path": s.repoDirs[id]})
	}
	cfg["listen"] = addr
	cfg["data_dir"] = s.dataDir
	cfg["repos"] = repos
	cfg["max_upload_mb"] = 2
	if len(s.o.logins) > 0 {
		cfg["allowed_logins"] = s.o.logins
	}
	// whisper_model and kokoro stay relative: they resolve inside s.dir, so
	// the Kokoro fake's command line names this folder (see leftovers).
	out, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(s.cfgPath, out, 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// cleanEnv is the environment without FAKE_* settings and without GIT_*:
// run from a git hook, GIT_DIR and GIT_INDEX_FILE would point the temp
// repos' git commands at the real repo.
func cleanEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "FAKE_") && !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}

// git runs git in dir with cleanEnv, no global hooks and no signing.
func git(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = cleanEnv()
	return cmd
}

// start runs `voiceserver serve` and waits for /healthz. A port taken
// between picking and binding gets another try.
func (s *instance) start() {
	t := s.t
	t.Helper()
	if s.running() {
		t.Fatal("start: already running")
	}
	for attempt := 1; ; attempt++ {
		s.addr = freeAddr(t)
		s.base = "http://" + s.addr
		s.writeConfig(s.addr)
		s.runs++
		s.logPath = filepath.Join(s.dir, fmt.Sprintf("serve-%d.log", s.runs))
		logf, err := os.Create(s.logPath)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(binPath, "serve", "-config", s.cfgPath)
		cmd.Dir = s.dir
		// The Kokoro fake takes 10 ms a clip, like the ffmpeg and whisper
		// wrappers, so "ms.tts" is never 0 (and absent).
		cmd.Env = append(cleanEnv(), "FAKE_CLAUDE_ARGS_FILE="+s.argsPath, "FAKE_TTS_DELAY=0.01")
		cmd.Stdout, cmd.Stderr = logf, logf
		// Its own process group, so cleanup reaches every claude it started.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		err = cmd.Start()
		logf.Close()
		if err != nil {
			t.Fatal(err)
		}
		addGroup(cmd.Process.Pid, true)
		s.pids = append(s.pids, cmd.Process.Pid)
		exited := make(chan struct{})
		go func() { cmd.Wait(); close(exited) }()
		s.cmd, s.exited = cmd, exited
		if s.waitHealthy(20 * time.Second) {
			return
		}
		log := s.log()
		if s.running() {
			s.killGroup()
			<-exited
			t.Fatalf("server did not answer /healthz in 20 s; log:\n%s", log)
		}
		if strings.Contains(log, "address already in use") && attempt < 3 {
			continue
		}
		t.Fatalf("server exited at startup; log:\n%s", log)
	}
}

// waitHealthy waits for /healthz. Another test's server may have got the
// same free port: it answers /healthz while this one still starts Kokoro,
// and this one then fails to bind. So an answer counts only once this
// server has logged that it listens, and not that the address is in use.
func (s *instance) waitHealthy(limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if !s.running() {
			return false
		}
		if strings.Contains(s.log(), "listening on http://"+s.addr) {
			resp, err := s.client.Get(s.base + "/healthz")
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode == 200 && strings.Contains(string(b), `"ok":true`) &&
					!strings.Contains(s.log(), "address already in use") {
					return true
				}
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	return false
}

func (s *instance) running() bool {
	if s.cmd == nil {
		return false
	}
	select {
	case <-s.exited:
		return false
	default:
		return true
	}
}

// signal sends sig to the server process only, as launchd or a terminal would.
func (s *instance) signal(sig syscall.Signal) {
	if err := s.cmd.Process.Signal(sig); err != nil {
		s.t.Fatalf("signal %v: %v", sig, err)
	}
}

// waitExit waits for the server to exit and returns its exit code (-1 when
// killed by a signal) and how long it took.
func (s *instance) waitExit(limit time.Duration) (int, time.Duration) {
	s.t.Helper()
	start := time.Now()
	select {
	case <-s.exited:
	case <-time.After(limit):
		s.t.Fatalf("server still running %v after the signal; log:\n%s", limit, s.log())
	}
	return s.cmd.ProcessState.ExitCode(), time.Since(start)
}

// crash kills the server with SIGKILL, then whatever its claude runs left
// behind (they would die on a broken pipe soon anyway), and waits for the
// Kokoro fake to end: it may still finish a segment wav after the kill.
func (s *instance) crash() {
	s.signal(syscall.SIGKILL)
	s.waitExit(10 * time.Second)
	s.killGroup()
	eventually(s.t, 5*time.Second, "the Kokoro fake to end after the kill", func() bool { return len(leftovers(s.dir)) == 0 })
}

func (s *instance) killGroup() {
	if s.cmd != nil && s.cmd.Process != nil {
		syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
	}
}

func (s *instance) cleanup() {
	t := s.t
	if s.running() {
		s.killGroup()
		<-s.exited
	}
	// Orphans of a stopped server (a fake claude's sleep), of every run.
	for _, pid := range s.pids {
		syscall.Kill(-pid, syscall.SIGKILL)
		addGroup(pid, false)
	}
	s.client.CloseIdleConnections()
	// The Kokoro fake runs in a process group of its own; it must end once
	// the server is gone (its stdin closes).
	var left []int
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if left = leftovers(s.dir); len(left) == 0 {
			break
		}
	}
	if len(left) > 0 {
		t.Errorf("processes still running after the server stopped: %v", left)
		killPIDs(left)
	}
	for i := 1; i <= s.runs; i++ {
		b, _ := os.ReadFile(filepath.Join(s.dir, fmt.Sprintf("serve-%d.log", i)))
		if bytes.Contains(b, []byte("WARNING: DATA RACE")) {
			t.Errorf("data race in the server (run %d):\n%s", i, b)
		} else if t.Failed() {
			t.Logf("server log (run %d):\n%s", i, tail(string(b), 6000))
		}
	}
	for id, dir := range s.repoDirs {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
			continue
		}
		if out, err := git(dir, "status", "--porcelain").Output(); err != nil || len(out) > 0 {
			t.Errorf("repo %s changed: %s %v", id, out, err)
		}
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

// log returns the current run's server log.
func (s *instance) log() string {
	b, _ := os.ReadFile(s.logPath)
	return string(b)
}

// ---------- HTTP ----------

type response struct {
	status int
	header http.Header
	body   []byte
}

func (r response) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		t.Fatalf("status %d: body is not a JSON object: %v: %s", r.status, err, r.body)
	}
	return m
}

func (s *instance) do(method, path string, body io.Reader, hdr map[string]string) response {
	s.t.Helper()
	req, err := http.NewRequest(method, s.base+path, body)
	if err != nil {
		s.t.Fatal(err)
	}
	for k, v := range hdr {
		if strings.EqualFold(k, "Host") {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatalf("%s %s: read: %v", method, path, err)
	}
	return response{resp.StatusCode, resp.Header, b}
}

func (s *instance) get(path string, hdr map[string]string) response {
	s.t.Helper()
	return s.do(http.MethodGet, path, nil, hdr)
}

// memo is what the app uploads; the fake ffmpeg never reads it.
var memo = []byte("\x00\x00\x00\x18ftypM4A fake recording")

// turnForm builds the multipart body the app sends: repo, clientId, then
// text or the audio file.
func turnForm(fields map[string]string, audioFile []byte) (*bytes.Buffer, string) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		mw.WriteField(k, fields[k])
	}
	if audioFile != nil {
		fw, _ := mw.CreateFormFile("audio", "turn.m4a")
		fw.Write(audioFile)
	}
	mw.Close()
	return &buf, mw.FormDataContentType()
}

// postTurn posts a turn; query is "" or "?stream=1".
func (s *instance) postTurn(query string, fields map[string]string, audioFile []byte, hdr map[string]string) response {
	s.t.Helper()
	body, ct := turnForm(fields, audioFile)
	h := map[string]string{"Content-Type": ct}
	for k, v := range hdr {
		h[k] = v
	}
	return s.do(http.MethodPost, "/api/turn"+query, body, h)
}

// startStream posts a stream turn and returns its runId.
func (s *instance) startStream(fields map[string]string, audioFile []byte) string {
	s.t.Helper()
	r := s.postTurn("?stream=1", fields, audioFile, nil)
	if r.status != http.StatusAccepted {
		s.t.Fatalf("stream turn: %d %s", r.status, r.body)
	}
	id, _ := r.json(s.t)["runId"].(string)
	if !strings.HasPrefix(id, "t_") {
		s.t.Fatalf("stream turn: no runId in %s", r.body)
	}
	return id
}

// ---------- SSE ----------

type frame struct {
	id   int // -1: the frame had no id line
	data string
	ev   agui.Event
}

func (f frame) is(typ, name string) bool {
	return f.ev.Type == typ && (name == "" || f.ev.Name == name)
}

func (f frame) caughtUp() bool { return f.is(agui.Custom, agui.CaughtUp) }

// stream reads an event stream as it arrives.
type stream struct {
	t      *testing.T
	status int
	header http.Header
	body   []byte // a non-200 answer
	frames chan frame
	cancel context.CancelFunc

	mu    sync.Mutex
	raw   bytes.Buffer // everything read, byte for byte
	retry string
}

func (s *instance) openEvents(runID, query string, hdr map[string]string) *stream {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/api/turns/"+runID+"/events"+query, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Transport: s.client.Transport}).Do(req)
	if err != nil {
		cancel()
		s.t.Fatalf("events %s: %v", runID, err)
	}
	st := &stream{t: s.t, status: resp.StatusCode, header: resp.Header, frames: make(chan frame, 1024), cancel: cancel}
	if resp.StatusCode != http.StatusOK {
		st.body, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		close(st.frames)
		return st
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		s.t.Errorf("events Content-Type %q", ct)
	}
	go st.read(resp.Body)
	s.t.Cleanup(cancel)
	return st
}

func (st *stream) read(body io.ReadCloser) {
	defer close(st.frames)
	defer body.Close()
	br := bufio.NewReader(body)
	f := frame{id: -1}
	var data []string
	for {
		line, err := br.ReadString('\n')
		st.mu.Lock()
		st.raw.WriteString(line)
		st.mu.Unlock()
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case line == "":
			if len(data) > 0 {
				f.data = strings.Join(data, "\n")
				if err := json.Unmarshal([]byte(f.data), &f.ev); err != nil {
					st.t.Errorf("event data is not JSON: %v: %s", err, f.data)
				}
				st.frames <- f
			}
			f, data = frame{id: -1}, nil
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "retry: "):
			st.mu.Lock()
			st.retry = strings.TrimPrefix(line, "retry: ")
			st.mu.Unlock()
		case strings.HasPrefix(line, "id: "):
			n, err := strconv.Atoi(strings.TrimPrefix(line, "id: "))
			if err != nil {
				st.t.Errorf("bad id line %q", line)
			}
			f.id = n
		case strings.HasPrefix(line, "data: "):
			data = append(data, strings.TrimPrefix(line, "data: "))
		default:
			st.t.Errorf("unexpected SSE line %q", line)
		}
	}
}

// next returns the next frame, or false at the end of the stream.
func (st *stream) next(limit time.Duration) (frame, bool) {
	st.t.Helper()
	select {
	case f, ok := <-st.frames:
		return f, ok
	case <-time.After(limit):
		st.t.Fatalf("no event for %v", limit)
		return frame{}, false
	}
}

// until reads frames up to and including the first one for which stop is true.
func (st *stream) until(limit time.Duration, stop func(frame) bool) []frame {
	st.t.Helper()
	var out []frame
	deadline := time.Now().Add(limit)
	for {
		f, ok := st.next(time.Until(deadline))
		if !ok {
			st.t.Fatalf("stream ended before the event waited for; got %v", types(out))
		}
		out = append(out, f)
		if stop(f) {
			return out
		}
	}
}

// rest reads every frame up to the end of the stream.
func (st *stream) rest(limit time.Duration) []frame {
	st.t.Helper()
	var out []frame
	deadline := time.Now().Add(limit)
	for {
		f, ok := st.next(time.Until(deadline))
		if !ok {
			return out
		}
		out = append(out, f)
	}
}

func (st *stream) rawText() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.raw.String()
}

func isEnd(f frame) bool { return f.ev.Type == agui.RunFinished || f.ev.Type == agui.RunError }

func types(frames []frame) []string {
	var out []string
	for _, f := range frames {
		s := f.ev.Type
		if f.ev.Name != "" {
			s += ":" + f.ev.Name
		}
		if f.ev.StepName != "" {
			s += ":" + f.ev.StepName
		}
		out = append(out, s)
	}
	return out
}

// ---------- files the server wrote ----------

// logLines returns the raw lines of a repo's JSONL log.
func (s *instance) logLines(repo string) []string {
	b, err := os.ReadFile(filepath.Join(s.dataDir, "logs", repo+".jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		s.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func decodeEvent(t *testing.T, line string) agui.Event {
	t.Helper()
	var ev agui.Event
	if err := json.Unmarshal([]byte(line), &ev); err != nil {
		t.Fatalf("not an event: %v: %s", err, line)
	}
	return ev
}

// claudeRuns returns the arguments (and STDIN: lines) of each fake claude run.
func (s *instance) claudeRuns() [][]string {
	b, err := os.ReadFile(s.argsPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		s.t.Fatal(err)
	}
	var runs [][]string
	var cur []string
	for _, l := range strings.Split(string(b), "\n") {
		if l == "--END--" {
			runs = append(runs, cur)
			cur = nil
		} else if l != "" {
			cur = append(cur, l)
		}
	}
	return runs
}

// resumeOf returns the --resume value of a claude run, "" for none.
func resumeOf(run []string) string {
	for i, a := range run {
		if a == "--resume" && i+1 < len(run) {
			return run[i+1]
		}
	}
	return ""
}

func has(run []string, args ...string) bool {
	for i := range run {
		if i+len(args) <= len(run) && strings.Join(run[i:i+len(args)], "\x00") == strings.Join(args, "\x00") {
			return true
		}
	}
	return false
}

// fetchWAV gets an /audio/ URL and checks it is a 24 kHz mono 16-bit PCM wav.
func (s *instance) fetchWAV(url string) audio.WAV {
	s.t.Helper()
	r := s.get(url, nil)
	if r.status != 200 {
		s.t.Fatalf("GET %s: %d %s", url, r.status, r.body)
	}
	if ct := r.header.Get("Content-Type"); ct != "audio/wav" {
		s.t.Errorf("GET %s: Content-Type %q", url, ct)
	}
	p := filepath.Join(s.dir, "fetched.wav")
	if err := os.WriteFile(p, r.body, 0o644); err != nil {
		s.t.Fatal(err)
	}
	w, err := audio.ReadWAV(p)
	if err != nil {
		s.t.Fatalf("GET %s: %v", url, err)
	}
	format, channels := binary.LittleEndian.Uint16(w.Fmt[0:2]), binary.LittleEndian.Uint16(w.Fmt[2:4])
	rate, bits := binary.LittleEndian.Uint32(w.Fmt[4:8]), binary.LittleEndian.Uint16(w.Fmt[14:16])
	if format != 1 || channels != 1 || rate != 24000 || bits != 16 || len(w.Data) == 0 {
		s.t.Errorf("GET %s: format %d, %d channels, %d Hz, %d bits, %d data bytes; want PCM mono 24000 Hz 16 bits",
			url, format, channels, rate, bits, len(w.Data))
	}
	return w
}

func (s *instance) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(s.dataDir, rel))
	return err == nil
}

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out after %v waiting for %s", limit, what)
}
