// Package stage names the pipeline stage an error came from.
package stage

import "errors"

// Stage names, used in errors, HTTP responses and RUN_ERROR codes.
const (
	Upload  = "upload"
	Convert = "convert"
	STT     = "stt"
	Claude  = "claude"
	TTS     = "tts"
	Log     = "log"
)

// ErrNoSpeech means the memo held no speech worth sending to Claude.
var ErrNoSpeech = errors.New("no speech in the recording")

// Error is an error tagged with the stage it came from.
type Error struct {
	Stage string
	Err   error
}

// Error returns the underlying message. The stage travels separately (the
// "stage" field of an HTTP error, the "code" of a RUN_ERROR line).
func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// Wrap tags err with a stage. It returns nil for a nil err and leaves an
// error that already has a stage alone.
func Wrap(name string, err error) error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return err
	}
	return &Error{Stage: name, Err: err}
}

// Of returns the stage of err, or "" if it has none.
func Of(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Stage
	}
	return ""
}
