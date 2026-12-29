// Package server wires the pipeline stages into HTTP endpoints.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/agent"
	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/audio"
	"github.com/wormholecowboy/voice-server-test/internal/config"
	"github.com/wormholecowboy/voice-server-test/internal/stage"
	"github.com/wormholecowboy/voice-server-test/internal/stt"
	"github.com/wormholecowboy/voice-server-test/internal/tts"
	"github.com/wormholecowboy/voice-server-test/internal/turnlog"
)

// NoSpeechReply is spoken when a memo has no speech in it.
const NoSpeechReply = "I didn't catch that. Try again?"

// AudioMaxAge is how long reply audio is kept.
const AudioMaxAge = 14 * 24 * time.Hour

// maxField bounds the repo and text form fields.
const maxField = 64 << 10

var audioName = regexp.MustCompile(`^t_[0-9A-Za-z_]+\.wav$`)

// clientIDPattern bounds the id the app sends with a turn.
var clientIDPattern = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)

// Speaker makes reply audio. *tts.Sidecar implements it.
type Speaker interface {
	Speak(ctx context.Context, text, outPath string) (float64, error)
}

// TimedSpeaker is a Speaker that also reports its own work time, without
// any wait for a shared engine. *tts.Sidecar implements it; for any other
// Speaker the whole call is timed.
type TimedSpeaker interface {
	SpeakTimed(ctx context.Context, text, outPath string) (float64, time.Duration, error)
}

// The sidecar must stay a TimedSpeaker, or firstAudioTTS would quietly
// include the wait for it.
var _ TimedSpeaker = (*tts.Sidecar)(nil)

// ErrShuttingDown ends a turn that was running when the server stopped.
var ErrShuttingDown = errors.New("server shutting down")

// Server handles the HTTP API.
type Server struct {
	cfg   *config.Config
	tts   Speaker
	locks map[string]*sync.Mutex

	// turns is the parent of every turn's context. Stop cancels it, which
	// sends claude SIGINT so it ends its turn cleanly.
	turns context.Context
	stop  context.CancelCauseFunc

	// mu orders Stop against starting a turn, so Wait sees every turn.
	mu sync.Mutex
	wg sync.WaitGroup

	reg  *registry
	keep time.Duration // how long a finished stream turn stays in reg
	ping time.Duration
}

// New returns a server for cfg. It does not create folders; call Prepare first.
func New(cfg *config.Config, speaker Speaker) *Server {
	s := &Server{cfg: cfg, tts: speaker, locks: map[string]*sync.Mutex{}, reg: newRegistry(), keep: TurnKeep, ping: pingEvery}
	s.turns, s.stop = context.WithCancelCause(context.Background())
	for _, r := range cfg.Repos {
		s.locks[r.ID] = &sync.Mutex{}
	}
	return s
}

// Prepare creates the data folders, sets the data folder to 0700, deletes
// the server's own leftovers in tmp/ and half-written files in audio/, and
// deletes reply audio older than AudioMaxAge and stream segments whose joined
// file exists.
func Prepare(dataDir string) error {
	for _, d := range []string{"logs", "audio", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dataDir, d), 0o700); err != nil {
			return err
		}
	}
	// Other macOS accounts must not read the config, log or recordings
	// (security review S5). An older install made this folder 0755.
	if err := os.Chmod(dataDir, 0o700); err != nil {
		return err
	}
	// Only names the server makes go (security review S6): uploads and
	// converted memos left by a crash.
	tmp, _ := filepath.Glob(filepath.Join(dataDir, "tmp", "*"))
	for _, f := range tmp {
		if isServerTmpName(filepath.Base(f)) {
			os.Remove(f)
		}
	}
	// A crash in the middle of a write leaves <name>.wav.tmp (audio.JoinWAV).
	half, _ := filepath.Glob(filepath.Join(dataDir, "audio", "*.tmp"))
	for _, f := range half {
		if audioName.MatchString(strings.TrimSuffix(filepath.Base(f), ".tmp")) {
			os.Remove(f)
		}
	}
	cleanSegments(filepath.Join(dataDir, "audio"))
	return CleanOldAudio(filepath.Join(dataDir, "audio"), AudioMaxAge, time.Now())
}

// isServerTmpName reports whether name is one the server makes in tmp/:
// an upload (os.CreateTemp "upload-*") or a converted memo (<runId>.wav).
func isServerTmpName(name string) bool {
	if rest, ok := strings.CutPrefix(name, "upload-"); ok {
		return rest != "" && strings.Trim(rest, "0123456789") == ""
	}
	runID, ok := strings.CutSuffix(name, ".wav")
	return ok && turnIDPattern.MatchString(runID)
}

// CleanOldAudio deletes reply audio (audioName files) in dir last changed
// before now-maxAge. Other .wav files stay (security review S6).
func CleanOldAudio(dir string, maxAge time.Duration, now time.Time) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.wav"))
	if err != nil {
		return err
	}
	for _, f := range files {
		if !audioName.MatchString(filepath.Base(f)) {
			continue
		}
		if fi, err := os.Stat(f); err == nil && now.Sub(fi.ModTime()) > maxAge {
			if err := os.Remove(f); err != nil {
				log.Printf("server: remove old audio: %v", err)
			}
		}
	}
	return nil
}

// TurnBudget is the longest one turn can take, from the limits of every
// stage: convert and the loudness check, whisper, claude run twice (the
// --resume retry) with its SIGINT grace each time, and TTS with one
// sidecar restart (a stuck request, then ready, then the retried request).
func TurnBudget(claudeTimeoutSeconds int) time.Duration {
	claude := time.Duration(claudeTimeoutSeconds)*time.Second + agent.WaitDelay
	return 2*audio.ConvertTimeout + stt.Timeout + 2*claude +
		2*tts.DefaultRequestTimeout + tts.DefaultReadyTimeout
}

// HTTPServer returns an http.Server whose write timeout outlasts the
// longest possible turn, so the phone always gets the answer.
func (s *Server) HTTPServer() *http.Server {
	return &http.Server{
		Addr:              s.cfg.Listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      s.writeTimeout(),
		IdleTimeout:       2 * time.Minute,
	}
}

// writeTimeout outlasts the longest turn by 30 s. The app's wait comes
// from it too, through /api/info.
func (s *Server) writeTimeout() time.Duration {
	return TurnBudget(s.cfg.Claude.TimeoutSeconds) + 30*time.Second
}

// Stop ends running turns: claude gets SIGINT and its grace period, and
// each turn is logged as a RUN_ERROR. Then call Wait, then
// http.Server.Shutdown: Shutdown waits only for HTTP handlers, and a
// stream turn runs after its POST has been answered.
func (s *Server) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stop(ErrShuttingDown)
}

// Wait waits for running turns to end, or for ctx.
func (s *Server) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// begin counts a new turn for Wait, or reports false once Stop has run.
func (s *Server) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turns.Err() != nil {
		return false
	}
	s.wg.Add(1)
	return true
}

// Handler returns the API routes and the app, behind the host check, the
// cross-site guard and the login check.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", staticHandler())
	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("POST /api/repos/{id}/new-session", s.handleNewSession)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/repos", s.handleRepos)
	mux.HandleFunc("POST /api/turn", s.handleTurn)
	mux.HandleFunc("GET /api/turns/{id}/events", s.handleEvents)
	mux.HandleFunc("GET /api/history", s.handleHistory)
	mux.HandleFunc("GET /audio/{name}", s.handleAudio)
	return hostCheck(sameSite(loginCheck(s.cfg.AllowedLogins, mux)))
}

type infoResponse struct {
	TurnTimeoutMS int64 `json:"turnTimeoutMs"`
}

// handleInfo tells the app how long a turn may take, so its wait matches
// the server's.
func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, infoResponse{TurnTimeoutMS: s.writeTimeout().Milliseconds()})
}

// handleNewSession starts a new Claude conversation for a repo by logging
// a reset line. It takes the repo's turn lock, so it never lands in the
// middle of a running turn.
func (s *Server) handleNewSession(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.cfg.Repo(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "unknown repo", "")
		return
	}
	lock := s.locks[repo.ID]
	if !lock.TryLock() {
		writeErr(w, http.StatusConflict, "still working on the last message for this repo", "")
		return
	}
	defer lock.Unlock()
	if s.turns.Err() != nil {
		writeErr(w, http.StatusServiceUnavailable, ErrShuttingDown.Error(), "")
		return
	}
	if err := turnlog.ResetSession(s.cfg.DataDir, repo.ID); err != nil {
		log.Printf("server: %s: new session: %v", repo.ID, err)
		writeErr(w, http.StatusInternalServerError, err.Error(), "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type repoInfo struct {
	ID string `json:"id"`
}

func (s *Server) handleRepos(w http.ResponseWriter, r *http.Request) {
	out := make([]repoInfo, 0, len(s.cfg.Repos))
	for _, rp := range s.cfg.Repos {
		out = append(out, repoInfo{ID: rp.ID}) // never send local paths
	}
	writeJSON(w, http.StatusOK, out)
}

// maxScreens is how far back the main tab goes.
const maxScreens = 50

// handleHistory sends a repo's log lines, newest first: ?n= of them (50 when
// absent, at most 500). With ?screens=1 it sends only the lines that are a
// screen, at most maxScreens, so other lines cannot push screens out.
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("repo")
	if _, ok := s.cfg.Repo(id); !ok {
		writeErr(w, http.StatusNotFound, "unknown repo", "")
		return
	}
	n := 50
	if v := r.URL.Query().Get("n"); v != "" {
		var err error
		if n, err = strconv.Atoi(v); err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, "n must be a positive number", "")
			return
		}
		n = min(n, 500)
	}
	list := turnlog.Recent
	if r.URL.Query().Get("screens") == "1" {
		list, n = turnlog.Screens, min(n, maxScreens)
	}
	evs, err := list(s.cfg.DataDir, id, n)
	if err != nil {
		log.Printf("server: history %s: %v", id, err)
		if len(evs) == 0 { // not the same as a repo with no turns
			writeErr(w, http.StatusInternalServerError, "cannot read the history", "")
			return
		}
	}
	writeJSON(w, http.StatusOK, evs)
}

func (s *Server) handleAudio(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !audioName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(filepath.Join(s.cfg.DataDir, "audio", name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// turnResponse is the body of a finished turn.
type turnResponse struct {
	RunID      string       `json:"runId"`
	Transcript string       `json:"transcript"`
	Reply      string       `json:"reply"`
	AudioURL   string       `json:"audioUrl"`
	MS         agui.Timings `json:"ms"`
	Note       string       `json:"note,omitempty"`
	// Screen, Spoken, ScreenAudio (a file name) and FollowUp are as in
	// agui.TurnResult. The app makes its screen and its history row of a plain
	// turn from this answer, so what it reads from a log line must be here too.
	Screen      string `json:"screen,omitempty"`
	Spoken      string `json:"spoken"`
	ScreenAudio string `json:"screenAudio,omitempty"`
	FollowUp    bool   `json:"followUp,omitempty"`
	// MaxVolumeDB is the memo's loudest point; the app warns when it is
	// digital silence (a muted or virtual mic). Absent for a text turn.
	MaxVolumeDB *float64 `json:"maxVolumeDb,omitempty"`
}

// errorResponse is the body of a failed request. Fields after stage are
// set when the turn got that far, so nothing already done is lost.
type errorResponse struct {
	Error      string `json:"error"`
	Stage      string `json:"stage"`
	RunID      string `json:"runId,omitempty"`
	Transcript string `json:"transcript,omitempty"`
}

// turnInput is what the form carried.
type turnInput struct {
	repo      string
	text      string
	audioPath string // upload saved in tmp/, "" for a text turn
	clientID  string // optional id from the app, written into the log line
	stream    bool   // ?stream=1: answer 202 at once, events over SSE
	followUp  bool   // a voice-only question; no form field sets it yet (two-channels Task 13)
}

// handleTurn runs a turn. By default it waits and answers with the whole
// reply. With ?stream=1 it makes the same checks, answers 202 {"runId"}
// and runs the turn in the background; its events come from
// GET /api/turns/{runId}/events.
func (s *Server) handleTurn(w http.ResponseWriter, r *http.Request) {
	limit := int64(s.cfg.MaxUploadMB) << 20
	r.Body = http.MaxBytesReader(w, r.Body, limit+maxField*2+4096)

	in, status, err := s.readTurnForm(r)
	in.stream = r.URL.Query().Get("stream") == "1"
	ownUpload := true // a stream turn takes the upload over
	defer func() {
		if ownUpload && in.audioPath != "" {
			os.Remove(in.audioPath)
		}
	}()
	if err != nil {
		writeErr(w, status, err.Error(), stage.Upload)
		return
	}
	repo, ok := s.cfg.Repo(in.repo)
	if !ok {
		writeErr(w, http.StatusNotFound, "unknown repo", stage.Upload)
		return
	}
	lock := s.locks[repo.ID]
	if !lock.TryLock() {
		writeErr(w, http.StatusConflict, "still working on the last message for this repo", "")
		return
	}
	// The turn runs to the end even if the phone drops the connection, so
	// Claude is not cut off mid-edit and the result lands in history. Only
	// Stop (server shutdown) cancels it.
	if !s.begin() {
		lock.Unlock()
		writeErr(w, http.StatusServiceUnavailable, ErrShuttingDown.Error(), "")
		return
	}
	if !in.stream {
		defer s.wg.Done()
		// The lock goes once the log line is written, before the answer, so
		// a client that sends again at once never gets a 409.
		id := s.reg.reserve()
		// Held past the end of the id's second, so no later turn can draw it.
		defer time.AfterFunc(2*time.Second, func() { s.reg.release(id) })
		resp, status, err := s.runTurn(s.turns, repo, in, id, nil, lock.Unlock)
		if err != nil {
			writeJSON(w, status, errorResponse{Error: err.Error(), Stage: stage.Of(err), RunID: resp.RunID, Transcript: resp.Transcript})
			return
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	// Registered before the answer, so a GET for its events right after
	// never gets 404. The goroutine owns the upload and the repo lock,
	// which is held until the log line is written, just before the last event.
	ts := s.reg.add()
	ownUpload = false
	go func() {
		defer s.wg.Done()
		if in.audioPath != "" {
			defer os.Remove(in.audioPath)
		}
		s.runTurn(s.turns, repo, in, ts.id, ts, lock.Unlock)
		time.AfterFunc(s.keep, func() { s.reg.remove(ts.id) })
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"runId": ts.id})
}

// readTurnForm streams the multipart form. The audio part goes straight
// to tmp/ so a large upload is never held in memory.
func (s *Server) readTurnForm(r *http.Request) (turnInput, int, error) {
	var in turnInput
	mr, err := r.MultipartReader()
	if err != nil {
		return in, http.StatusBadRequest, fmt.Errorf("want a multipart form with repo and audio or text: %v", err)
	}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return in, uploadStatus(err), fmt.Errorf("read form: %w", err)
		}
		switch part.FormName() {
		case "repo":
			in.repo, err = readField(part)
		case "text":
			in.text, err = readField(part)
		case "clientId":
			in.clientID, err = readField(part)
		case "audio":
			if in.audioPath != "" {
				err = errors.New("more than one audio file")
				break
			}
			in.audioPath, err = s.saveUpload(part)
		}
		part.Close()
		if err != nil {
			return in, uploadStatus(err), err
		}
	}
	in.text = strings.TrimSpace(in.text)
	if in.repo == "" {
		return in, http.StatusBadRequest, errors.New("repo is required")
	}
	if in.audioPath == "" && in.text == "" {
		return in, http.StatusBadRequest, errors.New("send audio or text")
	}
	if in.audioPath != "" && in.text != "" {
		return in, http.StatusBadRequest, errors.New("send audio or text, not both")
	}
	if in.clientID != "" && !clientIDPattern.MatchString(in.clientID) {
		return in, http.StatusBadRequest, errors.New("clientId must be 1 to 64 letters, digits, - or _")
	}
	return in, 0, nil
}

func readField(p *multipart.Part) (string, error) {
	b, err := io.ReadAll(io.LimitReader(p, maxField+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxField {
		return "", fmt.Errorf("form field %s is too long", p.FormName())
	}
	return strings.TrimSpace(string(b)), nil
}

func (s *Server) saveUpload(p *multipart.Part) (string, error) {
	f, err := os.CreateTemp(filepath.Join(s.cfg.DataDir, "tmp"), "upload-*")
	if err != nil {
		return "", fmt.Errorf("save upload: %w", err)
	}
	_, err = io.Copy(f, p)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("save upload: %w", err)
	}
	return f.Name(), nil
}

func uploadStatus(err error) int {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

// runTurn runs the pipeline and always appends one log line. ts is the
// stream turn to publish events to, or nil for the waiting request. The
// last event published is the log line itself. release (the repo lock) is
// called once, after the log line and before that last event.
func (s *Server) runTurn(ctx context.Context, repo config.Repo, in turnInput, runID string, ts *turnStream, release func()) (turnResponse, int, error) {
	start := time.Now()
	released := false
	free := func() {
		if !released {
			released = true
			release()
		}
	}
	defer free()
	emit := func(agui.Event) {}
	if ts != nil {
		emit = ts.publish
	}
	resp := turnResponse{RunID: runID, Transcript: in.text}
	// result is the log line's result. Claude's answer fills it below, and what
	// a failed turn has of it goes to the metadata.
	result := agui.TurnResult{ClientID: in.clientID, FollowUp: in.followUp}
	var ms agui.Timings
	var maxVol *float64
	var q *ttsQueue
	drain := func() {
		if q == nil {
			return
		}
		q.finish()
		ms.TTS, ms.FirstAudio, ms.FirstAudioTTS = q.ttsMS, q.firstAudio, q.firstAudioTTS
		if q.seq > 0 {
			emit(agui.Event{Type: agui.StepFinished, StepName: "tts"})
		}
	}

	fail := func(status int, err error) (turnResponse, int, error) {
		if q != nil {
			q.drop() // only the clip being made is waited for
		}
		drain()
		if cause := context.Cause(ctx); cause != nil {
			err = &stage.Error{Stage: stage.Of(err), Err: fmt.Errorf("%w (%v)", cause, err)}
			status = http.StatusServiceUnavailable
		}
		ms.Total = time.Since(start).Milliseconds()
		ev := agui.Event{Type: agui.RunError, Timestamp: agui.Now(), Message: err.Error(), Code: stage.Of(err),
			Metadata: &agui.ErrorMetadata{ThreadID: repo.ID, RunID: runID, Transcript: resp.Transcript, MS: ms, MaxVolumeDB: maxVol, ClientID: in.clientID,
				Steps: result.Steps, FollowUp: in.followUp}}
		if lerr := turnlog.Append(s.cfg.DataDir, repo.ID, ev); lerr != nil {
			log.Printf("server: %s %s: log failed turn: %v", repo.ID, runID, lerr)
		}
		free()
		emit(ev)
		log.Printf("server: %s %s failed: %v", repo.ID, runID, err)
		return resp, status, err
	}
	timed := func(step string, d *int64, f func() error) error {
		emit(agui.Event{Type: agui.StepStarted, StepName: step})
		t := time.Now()
		err := f()
		*d = agui.MS(time.Since(t))
		emit(agui.Event{Type: agui.StepFinished, StepName: step})
		return err
	}

	emit(agui.Event{Type: agui.RunStarted, ThreadID: repo.ID, RunID: runID})
	noSpeech := false
	if in.audioPath != "" {
		wav := filepath.Join(s.cfg.DataDir, "tmp", runID+".wav")
		defer os.Remove(wav)
		err := timed("convert", &ms.Convert, func() error {
			return audio.ToWav16k(ctx, s.cfg.Tools.FFmpeg, in.audioPath, wav)
		})
		os.Remove(in.audioPath) // not needed once converted
		if err != nil {
			return fail(http.StatusUnprocessableEntity, stage.Wrap(stage.Convert, err))
		}
		var vol float64
		if err := timed("loudness", &ms.Loudness, func() (err error) {
			vol, err = audio.MaxVolumeDB(ctx, s.cfg.Tools.FFmpeg, wav)
			return err
		}); err != nil {
			return fail(http.StatusInternalServerError, stage.Wrap(stage.Convert, err))
		}
		maxVol = &vol
		if audio.CheckLoudness(vol, s.cfg.MinMaxVolumeDB) != nil {
			noSpeech = true
		} else {
			err := timed("stt", &ms.STT, func() (err error) {
				resp.Transcript, err = stt.Transcribe(ctx, s.cfg.Tools.Whisper, s.cfg.WhisperModel, wav)
				return err
			})
			switch {
			case errors.Is(err, stage.ErrNoSpeech):
				noSpeech = true
			case err != nil:
				return fail(http.StatusInternalServerError, err)
			}
		}
	}
	if resp.Transcript != "" {
		emit(agui.NewCustom(agui.Transcript, map[string]string{"text": resp.Transcript}))
	}
	if in.stream && ts != nil {
		q = s.newTTSQueue(ctx, runID, start, emit, ts)
	}

	var res agent.Result
	var voice string     // what a plain turn speaks: its line breaks become pauses
	var finalTexts []int // the text messages of a stream turn that Replay plays
	switch {
	case noSpeech:
		// Claude did not run, so there is no screen.
		res = agent.Result{Reply: NoSpeechReply, Note: agui.NoteNoSpeech}
		voice, result.Spoken = NoSpeechReply, NoSpeechReply
		if q != nil {
			id := runID + "_m0"
			emit(agui.Event{Type: agui.TextMessageStart, MessageID: id, Role: "assistant"})
			emit(agui.Event{Type: agui.TextMessageContent, MessageID: id, Delta: NoSpeechReply})
			emit(agui.Event{Type: agui.TextMessageEnd, MessageID: id})
			q.add(0, NoSpeechReply)
		}
	default:
		session, err := turnlog.LastSession(s.cfg.DataDir, repo.ID)
		if err != nil {
			log.Printf("server: %s: read session: %v", repo.ID, err)
		}
		pm, tools := s.cfg.EffectiveClaude(repo)
		opts := agent.Opts{
			ClaudePath: s.cfg.Tools.Claude, RepoDir: repo.Path, Prompt: resp.Transcript,
			FollowUp: in.followUp, SessionID: session, PermissionMode: pm, AllowedTools: tools,
			Timeout: time.Duration(s.cfg.Claude.TimeoutSeconds) * time.Second,
		}
		if q != nil {
			var sr agent.StreamResult
			err := timed("claude", &ms.Claude, func() (err error) {
				sr, err = agent.AskStream(ctx, opts, runID, emit, q.add)
				return err
			})
			// Kept for a failed or timed-out turn too: its RUN_ERROR
			// metadata shows how far Claude got.
			result.Steps = sr.Steps
			ms.ClaudeFirstLine, ms.ClaudeFirstText, ms.ClaudeFirstSpoken = sr.FirstLineMS, sr.FirstTextMS, sr.FirstSpokenMS
			if err != nil {
				return fail(http.StatusBadGateway, err)
			}
			res = sr.Result
			result.Spoken, result.SpokenFallback, result.ToolCalls = sr.Spoken, sr.SpokenFallback, sr.ToolCalls
			result.Screen, result.ScreenFallback, result.ScreenSpoken = sr.Screen, sr.ScreenFallback, sr.ScreenSpoken
			finalTexts = sr.FinalTexts
		} else {
			if err := timed("claude", &ms.Claude, func() (err error) {
				res, err = agent.Ask(ctx, opts)
				return err
			}); err != nil {
				return fail(http.StatusBadGateway, err)
			}
			ans := agent.SplitReply(res.Reply, opts.FollowUp)
			res.Reply, voice = ans.Other, ans.Spoken
			result.Spoken, result.SpokenFallback = agent.OneLine(voice), ans.SpokenFallback // as in a stream turn
			result.Screen, result.ScreenFallback, result.ScreenSpoken = ans.Screen, ans.ScreenFallback, result.Spoken
		}
		if in.followUp {
			result.ScreenSpoken = "" // it has no screen, so Replay has nothing to say
		}
	}
	resp.Reply = res.Reply
	resp.Note = res.Note
	resp.Screen, resp.Spoken, resp.FollowUp = result.Screen, result.Spoken, result.FollowUp

	audioFile, segments := runID+".wav", 0
	audioPath := filepath.Join(s.cfg.DataDir, "audio", audioFile)
	if q != nil {
		drain()
		segments = len(q.clips)
		if q.err != nil {
			what := "no audio: "
			if segments > 0 {
				what = "audio cut short: "
			}
			resp.Note = joinNote(resp.Note, what+q.err.Error())
		}
		if segments == 0 {
			audioFile = ""
		} else if err := audio.JoinWAV(audioPath, q.paths()); err != nil {
			// History still gets the first segment, which is then kept.
			log.Printf("server: %s %s: %v", repo.ID, runID, err)
			first := q.clips[0].path
			audioFile = filepath.Base(first)
			ts.keepFile(first)
			resp.Note = joinNote(resp.Note, "only the first part of the audio is kept: "+err.Error())
		}
	} else if text := tts.SpeechText(voice); text == "" {
		audioFile = ""
	} else if err := timed("tts", &ms.TTS, func() error {
		_, err := s.tts.Speak(ctx, text, audioPath)
		return err
	}); err != nil {
		// Claude has already answered (and maybe changed files), so keep the
		// turn and its session; the reply is still shown as text.
		log.Printf("server: %s %s: %v", repo.ID, runID, err)
		audioFile = ""
		resp.Note = joinNote(resp.Note, "no audio: "+err.Error())
	} else {
		segments = 1
	}
	if audioFile != "" {
		resp.AudioURL = "/audio/" + audioFile
	}
	// Replay plays the voice of a screen: a follow-up and a silent memo have none.
	switch {
	case result.Screen == "":
	case q == nil:
		result.ScreenAudio = audioFile // a plain turn speaks only the final message
	default:
		name, err := q.saveScreenAudio(finalTexts, audioFile)
		if err != nil {
			log.Printf("server: %s %s: screen audio: %v", repo.ID, runID, err)
			what := "Replay has only the first part of the voice"
			if name == "" {
				what = "no audio for Replay"
			}
			resp.Note = joinNote(resp.Note, what)
		}
		result.ScreenAudio = name
	}
	resp.ScreenAudio = result.ScreenAudio

	ms.Total = time.Since(start).Milliseconds()
	resp.MS = ms
	resp.MaxVolumeDB = maxVol
	var usage agui.TokenUsageList
	if res.Usage != nil {
		usage = agui.TokenUsageList{*res.Usage}
	}
	result.SessionID, result.SessionCostUSD = res.SessionID, res.SessionCostUSD
	result.Transcript, result.Reply, result.Note = resp.Transcript, res.Reply, resp.Note
	result.Audio, result.Segments = audioFile, segments
	result.MS, result.MaxVolumeDB = ms, maxVol
	ev := agui.Event{Type: agui.RunFinished, Timestamp: agui.Now(), ThreadID: repo.ID, RunID: runID, Usage: usage, Result: &result}
	if err := turnlog.Append(s.cfg.DataDir, repo.ID, ev); err != nil {
		// Without the log line the next turn cannot resume this session.
		log.Printf("server: %s %s: %v", repo.ID, runID, err)
		resp.Note = joinNote(resp.Note, "not saved to history: "+err.Error())
		ev.Result.Note = resp.Note
	}
	free()
	emit(ev)
	return resp, http.StatusOK, nil
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("server: write response: %v", err)
	}
}

func writeErr(w http.ResponseWriter, status int, msg, stageName string) {
	writeJSON(w, status, errorResponse{Error: msg, Stage: stageName})
}
