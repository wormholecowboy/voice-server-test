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
		{name: "no blocks: the voice is not on the built screen twice", raw: "This is sentence one. This is sentence two. This is sentence three.",
			want: Answer{Spoken: "This is sentence one. This is sentence two.", SpokenFallback: true,
				Screen: "[info]\nThis is sentence one. This is sentence two. This is sentence three.", ScreenFallback: true,
				Other: "This is sentence one. This is sentence two. This is sentence three."}},
		{name: "reversed order: the late voice block is other text", raw: "<screen>[done] It is built</screen><spoken>Built.</spoken>",
			want: Answer{Spoken: "It is built.", SpokenFallback: true, Screen: "[done] It is built", Other: "<spoken>Built.</spoken>"}},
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
		{"no Status line", "- ✓ The **first** fact is here\n- See ~/.voice-server/logs for more\n- Third", "",
			[]string{"The first fact is here.", "See ~/.voice-server/logs for more."}},
		{"claim tags in a table", "| Test name here | ✓ |\n| ~ | Second row here |", "",
			[]string{", Test name here , , , , Second row here ,"}},
		{"a ~ or a number range in the text stays", "About 3 ~ 4 tests fail each day.", "", []string{"About 3 ~ 4 tests fail each day."}},
		{"only tokens in the screen: the other text", "[done] ✓", "The other text is here.", []string{"The other text is here."}},
		{"no screen", "", "# A title that is long\nThe **answer** is `42` for now. The third sentence.",
			[]string{"A title that is long.", "The answer is 42 for now."}},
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

func TestBuildScreen(t *testing.T) {
	cases := []struct{ name, spoken, other, want string }{
		{"both", "Port 8080.", "- `listen` is set", "[info]\nPort 8080.\n\n- `listen` is set"},
		{"only other text", "", "Just text.", "[info]\nJust text."},
		{"nothing", "", "", "[info]"},
		{"tags that touch the text", "", "Hi.\n<spoken>Done.</spoken><screen>[done] Built</screen>", "[info]\nHi.\n\nDone.\n\n[done] Built"},
		{"tags named in a sentence", "The <screen> tag is read.", "Both `<spoken>` and </screen> count.", "[info]\nThe  tag is read.\n\nBoth `` and  count."},
	}
	for _, c := range cases {
		if got := BuildScreen(c.spoken, c.other); got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
}
