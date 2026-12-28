package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStepText(t *testing.T) {
	cases := []struct{ name, tool, input, want string }{
		{"read", "Read", `{"file_path":"/repo/internal/server/server.go","offset":3}`, "Reading server.go"},
		{"edit", "Edit", `{"file_path":"/repo/a b.md"}`, "Editing a b.md"},
		{"multi edit", "MultiEdit", `{"file_path":"x.go"}`, "Editing x.go"},
		{"write", "Write", `{"file_path":"/repo/x.go","content":"\"file_path\": \"/no.go\""}`, "Writing x.go"},
		{"another tool with a file", "Inspect", `{"file_path":"/repo/x.go"}`, "Inspect: x.go"},
		{"search", "Grep", `{"pattern":"func main","path":"/repo"}`, "Searching for func main"},
		{"file search", "Glob", `{"pattern":"**/*.go"}`, "Searching for **/*.go"},
		{"shell with its description", "Bash", `{"command":"go test ./...","description":"Run the tests"}`, "Run the tests"},
		{"shell without one", "Bash", `{"command":"go test ./...\n  | tail","description":" "}`, "Running go test ./... | tail"},
		{"a description alone is no shell step", "Task", `{"description":"Look around","prompt":"x"}`, "Using Task"},
		{"nothing known", "WebSearch", `{"query":"x"}`, "Using WebSearch"},
		{"wrong types", "Read", `{"file_path":7,"pattern":null,"command":["a"]}`, "Using Read"},
		{"no arguments", "Read", ``, "Using Read"},
		{"null", "Read", `null`, "Using Read"},
		{"no name", "", `{}`, "Using a tool"},
		{"cut after the field, with spaces", "Read", `{ "file_path" : "/repo/x.go", "limit": 1`, "Reading x.go"},
		{"cut in the value, with spaces", "Read", `{"file_path": "/repo/x.g`, "Reading x.g"},
		{"cut after a nested field", "Tool", `{"ops":[{"pattern":"nested"}],"body":"cut`, "Using Tool"},
		{"cut in a nested field", "Tool", `{"ops":[{"pattern":"nested"},{"pattern":"ne`, "Using Tool"},
		{"cut before the value", "Read", `{"file_path"`, "Using Read"},
		{"cut in a value of another type", "Read", `{"file_path":["/repo/x`, "Using Read"},
		{"arguments that are no object", "Read", `["file_path","/repo/x.go"]`, "Using Read"},
		{"cut after the field", "Write", `{"file_path":"/repo/x.go","content":"abc`, "Writing x.go"},
		{"cut in the content, which names the field", "Write", `{"content":"{\"file_path\": \"/no.go\"} and`, "Using Write"},
		{"cut in the value", "Bash", `{"command":"echo \"one\" tw`, `Running echo "one" tw`},
		{"cut in an escape", "Bash", `{"command":"echo caf\u00`, "Running echo caf"},
		{"cut after a backslash", "Bash", `{"command":"echo a\`, "Running echo a"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := StepText(c.tool, json.RawMessage(c.input)); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// The limit is in characters, not in bytes.
func TestStepTextIsCutAt60(t *testing.T) {
	step := func(description string) string {
		return StepText("Bash", json.RawMessage(`{"command":"x","description":`+quote(description)+`}`))
	}
	if whole := strings.Repeat("é", 60); step(whole) != whole {
		t.Errorf("60 characters came back as %q", step(whole))
	}
	got := step(strings.Repeat("é", 61))
	if utf8.RuneCountInString(got) != 60 || got != strings.Repeat("é", 59)+"…" {
		t.Errorf("61 characters came back as %d: %q", utf8.RuneCountInString(got), got)
	}
	if got := step(strings.Repeat("a", 58) + " bcd"); got != strings.Repeat("a", 58)+"…" {
		t.Errorf("a cut after a space came back as %q", got)
	}
}
