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

// NoteNoSpeech is logged for a turn that skipped Claude because the memo was silent.
const NoteNoSpeech = "no speech"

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
}

// New returns a server for cfg. It does not create folders; call Prepare first.
func New(cfg *config.Config, speaker Speaker) *Server {
	s := &Server{cfg: cfg, tts: speaker, locks: map[string]*sync.Mutex{}}
	s.turns, s.stop = context.WithCancelCause(context.Background())
	for _, r := range cfg.Repos {
		s.locks[r.ID] = &sync.Mutex{}
	}
	return s
}

// Prepare creates the data folders, empties tmp/ and deletes reply audio
// older than AudioMaxAge.
func Prepare(dataDir string) error {
	for _, d := range []string{"logs", "audio", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dataDir, d), 0o700); err != nil {
			return err
		}
	}
	tmp, _ := filepath.Glob(filepath.Join(dataDir, "tmp", "*"))
	for _, f := range tmp {
		os.RemoveAll(f)
	}
	return CleanOldAudio(filepath.Join(dataDir, "audio"), AudioMaxAge, time.Now())
}

// CleanOldAudio deletes .wav files in dir last changed before now-maxAge.
func CleanOldAudio(dir string, maxAge time.Duration, now time.Time) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.wav"))
	if err != nil {
		return err
	}
	for _, f := range files {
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
// each turn is logged as a RUN_ERROR. Call it before http.Server.Shutdown,
// which then waits for those handlers to answer.
func (s *Server) Stop() { s.stop(ErrShuttingDown) }

// Handler returns the API routes and the app, behind the login check
// when allowed_logins is set.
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
	mux.HandleFunc("GET /api/history", s.handleHistory)
	mux.HandleFunc("GET /audio/{name}", s.handleAudio)
	return sameSite(loginCheck(s.cfg.AllowedLogins, mux))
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
	evs, err := turnlog.Recent(s.cfg.DataDir, id, n)
	if err != nil {
		log.Printf("server: history %s: %v", id, err)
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
}

func (s *Server) handleTurn(w http.ResponseWriter, r *http.Request) {
	limit := int64(s.cfg.MaxUploadMB) << 20
	r.Body = http.MaxBytesReader(w, r.Body, limit+maxField*2+4096)

	in, status, err := s.readTurnForm(r)
	if in.audioPath != "" {
		defer os.Remove(in.audioPath)
	}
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
	defer lock.Unlock()

	// The turn runs to the end even if the phone drops the connection, so
	// Claude is not cut off mid-edit and the result lands in history. Only
	// Stop (server shutdown) cancels it.
	if s.turns.Err() != nil {
		writeErr(w, http.StatusServiceUnavailable, ErrShuttingDown.Error(), "")
		return
	}
	resp, status, err := s.runTurn(s.turns, repo, in)
	if err != nil {
		writeJSON(w, status, errorResponse{Error: err.Error(), Stage: stage.Of(err), RunID: resp.RunID, Transcript: resp.Transcript})
		return
	}
	writeJSON(w, http.StatusOK, resp)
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

// runTurn runs the pipeline and always appends one log line.
func (s *Server) runTurn(ctx context.Context, repo config.Repo, in turnInput) (turnResponse, int, error) {
	start := time.Now()
	runID := turnlog.NewTurnID()
	resp := turnResponse{RunID: runID, Transcript: in.text}
	var ms agui.Timings
	var maxVol *float64

	fail := func(status int, err error) (turnResponse, int, error) {
		if cause := context.Cause(ctx); cause != nil {
			err = &stage.Error{Stage: stage.Of(err), Err: fmt.Errorf("%w (%v)", cause, err)}
			status = http.StatusServiceUnavailable
		}
		ms.Total = time.Since(start).Milliseconds()
		ev := agui.Event{Type: agui.RunError, Message: err.Error(), Code: stage.Of(err),
			Metadata: &agui.ErrorMetadata{ThreadID: repo.ID, RunID: runID, Transcript: resp.Transcript, MS: ms, MaxVolumeDB: maxVol, ClientID: in.clientID}}
		if lerr := turnlog.Append(s.cfg.DataDir, repo.ID, ev); lerr != nil {
			log.Printf("server: %s %s: log failed turn: %v", repo.ID, runID, lerr)
		}
		log.Printf("server: %s %s failed: %v", repo.ID, runID, err)
		return resp, status, err
	}
	timed := func(d *int64, f func() error) error {
		t := time.Now()
		err := f()
		*d = time.Since(t).Milliseconds()
		return err
	}

	noSpeech := false
	if in.audioPath != "" {
		wav := filepath.Join(s.cfg.DataDir, "tmp", runID+".wav")
		defer os.Remove(wav)
		if err := timed(&ms.Convert, func() error {
			return audio.ToWav16k(ctx, s.cfg.Tools.FFmpeg, in.audioPath, wav)
		}); err != nil {
			return fail(http.StatusUnprocessableEntity, stage.Wrap(stage.Convert, err))
		}
		var vol float64
		if err := timed(&ms.Loudness, func() (err error) {
			vol, err = audio.MaxVolumeDB(ctx, s.cfg.Tools.FFmpeg, wav)
			return err
		}); err != nil {
			return fail(http.StatusInternalServerError, stage.Wrap(stage.Convert, err))
		}
		maxVol = &vol
		if audio.CheckLoudness(vol, s.cfg.MinMaxVolumeDB) != nil {
			noSpeech = true
		} else {
			err := timed(&ms.STT, func() (err error) {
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

	var res agent.Result
	if noSpeech {
		res = agent.Result{Reply: NoSpeechReply, Note: NoteNoSpeech}
	} else {
		session, err := turnlog.LastSession(s.cfg.DataDir, repo.ID)
		if err != nil {
			log.Printf("server: %s: read session: %v", repo.ID, err)
		}
		pm, tools := s.cfg.EffectiveClaude(repo)
		if err := timed(&ms.Claude, func() (err error) {
			res, err = agent.Ask(ctx, agent.Opts{
				ClaudePath: s.cfg.Tools.Claude, RepoDir: repo.Path, Prompt: resp.Transcript,
				SessionID: session, PermissionMode: pm, AllowedTools: tools,
				Timeout: time.Duration(s.cfg.Claude.TimeoutSeconds) * time.Second,
			})
			return err
		}); err != nil {
			return fail(http.StatusBadGateway, err)
		}
	}
	resp.Reply = res.Reply
	resp.Note = res.Note

	audioFile := runID + ".wav"
	if err := timed(&ms.TTS, func() error {
		_, err := s.tts.Speak(ctx, tts.SpeechText(res.Reply), filepath.Join(s.cfg.DataDir, "audio", audioFile))
		return err
	}); err != nil {
		// Claude has already answered (and maybe changed files), so keep the
		// turn and its session; the reply is still shown as text.
		log.Printf("server: %s %s: %v", repo.ID, runID, err)
		audioFile = ""
		resp.Note = joinNote(resp.Note, "no audio: "+err.Error())
	} else {
		resp.AudioURL = "/audio/" + audioFile
	}

	ms.Total = time.Since(start).Milliseconds()
	resp.MS = ms
	ev := agui.Event{Type: agui.RunFinished, ThreadID: repo.ID, RunID: runID, Usage: res.Usage,
		Result: &agui.TurnResult{SessionID: res.SessionID, Transcript: resp.Transcript, Reply: res.Reply,
			Audio: audioFile, MS: ms, SessionCostUSD: res.SessionCostUSD, Note: resp.Note, MaxVolumeDB: maxVol,
			ClientID: in.clientID}}
	if err := turnlog.Append(s.cfg.DataDir, repo.ID, ev); err != nil {
		// Without the log line the next turn cannot resume this session.
		log.Printf("server: %s %s: %v", repo.ID, runID, err)
		resp.Note = joinNote(resp.Note, "not saved to history: "+err.Error())
	}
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
