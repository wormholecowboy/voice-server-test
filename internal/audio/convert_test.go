package audio

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var fakeFFmpeg, _ = filepath.Abs("../../testdata/bin/ffmpeg")

func TestToWav16kWritesOutput(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.m4a"), filepath.Join(dir, "out.wav")
	os.WriteFile(in, []byte("x"), 0o600)
	if err := ToWav16k(context.Background(), fakeFFmpeg, in, out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal(err)
	}
}

func TestToWav16kFailureNamesCause(t *testing.T) {
	t.Setenv("FAKE_FFMPEG_FAIL", "Invalid data found when processing input")
	err := ToWav16k(context.Background(), fakeFFmpeg, "in", "out")
	if err == nil || !strings.Contains(err.Error(), "Invalid data found") {
		t.Fatalf("err = %v", err)
	}
}

func TestMaxVolumeDBParsesFake(t *testing.T) {
	t.Setenv("FAKE_FFMPEG_MAX_VOLUME", "-23.5")
	v, err := MaxVolumeDB(context.Background(), fakeFFmpeg, "x.wav")
	if err != nil || v != -23.5 {
		t.Fatalf("v = %v, err = %v", v, err)
	}
}

func TestParseMaxVolume(t *testing.T) {
	cases := map[string]float64{
		"[Parsed_volumedetect_0 @ 0x1] max_volume: -4.0 dB":  -4,
		"[Parsed_volumedetect_0 @ 0x1] max_volume: 0.0 dB":   0,
		"[Parsed_volumedetect_0 @ 0x1] max_volume: -inf dB":  -200,
		"x\n[Parsed_volumedetect_0] max_volume: -51.25 dB\n": -51.25,
		// A memo with no samples gets no max_volume line at all.
		"[Parsed_volumedetect_0 @ 0x1] n_samples: 0\n": -200,
	}
	for in, want := range cases {
		got, err := ParseMaxVolume(in)
		if err != nil || got != want {
			t.Errorf("%q: got %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"nothing here", "[Parsed_volumedetect_0] n_samples: 0123\n"} {
		if _, err := ParseMaxVolume(in); err == nil {
			t.Errorf("%q: want error when max_volume is missing", in)
		}
	}
}

func TestCheckLoudness(t *testing.T) {
	if err := CheckLoudness(-55, -40); !errors.Is(err, ErrNoSpeech) {
		t.Errorf("quiet: err = %v", err)
	}
	if err := CheckLoudness(-12, -40); err != nil {
		t.Errorf("speech: err = %v", err)
	}
}

// TestRealFFmpeg runs the real ffmpeg when it is installed, to check the
// arguments and the volumedetect parsing against the actual tool.
func TestRealFFmpeg(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	ctx := context.Background()
	mk := func(name, src string) string {
		p := filepath.Join(dir, name)
		out, err := exec.Command(ff, "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", src, "-t", "1", "-c:a", "aac", p).CombinedOutput()
		if err != nil {
			t.Skipf("ffmpeg cannot make test audio: %v %s", err, out)
		}
		return p
	}
	tone := mk("tone.m4a", "sine=frequency=440:sample_rate=44100")
	quiet := mk("quiet.m4a", "anullsrc=r=44100:cl=stereo")

	wav := filepath.Join(dir, "tone.wav")
	if err := ToWav16k(ctx, ff, tone, wav); err != nil {
		t.Fatal(err)
	}
	hdr := readWav(t, wav)
	if string(hdr[0:4]) != "RIFF" || hdr[22] != 1 || int(hdr[24])|int(hdr[25])<<8 != 16000 {
		t.Errorf("not 16 kHz mono wav: % x", hdr[:28])
	}
	if v, err := MaxVolumeDB(ctx, ff, wav); err != nil || CheckLoudness(v, -40) != nil {
		t.Errorf("tone: %v dB, %v", v, err)
	}
	qwav := filepath.Join(dir, "quiet.wav")
	if err := ToWav16k(ctx, ff, quiet, qwav); err != nil {
		t.Fatal(err)
	}
	if v, err := MaxVolumeDB(ctx, ff, qwav); err != nil || !errors.Is(CheckLoudness(v, -40), ErrNoSpeech) {
		t.Errorf("silence: %v dB, %v", v, err)
	}
}

func readWav(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil || len(b) < 44 {
		t.Fatalf("read wav: %v (%d bytes)", err, len(b))
	}
	return b
}
