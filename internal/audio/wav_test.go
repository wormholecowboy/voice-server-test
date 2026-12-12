package audio

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// wavFile writes a PCM wav with n data bytes of value v.
func wavFile(t *testing.T, rate uint32, n int, v byte, extra bool) string {
	t.Helper()
	var b bytes.Buffer
	le32 := func(x uint32) { binary.Write(&b, binary.LittleEndian, x) }
	le16 := func(x uint16) { binary.Write(&b, binary.LittleEndian, x) }
	body := 4 + 24 + 8 + n
	if extra {
		body += 8 + 3 + 1
	}
	b.WriteString("RIFF")
	le32(uint32(body))
	b.WriteString("WAVEfmt ")
	le32(16)
	le16(1)
	le16(1)
	le32(rate)
	le32(rate * 2)
	le16(2)
	le16(16)
	if extra { // an odd-sized chunk to skip, with its pad byte
		b.WriteString("LIST")
		le32(3)
		b.WriteString("abc\x00")
	}
	b.WriteString("data")
	le32(uint32(n))
	b.Write(bytes.Repeat([]byte{v}, n))
	p := filepath.Join(t.TempDir(), "a.wav")
	if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestJoinWAV(t *testing.T) {
	a := wavFile(t, 24000, 4800, 1, false)
	b := wavFile(t, 24000, 2400, 2, true)
	out := filepath.Join(t.TempDir(), "joined.wav")
	if err := JoinWAV(out, []string{a, b}); err != nil {
		t.Fatal(err)
	}
	w, err := ReadWAV(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Data) != 7200 || w.Data[0] != 1 || w.Data[7199] != 2 {
		t.Errorf("data %d bytes", len(w.Data))
	}
	raw, _ := os.ReadFile(out)
	if int(binary.LittleEndian.Uint32(raw[4:8])) != len(raw)-8 {
		t.Errorf("RIFF size %d, file %d", binary.LittleEndian.Uint32(raw[4:8]), len(raw))
	}
	if binary.LittleEndian.Uint32(raw[24:28]) != 24000 {
		t.Error("sample rate not kept")
	}
}

func TestJoinWAVRefusesMixedFormats(t *testing.T) {
	a := wavFile(t, 24000, 10, 1, false)
	b := wavFile(t, 16000, 10, 1, false)
	out := filepath.Join(t.TempDir(), "joined.wav")
	if err := JoinWAV(out, []string{a, b}); err == nil || !strings.Contains(err.Error(), "different format") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("output written anyway")
	}
	bad := filepath.Join(t.TempDir(), "bad.wav")
	os.WriteFile(bad, []byte("RIFF-fake-tts"), 0o600)
	if err := JoinWAV(out, []string{a, bad}); err == nil {
		t.Error("joined a file that is not a wav")
	}
}
