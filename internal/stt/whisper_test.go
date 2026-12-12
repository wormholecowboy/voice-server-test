package stt

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/wormholecowboy/voice-server-test/internal/stage"
)

var fakeWhisper, _ = filepath.Abs("../../testdata/bin/whisper-cli")

func TestTranscribeTrims(t *testing.T) {
	t.Setenv("FAKE_WHISPER_OUTPUT", "   What changed in the last commit?  ")
	got, err := Transcribe(context.Background(), fakeWhisper, "m.bin", "a.wav")
	if err != nil || got != "What changed in the last commit?" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestTranscribeJoinsLines(t *testing.T) {
	t.Setenv("FAKE_WHISPER_OUTPUT", " Open the readme.\n And tell me\n what it says.")
	got, err := Transcribe(context.Background(), fakeWhisper, "m.bin", "a.wav")
	if err != nil || got != "Open the readme. And tell me what it says." {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestBlankAudioIsNoSpeech(t *testing.T) {
	for _, out := range []string{" [BLANK_AUDIO]", "(silence)\n[MUSIC]", "", "  \n "} {
		t.Setenv("FAKE_WHISPER_OUTPUT", out)
		_, err := Transcribe(context.Background(), fakeWhisper, "m.bin", "a.wav")
		if !errors.Is(err, stage.ErrNoSpeech) || stage.Of(err) != stage.STT {
			t.Errorf("%q: err = %v", out, err)
		}
	}
}

func TestFailureIsSTTStage(t *testing.T) {
	t.Setenv("FAKE_WHISPER_FAIL", "failed to load model")
	_, err := Transcribe(context.Background(), fakeWhisper, "m.bin", "a.wav")
	if stage.Of(err) != stage.STT || err == nil || errors.Is(err, stage.ErrNoSpeech) {
		t.Fatalf("err = %v", err)
	}
}

func TestCleanKeepsWordsAroundMarkers(t *testing.T) {
	if got := Clean("Run the tests [MUSIC] please"); got != "Run the tests please" {
		t.Errorf("got %q", got)
	}
}
