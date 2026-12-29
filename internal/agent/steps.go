package agent

import (
	"bytes"
	"encoding/json"
	"path"
	"strings"
	"unicode/utf8"
)

const (
	// maxSteps is how many step texts a turn keeps for the log.
	maxSteps = 50
	// maxStepText caps one step text, in characters.
	maxStepText = 60
)

// fileVerbs says what a tool does with its file_path.
var fileVerbs = map[string]string{
	"Read":      "Reading ",
	"Edit":      "Editing ",
	"MultiEdit": "Editing ",
	"Write":     "Writing ",
}

// StepText says in a few words what a tool call does, for the live steps and
// the log: "Reading server.go". input is the call's JSON arguments. They may
// be cut short, because the stream keeps only MaxToolText bytes of them.
func StepText(tool string, input json.RawMessage) string {
	return shorten(OneLine(stepText(tool, input)), maxStepText)
}

func stepText(tool string, input json.RawMessage) string {
	if tool == "" {
		tool = "a tool"
	}
	if file := inputField(input, "file_path"); file != "" {
		verb, known := fileVerbs[tool]
		if !known {
			verb = tool + ": "
		}
		return verb + path.Base(file)
	}
	if pattern := inputField(input, "pattern"); pattern != "" {
		return "Searching for " + pattern
	}
	command := inputField(input, "command")
	if command == "" {
		return "Using " + tool
	}
	if description := inputField(input, "description"); description != "" {
		return description
	}
	return "Running " + command
}

// inputField returns one top-level text field of a tool call's arguments, or
// "" when it is missing, blank or not a text. It also reads arguments that
// stop in the middle, even in the middle of this field.
func inputField(input json.RawMessage, name string) string {
	fields := json.NewDecoder(bytes.NewReader(input))
	if start, err := fields.Token(); err != nil || start != json.Delim('{') {
		return ""
	}
	for fields.More() {
		key, err := fields.Token()
		if err != nil {
			return ""
		}
		valueAt := fields.InputOffset()
		var value json.RawMessage
		cut := fields.Decode(&value) != nil
		switch {
		case cut && key == name:
			return cutText(input[valueAt:])
		case cut:
			return ""
		case key == name:
			var text string
			json.Unmarshal(value, &text) // stays "" for another type
			return strings.TrimSpace(text)
		}
	}
	return ""
}

// cutText reads a JSON text that has no end, with the colon before it.
func cutText(rest []byte) string {
	quoted, isText := strings.CutPrefix(strings.TrimLeft(string(rest), ": \t\r\n"), `"`)
	if !isText {
		return ""
	}
	for {
		var text string
		if json.Unmarshal([]byte(`"`+quoted+`"`), &text) == nil {
			return strings.TrimSpace(text)
		}
		// The cut went through an escape such as \u00e9: drop it.
		escape := strings.LastIndexByte(quoted, '\\')
		if escape < 0 {
			return ""
		}
		quoted = quoted[:escape]
	}
}

// OneLine returns text with each run of blanks and line breaks as one blank.
func OneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// shorten returns text with at most limit characters, the last one an
// ellipsis when something was cut.
func shorten(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:limit-1])) + "…"
}
