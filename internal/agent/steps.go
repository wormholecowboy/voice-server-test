package agent

import (
	"encoding/json"
	"path"
	"regexp"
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
	return shorten(oneLine(stepText(tool, input)), maxStepText)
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

// inputField returns one text field of a tool call's arguments, or "" when it
// is missing, blank or not a text.
func inputField(input json.RawMessage, name string) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) != nil {
		return cutInputField(input, name)
	}
	var value string
	if json.Unmarshal(fields[name], &value) != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

// cutInputField is inputField for JSON that stops in the middle. The value
// itself may be the part that is cut. A quote inside a JSON text has a
// backslash before it, so a field name in some file's content never matches.
func cutInputField(input json.RawMessage, name string) string {
	m := regexp.MustCompile(`"` + name + `"\s*:\s*"((?:[^"\\]|\\.)*)`).FindSubmatch(input)
	if m == nil {
		return ""
	}
	quoted := string(m[1])
	for {
		var value string
		if json.Unmarshal([]byte(`"`+quoted+`"`), &value) == nil {
			return strings.TrimSpace(value)
		}
		// The cut went through an escape such as \u00e9: drop it.
		escape := strings.LastIndexByte(quoted, '\\')
		if escape < 0 {
			return ""
		}
		quoted = quoted[:escape]
	}
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// shorten returns text with at most limit characters, the last one an
// ellipsis when something was cut.
func shorten(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:limit-1])) + "…"
}
