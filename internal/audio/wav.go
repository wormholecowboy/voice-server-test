package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

// WAV is the format and samples of one wav file.
type WAV struct {
	Fmt  []byte // the "fmt " chunk body, kept as written
	Data []byte // the "data" chunk body
}

// ReadWAV reads a RIFF/WAVE file's fmt and data chunks; other chunks are skipped.
func ReadWAV(path string) (WAV, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return WAV{}, err
	}
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return WAV{}, fmt.Errorf("%s: not a wav file", path)
	}
	var w WAV
	for p := 12; p+8 <= len(b); {
		id := string(b[p : p+4])
		size := int(binary.LittleEndian.Uint32(b[p+4 : p+8]))
		body := b[p+8:]
		if size > len(body) {
			if id != "data" {
				return WAV{}, fmt.Errorf("%s: %q chunk runs past the end", path, id)
			}
			size = len(body) // a writer that never filled in the size
		}
		switch id {
		case "fmt ":
			w.Fmt = body[:size]
		case "data":
			w.Data = body[:size]
		}
		p += 8 + size + size%2 // chunks are padded to an even size
	}
	if len(w.Fmt) < 16 || w.Data == nil {
		return WAV{}, fmt.Errorf("%s: no fmt or data chunk", path)
	}
	return w, nil
}

// IsWhole reports whether path is a wav file that JoinWAV wrote to its end. A
// power loss can leave it empty or cut.
func IsWhole(path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && len(b) > 8 && string(b[:4]) == "RIFF" && int64(binary.LittleEndian.Uint32(b[4:8]))+8 == int64(len(b))
}

// JoinWAV writes the samples of inputs, in order, as one wav at out. Every
// input must have the same format (Kokoro writes 24 kHz mono 16-bit), so
// their data chunks join under one header.
func JoinWAV(out string, inputs []string) error {
	if len(inputs) == 0 {
		return errors.New("join wav: no inputs")
	}
	var fmtChunk []byte
	var data bytes.Buffer
	for i, in := range inputs {
		w, err := ReadWAV(in)
		if err != nil {
			return fmt.Errorf("join wav: %w", err)
		}
		if i == 0 {
			fmtChunk = w.Fmt
		} else if !bytes.Equal(w.Fmt, fmtChunk) {
			return fmt.Errorf("join wav: %s has a different format from %s", in, inputs[0])
		}
		data.Write(w.Data)
	}
	pad := data.Len() % 2
	total := 4 + 8 + len(fmtChunk) + len(fmtChunk)%2 + 8 + data.Len() + pad
	if int64(total) > 1<<32-1 {
		return errors.New("join wav: too long")
	}
	var b bytes.Buffer
	le := func(v uint32) { binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	le(uint32(total))
	b.WriteString("WAVE")
	b.WriteString("fmt ")
	le(uint32(len(fmtChunk)))
	b.Write(fmtChunk)
	if len(fmtChunk)%2 == 1 {
		b.WriteByte(0)
	}
	b.WriteString("data")
	le(uint32(data.Len()))
	b.Write(data.Bytes())
	if pad == 1 {
		b.WriteByte(0)
	}
	if err := writeWhole(out, b.Bytes()); err != nil {
		return fmt.Errorf("join wav: %w", err)
	}
	return nil
}

// CopyFile writes the bytes of in to out, whatever their format is.
func CopyFile(out, in string) error {
	b, err := os.ReadFile(in)
	if err == nil {
		err = writeWhole(out, b)
	}
	if err != nil {
		return fmt.Errorf("copy audio: %w", err)
	}
	return nil
}

// writeWhole writes b to out so that a crash or a full disk never leaves half
// a file there. It does not sync, so a power loss still can.
func writeWhole(out string, b []byte) error {
	tmp := out + ".tmp"
	err := os.WriteFile(tmp, b, 0o600)
	if err == nil {
		err = os.Rename(tmp, out)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
