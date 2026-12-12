// Package stt transcribes speech with whisper.cpp.
package stt

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/run"
	"github.com/wormholecowboy/voice-server-test/internal/stage"
)

// Timeout bounds one whisper-cli run.
const Timeout = 60 * time.Second

// markers are whisper's non-speech tags, such as [BLANK_AUDIO],
// (silence), [MUSIC] or (wind blowing). Only whole bracketed tags are removed.
var markers = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)`)

var spaces = regexp.MustCompile(`\s+`)

// Transcribe runs whisper-cli on a 16 kHz mono wav and returns clean text.
// It returns a stage.Error wrapping stage.ErrNoSpeech when nothing is left.
func Transcribe(ctx context.Context, whisperPath, modelPath, wav string) (string, error) {
	out, err := run.Cmd(ctx, run.Opts{
		Path:    whisperPath,
		Args:    []string{"-m", modelPath, "-f", wav, "-l", "en", "-nt", "-np"},
		Timeout: Timeout,
	})
	if err != nil {
		return "", stage.Wrap(stage.STT, err)
	}
	text := Clean(string(out))
	if text == "" {
		return "", &stage.Error{Stage: stage.STT, Err: stage.ErrNoSpeech}
	}
	return text, nil
}

// Clean removes non-speech markers, joins lines and trims whitespace.
func Clean(s string) string {
	s = markers.ReplaceAllString(s, " ")
	s = spaces.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}
