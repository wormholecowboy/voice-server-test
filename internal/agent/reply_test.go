package agent

import (
	"reflect"
	"strings"
	"testing"
)

func TestSplitReply(t *testing.T) {
	cases := []struct {
		name, raw string
		followUp  bool
		want      Answer
	}{
		{name: "both blocks", raw: "<spoken>Port 8080.</spoken>\n<screen>\n[done] Port 8080\n</screen>",
			want: Answer{Spoken: "Port 8080.", Screen: "[done] Port 8080"}},
		{name: "no screen", raw: "<spoken>Port 8080.</spoken>\n\nIt listens on `127.0.0.1:8080`.",
			want: Answer{Spoken: "Port 8080.", Screen: "[info]\nPort 8080.\n\nIt listens on `127.0.0.1:8080`.", ScreenFallback: true, Other: "It listens on `127.0.0.1:8080`."}},
		{name: "only a voice block: its text is not copied to the other text", raw: "<spoken>Only spoken.</spoken>",
			want: Answer{Spoken: "Only spoken.", Screen: "[info]\nOnly spoken.", ScreenFallback: true}},
		{name: "an empty screen block is no screen", raw: "<spoken>Port 8080.</spoken><screen> \n</screen>",
			want: Answer{Spoken: "Port 8080.", Screen: "[info]\nPort 8080.", ScreenFallback: true}},
		{name: "a blank voice block is no voice block", raw: "<spoken>\n </spoken>\n<screen>[done] It is built</screen> \n",
			want: Answer{Spoken: "It is built.", SpokenFallback: true, Screen: "[done] It is built"}},
		{name: "no blocks: the voice is not on the built screen twice", raw: "This is sentence one. This is sentence two. This is sentence three.",
			want: Answer{Spoken: "This is sentence one. This is sentence two.", SpokenFallback: true,
				Screen: "[info]\nThis is sentence one. This is sentence two. This is sentence three.", ScreenFallback: true,
				Other: "This is sentence one. This is sentence two. This is sentence three."}},
		{name: "reversed order: the late voice block is other text", raw: "<screen>[done] It is built</screen><spoken>Built.</spoken>",
			want: Answer{Spoken: "It is built.", SpokenFallback: true, Screen: "[done] It is built", Other: "<spoken>Built.</spoken>"}},
		{name: "only a status in the voice: its text is spoken", raw: "<spoken>[done] It is built</spoken>",
			want: Answer{Spoken: "It is built", Screen: "[info]\nIt is built", ScreenFallback: true}},
		{name: "no screen tag: the other text goes under the status", raw: "<spoken>Two fail.\n[failed] 2 tests</spoken> More.",
			want: Answer{Spoken: "Two fail.", Screen: "[failed] 2 tests\n\nMore.", ScreenFallback: true, Other: "More."}},
		{name: "no screen tag: the status goes on top", raw: "<spoken>Two fail:\n- one\n- two\n[failed] 2 tests\nFix one first.</spoken>",
			want: Answer{Spoken: "Two fail:", Screen: "[failed] 2 tests\nFix one first.\n\n- one\n- two", ScreenFallback: true}},
		{name: "no screen tag, and tags in the other text", raw: "<spoken>Two fail.\n[failed] 2 tests</spoken> <spoken>More.</spoken>",
			want: Answer{Spoken: "Two fail.", Screen: "[failed] 2 tests\n\nMore.", ScreenFallback: true, Other: "<spoken>More.</spoken>"}},
		{name: "a status in a code fence is no status", raw: "<spoken>The log says:\n```\nstart\n[info] listening\n```\nAll is well.</spoken>",
			want: Answer{Spoken: "The log says:", Screen: "[info]\nThe log says:\n\n```\nstart\n[info] listening\n```\nAll is well.", ScreenFallback: true}},
		{name: "a status after a code fence", raw: "<spoken>Run:\n```\ngo test\n```\n[done] Built</spoken>",
			want: Answer{Spoken: "Run:", Screen: "[done] Built\n\n```\ngo test\n```", ScreenFallback: true}},
		{name: "a status after a fence on one line", raw: "<spoken>Run:\n```go test```\n[done] Built</spoken>",
			want: Answer{Spoken: "Run:", Screen: "[done] Built\n\n```go test```", ScreenFallback: true}},
		{name: "a status in an indented fence is no status", raw: "<spoken>Two:\n- a\n  ```\n[info] x\n  ```</spoken>",
			want: Answer{Spoken: "Two:", Screen: "[info]\nTwo:\n\n- a\n  ```\n[info] x\n  ```", ScreenFallback: true}},
		{name: "a status in the rest stays in its place under a real screen", raw: "<spoken>Two:\n- a\n[info] b\n- c\n<screen>[done] ok</screen>",
			want: Answer{Spoken: "Two:", Screen: "[done] ok\n\n- a\n[info] b\n- c"}},
		{name: "a voice that is only a list, and other text", raw: "<spoken>\n- The first thing is here\n- The second thing is here</spoken> More.",
			want: Answer{Spoken: "The first thing is here. The second thing is here.", SpokenFallback: true,
				Screen: "[info]\n- The first thing is here\n- The second thing is here\n\nMore.", ScreenFallback: true, Other: "More."}},
		{name: "a voice that is too long", raw: "<spoken>One. Two. Three. Four. Five. Six. Seven.</spoken><screen>[done] Seven</screen>",
			want: Answer{Spoken: "One. Two. Three. Four. Five. Six.", Screen: "[done] Seven\n\nSeven."}},
		{name: "follow-up with a long voice", raw: "<spoken>One. Two. Three. Four. Five. Six. Seven.\n- Eight.</spoken>", followUp: true,
			want: Answer{Spoken: "One. Two. Three. Four. Five. Six. Seven.\n- Eight."}},
		{name: "empty", raw: "", want: Answer{Screen: "[info]", ScreenFallback: true}},
		{name: "follow-up", raw: "<spoken>Port 8080.</spoken>", followUp: true, want: Answer{Spoken: "Port 8080."}},
		{name: "follow-up with a screen", raw: "<spoken>Port 8080.</spoken><screen>[done] Port</screen> More.", followUp: true,
			want: Answer{Spoken: "Port 8080.", Other: "[done] Port\n\nMore."}},
		{name: "follow-up with only a screen: the voice reads its status", raw: "<screen>[done] Port 8080\n- one\n- two</screen>", followUp: true,
			want: Answer{Spoken: "Port 8080.", SpokenFallback: true, Other: "[done] Port 8080\n- one\n- two"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := SplitReply(c.raw, c.followUp)
			if joined := strings.Join(got.fallback, " "); got.SpokenFallback && joined != got.Spoken || !got.SpokenFallback && joined != "" {
				t.Errorf("fallback sentences %q, spoken %q", got.fallback, got.Spoken)
			}
			got.fallback = nil
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("\n got  %+v\n want %+v", got, c.want)
			}
		})
	}
}

func TestStatusLine(t *testing.T) {
	cases := []struct {
		screen, token, text string
		ok                  bool
	}{
		{"[done] Built and pushed\n\n## Facts", "[done]", "Built and pushed", true},
		{"\n  \n[needs-you] Pick one\r\nmore", "[needs-you]", "Pick one", true},
		{"[failed]", "[failed]", "", true},
		{"[info] x", "[info]", "x", true},
		{"## Facts\n[done] Built", "", "", false},
		{"[ok] Built", "", "", false},
		{"It is [done]", "", "", false},
		{"[done]: Built", "[done]", "Built", true},
		{"[done] : Built", "[done]", "Built", true},
		{"", "", "", false},
	}
	for _, c := range cases {
		if token, text, ok := StatusLine(c.screen); token != c.token || text != c.text || ok != c.ok {
			t.Errorf("%q: %q %q %v", c.screen, token, text, ok)
		}
	}
}

func TestFallbackSpoken(t *testing.T) {
	cases := []struct {
		name, screen, other string
		want                []string
	}{
		{"the status text, all of it, and nothing else", "[failed] The build stopped early. It has two errors. Both are in `main.go`.\n- one more line here", "Other text here.",
			[]string{"The build stopped early.", "It has two errors. Both are in main.go."}},
		{"no status text: two sentences of the screen", "[done]\n\n- ✓ The first fact is here\n- ~ The second fact is here\n- ✗ The third fact is here", "Other text here.",
			[]string{"The first fact is here.", "The second fact is here."}},
		{"no Status line", "- ✗ The **first** fact is here\n- See ~/.voice-server/logs for more\n- Third", "",
			[]string{"The first fact is here.", "See ~/.voice-server/logs for more."}},
		{"two rows of a table, without its rule and its claim tags", "| Name of the test | State |\n|---|:-:|\n|TestJoin in the audio package|~|\n| ~ | ✗ third row, and it is long |", "",
			[]string{"Name of the test, State.", "TestJoin in the audio package."}},
		{"a cell with only a tag", "| Name of the test | ✓ |\n| ✗ | Name of another test |", "",
			[]string{"Name of the test. Name of another test."}},
		{"a table with no outer pipes", "Test in audio | State\n--- | ---\nTestJoin in the audio package | ~\n\nA line with a | in it", "",
			[]string{"Test in audio, State.", "TestJoin in the audio package."}},
		{"claim tags in table cells", "|~|The first cell is here|~ and the last|\n| ✗ no | ~/.voice-server is here |", "",
			[]string{"The first cell is here, and the last.", "no, ~/.voice-server is here."}},
		{"each kind of list item", "1. ~ The first fact is here\r\n  * ~ The second fact is here", "",
			[]string{"The first fact is here.", "The second fact is here."}},
		{"the last kinds of list item", "2) ~\tThe first fact is here\n+ ~\n- ~ The second fact is here", "",
			[]string{"The first fact is here.", "The second fact is here."}},
		{"a ~ that means about stays", "~ 5 minutes per run are needed. About 3 ~ 4 tests fail.", "",
			[]string{"~ 5 minutes per run are needed.", "About 3 ~ 4 tests fail."}},
		{"headings are not spoken", "[done]\n\n## Facts\n- One fact stands here\n###### Next\nFix the first test now", "",
			[]string{"One fact stands here.", "Fix the first test now."}},
		{"a heading with no space", "[done]\n##Facts\n- One fact stands here", "", []string{"One fact stands here."}},
		{"a line with a number sign is no heading", "[done]\n#123 is still broken today and more\nA second line is here now", "",
			[]string{"#123 is still broken today and more.", "A second line is here now."}},
		{"a status written as a heading", "## [done] All tests pass now\n- Fact one is this here", "",
			[]string{"All tests pass now. Fact one is this here."}},
		{"only headings", "## Facts", "# All tests pass now", []string{"Facts."}},
		{"a screen with only a heading: the other text", "## Facts\n#", "The other text is here.", []string{"The other text is here."}},
		{"a number sign in the status text", "[failed] #123 is still broken today", "", []string{"#123 is still broken today."}},
		{"only tokens in the screen: the other text", "[done] ✓", "The other text is here.", []string{"The other text is here."}},
		{"no screen", "", "The **answer** is `42` for now. The second one is `43` here. The third sentence.",
			[]string{"The answer is 42 for now.", "The second one is 43 here."}},
		{"a heading right after a tag", "", "Here is my full answer to you.\n<screen>## Facts\n- One fact stands here", []string{"Here is my full answer to you.", "One fact stands here."}},
		{"only a heading in the other text", "", "## All tests pass now", []string{"All tests pass now."}},
		{"tags in the other text", "", "Here it is:<spoken>The tests are green now.</spoken><screen>[done] Tests are green</screen>",
			[]string{"Here it is: The tests are green now.", "Tests are green."}},
		{"nothing to say", " \n", "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := FallbackSpoken(c.screen, c.other); !reflect.DeepEqual(got, c.want) {
				t.Errorf("\n got  %q\n want %q", got, c.want)
			}
		})
	}
}

// A table ends at the first line with no pipe, and a plain rule makes no table.
func TestTableRows(t *testing.T) {
	cases := []struct {
		text string
		want []bool
	}{
		{"a | b\n--- | ---\nc | d\n\ne | f", []bool{true, true, true, false, false}},
		{"a | b\n---\nc | d", []bool{false, false, false}},
		{"text\n| a |\ntext", []bool{false, true, false}},
		{"--- | ---", []bool{true}},
	}
	for _, c := range cases {
		if got := TableRows(strings.Split(c.text, "\n")); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %v, want %v", c.text, got, c.want)
		}
	}
}

// Blank texts leave no gap, and the texts keep their own line breaks.
func TestJoinTexts(t *testing.T) {
	if got := joinTexts("", " \n", "\na\nb\n", "\t", "c "); got != "a\nb\n\nc" {
		t.Errorf("got %q", got)
	}
}

func TestBuildScreen(t *testing.T) {
	cases := []struct{ name, spoken, other, want string }{
		{"both", "Port 8080.", "- `listen` is set", "[info]\nPort 8080.\n\n- `listen` is set"},
		{"only other text", "", "Just text.", "[info]\nJust text."},
		{"nothing", "", "", "[info]"},
		{"tags that touch the text", "", "Hi.\n<spoken>Done.</spoken><screen>[done] Built</screen>", "[info]\nHi.\n\nDone.\n\n[done] Built"},
		{"tags between punctuation in a sentence", "", "It reads (<screen>), not <spoken>, aloud, and \"</screen>\" too.", "[info]\nIt reads (), not , aloud, and \"\" too."},
		{"tags at each punctuation", "", "It is in <screen>. Is it <spoken>? See [<screen>] '<spoken>' “<screen>” ‘<spoken>’ **<screen>** _<screen>_ and <spoken>/<screen>; <screen>: <screen>!",
			"[info]\nIt is in . Is it ? See [] '' “” ‘’ **** __ and /; : !"},
		{"bold text that ends at a tag", "", "Hi. <spoken>It is **done**</spoken> More text", "[info]\nHi. \nIt is **done**\n More text"},
		{"a tag after a code fence", "", "Hi.\n```\nx\n```</spoken><screen>[done] Built", "[info]\nHi.\n```\nx\n```\n\n[done] Built"},
		{"a tag in code with two backticks", "", "Use ``<screen>`` in it.", "[info]\nUse ```` in it."},
		{"a stray backtick on an earlier line", "", "Use a ` here.\nDone.</spoken><screen>[done] Built", "[info]\nUse a ` here.\nDone.\n\n[done] Built"},
		{"a tag after inline code", "", "It is in `x`</spoken>More text", "[info]\nIt is in `x`\nMore text"},
		{"tags at line ends", "", "Hi.\n<spoken>\nDone.\n</spoken>\r\n<screen>\n[done] Built\n</screen>", "[info]\nHi.\n\nDone.\n\r\n\n[done] Built"},
		{"tags named in a sentence", "The <screen> tag is read.", "Both `<spoken>` and </screen> count.", "[info]\nThe  tag is read.\n\nBoth `` and  count."},
	}
	for _, c := range cases {
		if got := BuildScreen(c.spoken, c.other); got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
}
