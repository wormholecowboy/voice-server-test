// Package audio converts uploads for whisper.cpp and measures loudness.
package audio

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/run"
	"github.com/wormholecowboy/voice-server-test/internal/stage"
)

// ErrNoSpeech means the memo held no speech worth sending to Claude.
var ErrNoSpeech = stage.ErrNoSpeech

// ConvertTimeout bounds one ffmpeg run.
const ConvertTimeout = 30 * time.Second

var maxVolumePattern = regexp.MustCompile(`max_volume:\s*(-?inf|-?[0-9]+(?:\.[0-9]+)?) dB`)

// noSamplesPattern matches volumedetect's report for audio with no samples,
// such as a very short tap; it then prints no max_volume at all.
var noSamplesPattern = regexp.MustCompile(`(?m)n_samples:[ \t]*0[ \t\r]*$`)

// ToWav16k converts any audio file ffmpeg can read into 16 kHz mono
// 16-bit wav. ffmpeg probes the content, so the file extension does not matter.
func ToWav16k(ctx context.Context, ffmpegPath, in, out string) error {
	_, err := run.Cmd(ctx, run.Opts{
		Path: ffmpegPath,
		Args: []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
			"-i", in, "-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", out},
		Timeout: ConvertTimeout,
	})
	return err
}

// MaxVolumeDB returns the loudest point of a file in dB (0 is full scale).
// Digital silence (-inf) is returned as -200.
func MaxVolumeDB(ctx context.Context, ffmpegPath, wav string) (float64, error) {
	// volumedetect writes its report to stderr on a successful run.
	_, stderr, err := run.CmdOutput(ctx, run.Opts{
		Path:    ffmpegPath,
		Args:    []string{"-nostdin", "-hide_banner", "-i", wav, "-af", "volumedetect", "-f", "null", "-"},
		Timeout: ConvertTimeout,
	})
	if err != nil {
		return 0, err
	}
	return ParseMaxVolume(string(stderr))
}

// CheckLoudness returns ErrNoSpeech when the loudest point of the file
// is below minDB. whisper can invent words such as "Thank you." on
// near-silence, so this runs before transcription.
func CheckLoudness(maxDB, minDB float64) error {
	if maxDB < minDB {
		return fmt.Errorf("%w (loudest point %.1f dB, below %.1f dB)", ErrNoSpeech, maxDB, minDB)
	}
	return nil
}

// ParseMaxVolume reads "max_volume: -NN.N dB" from ffmpeg volumedetect output.
// Audio with no samples counts as digital silence (-200).
func ParseMaxVolume(stderr string) (float64, error) {
	m := maxVolumePattern.FindStringSubmatch(stderr)
	if m == nil {
		if noSamplesPattern.MatchString(stderr) {
			return -200, nil
		}
		return 0, errors.New("ffmpeg volumedetect printed no max_volume")
	}
	if m[1] == "-inf" || m[1] == "inf" {
		return -200, nil
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, fmt.Errorf("parse max_volume %q: %w", m[1], err)
	}
	return v, nil
}
