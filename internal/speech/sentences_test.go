package speech

import (
	"reflect"
	"strings"
	"testing"
)

func whole(text string) []string {
	var s Splitter
	return append(s.Write(text), s.Flush()...)
}

func byteByByte(text string) []string {
	var s Splitter
	var out []string
	for i := 0; i < len(text); i++ {
		out = append(out, s.Write(text[i:i+1])...)
	}
	return append(out, s.Flush()...)
}

func TestSentenceRules(t *testing.T) {
	cases := []struct {
		name, text string
		want       []string
	}{
		{"end marks", "The server is up and running. Do you want the logs? Yes, here they come!",
			[]string{"The server is up and running.", "Do you want the logs?", "Yes, here they come!"}},
		{"closing quote and bracket", `He wrote "the tests pass." Then (it was done.) Next one here.`,
			[]string{`He wrote "the tests pass."`, "Then (it was done.) Next one here."}},
		{"curly quote", "She said “we ship today.” Then we left for the day.",
			[]string{"She said “we ship today.”", "Then we left for the day."}},
		{"line break", "First line without a stop\nsecond line also here",
			[]string{"First line without a stop", "second line also here"}},
		{"abbreviations", "Use a cache, e.g. Redis or memcached. Then talk to Dr. Smith about it.",
			[]string{"Use a cache, e.g. Redis or memcached.", "Then talk to Dr. Smith about it."}},
		{"vs etc i.e", "Compare Go vs. Rust, i.e. speed, etc. and more. That is the plan for now.",
			[]string{"Compare Go vs. Rust, i.e. speed, etc. and more.", "That is the plan for now."}},
		{"dots inside words", "Version v1.0 of main.go runs on 3.5 GHz at example.com today. Fine indeed now.",
			[]string{"Version v1.0 of main.go runs on 3.5 GHz at example.com today.", "Fine indeed now."}},
		{"short merged", "Sure. I will check the config file now.",
			[]string{"Sure. I will check the config file now."}},
		{"short flushed alone", "Okay.", []string{"Okay."}},
		{"short at end joins flush", "This is a long enough sentence. Done.",
			[]string{"This is a long enough sentence.", "Done."}},
		{"trailing stop held to flush", "It ends here with a stop.", []string{"It ends here with a stop."}},
		{"two marks", "Really, is that so?! Yes it truly is the case.",
			[]string{"Really, is that so?!", "Yes it truly is the case."}},
		{"empty", "  \n ", nil},
	}
	for _, c := range cases {
		if got := whole(c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
		if got := byteByByte(c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s byte by byte: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSentenceTrailingDotWaits(t *testing.T) {
	var s Splitter
	if got := s.Write("This sentence is long enough."); len(got) != 0 {
		t.Errorf("emitted before whitespace: %q", got)
	}
	if got := s.Write(" Next"); !reflect.DeepEqual(got, []string{"This sentence is long enough."}) {
		t.Errorf("got %q", got)
	}
	if got := s.Write("4.5"); len(got) != 0 {
		t.Errorf("decimal split: %q", got)
	}
	if got := s.Flush(); !reflect.DeepEqual(got, []string{"Next4.5"}) {
		t.Errorf("flush %q", got)
	}
}

func TestSentenceWholeEqualsBytes(t *testing.T) {
	text := strings.Repeat("Let me check the config files. It is in main.go, v2.1.3 (see e.g. README.md)! Done?\n", 3)
	if a, b := whole(text), byteByByte(text); !reflect.DeepEqual(a, b) {
		t.Errorf("whole %q\nbytes %q", a, b)
	}
}

func TestSplitterKeepsShortSentences(t *testing.T) {
	s := Splitter{KeepShort: true}
	got := append(s.Write("Yes. Two tests fail. The names are on "), s.Flush()...)
	// Still true after a Flush.
	got = append(append(got, s.Write("No. It works. ")...), s.Flush()...)
	want := []string{"Yes.", "Two tests fail.", "The names are on", "No.", "It works."}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
