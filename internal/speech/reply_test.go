package speech

import (
	"encoding/json"
	"os"
	"testing"
)

type replyCase struct {
	Name, Raw, Spoken, Screen, Rest, Other string
	FollowUp                               bool
}

func (c replyCase) want() Parts {
	return Parts{Spoken: c.Spoken, Screen: c.Screen, Rest: c.Rest, Other: c.Other}
}

func replyCases(t *testing.T) []replyCase {
	t.Helper()
	data, err := os.ReadFile("../../testdata/reply-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []replyCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	return cases
}

// feedReply writes the chunks one after another and closes the message.
func feedReply(followUp bool, chunks ...string) Parts {
	r := Reply{FollowUp: followUp}
	var total Parts
	for _, chunk := range chunks {
		total = total.Plus(r.Write(chunk))
	}
	return total.Plus(r.Close())
}

// The parts must not depend on how the stream cuts the text, so each case
// runs whole, byte by byte, and cut in two at every byte, also in the middle
// of a character.
func TestReplyCases(t *testing.T) {
	for _, c := range replyCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			if got := SplitReply(c.Raw, c.FollowUp); got != c.want() {
				t.Errorf("whole:\n got  %q\n want %q", got, c.want())
			}
			var singleBytes []string
			for i := range len(c.Raw) {
				singleBytes = append(singleBytes, c.Raw[i:i+1])
			}
			if got := feedReply(c.FollowUp, singleBytes...); got != c.want() {
				t.Errorf("byte by byte:\n got  %q\n want %q", got, c.want())
			}
			for i := range len(c.Raw) + 1 {
				if got := feedReply(c.FollowUp, c.Raw[:i], c.Raw[i:]); got != c.want() {
					t.Fatalf("cut at byte %d:\n got  %q\n want %q", i, got, c.want())
				}
			}
		})
	}
}

// At a sentence start, a mark that joins the next word to the tag means that the
// sentence names the tag.
func TestReplyTagAtASentenceStart(t *testing.T) {
	for _, mark := range []string{".", ",", ";", ":", "!", "?", "…", ")", "]", "}", "/", "-", "<", "'", "’", "”"} {
		voice := "Done. <screen>" + mark + "x is a tag."
		want := Parts{Spoken: voice, Screen: "[done] ok"}
		if got := SplitReply("<spoken>"+voice+"</spoken>\n<screen>[done] ok</screen>", false); got != want {
			t.Errorf("%s\n got  %q\n want %q", mark, got, want)
		}
	}
}

// Quotes that open at the tag stay spoken, also after a finished sentence.
func TestReplyTagInQuotesAfterAMark(t *testing.T) {
	for _, before := range []string{"", "`", `"`, "(", "[", "{", "<", "*", "_", "“", "‘", "'", "/", "=", "—"} {
		voice := `A 5" pipe is done. ` + before + `"<screen>" is a tag.`
		want := Parts{Spoken: voice, Screen: "[done] ok"}
		if got := SplitReply("<spoken>"+voice+"</spoken>\n<screen>[done] ok</screen>", false); got != want {
			t.Errorf("%s\n got  %q\n want %q", before, got, want)
		}
	}
}

// Each write gives out everything that can no longer become a tag, so the
// voice starts early and the screen fills line by line.
func TestReplyReleasesAtOnce(t *testing.T) {
	type step struct {
		chunk string
		want  Parts
	}
	cases := []struct {
		name  string
		steps []step
		end   Parts
	}{
		{"spoken text", []step{
			{"<spoken>Hello there</spo", Parts{Spoken: "Hello there"}},
			{"x", Parts{Spoken: "</spox"}},
		}, Parts{}},
		{"spoken line start", []step{
			{"<spoken>One.\n  <scr", Parts{Spoken: "One.\n"}},
			{"ap> two", Parts{Spoken: "  <scrap> two"}},
			{" <scr", Parts{Spoken: " "}},
			{"een> ", Parts{}}, // the next word decides
			{"as a", Parts{Spoken: "<screen> as a"}},
		}, Parts{}},
		{"voice text at a sentence start", []step{
			{"<spoken>One. ", Parts{Spoken: "One. "}},
			{"[", Parts{}},
			{"a] Two.\n", Parts{Spoken: "[a] Two.\n"}},
			{"- ", Parts{Rest: "- "}},
			{"three", Parts{Rest: "three"}},
		}, Parts{}},
		{"an open quote before a screen waits for the line end", []step{
			{"<spoken>The 5\" pipe <screen>[done] x", Parts{Spoken: "The 5\" pipe "}},
			{" y", Parts{}},
			{"\nz", Parts{Screen: "[done] x y\nz"}},
		}, Parts{}},
		{"an open quote before a named tag waits for the end tag", []step{
			{"<spoken>The 5\" <screen> fails", Parts{Spoken: "The 5\" "}},
			{" now</spoken>", Parts{Spoken: "<screen> fails now"}},
		}, Parts{}},
		{"screen lines", []step{
			{"<spoken>A.</spoken>\n<screen>[done] Built\n- on", Parts{Spoken: "A.", Screen: "[done] Built\n- on"}},
			{"e `x", Parts{Screen: "e `x"}},
			{"` </scre", Parts{Screen: "` "}},
			{"am>", Parts{Screen: "</scream>"}},
		}, Parts{}},
		{"fence text, end tag too", []step{
			{"<screen>```\na", Parts{Screen: "```\na"}},
			{"</screen>", Parts{Screen: "</screen>"}},
		}, Parts{}},
		{"end tag after a stray backtick waits for the line end", []step{
			{"<screen>a ` b</screen> c", Parts{Screen: "a ` b"}},
			{" d", Parts{}},
			{"\ne", Parts{Other: "c d\ne"}},
		}, Parts{}},
		{"end tag after a stray backtick turns out to be code", []step{
			{"<screen>a `b</screen> c", Parts{Screen: "a `b"}},
			{"` d", Parts{Screen: "</screen> c` d"}},
		}, Parts{}},
		{"end tag after a stray backtick at the message end", []step{
			{"<screen>a ` b</screen> c", Parts{Screen: "a ` b"}},
		}, Parts{Other: "c"}},
		{"other text", []step{
			{"Just ", Parts{Other: "Just "}},
			{"<spoken>", Parts{Other: "<spoken>"}},
		}, Parts{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var r Reply
			for i, s := range c.steps {
				if got := r.Write(s.chunk); got != s.want {
					t.Errorf("write %d %q:\n got  %q\n want %q", i, s.chunk, got, s.want)
				}
			}
			if got := r.Close(); got != c.end {
				t.Errorf("close:\n got  %q\n want %q", got, c.end)
			}
		})
	}
}

func TestReplyInSpoken(t *testing.T) {
	var r Reply
	steps := []struct {
		chunk string
		want  bool
	}{
		{" <spok", false},
		{"en>Two tests", true},
		{" fail.</spoke", true},
		{"n>", false},
		{"<screen>x", false},
	}
	for _, s := range steps {
		r.Write(s.chunk)
		if got := r.InSpoken(); got != s.want {
			t.Errorf("after %q: InSpoken = %v, want %v", s.chunk, got, s.want)
		}
	}
	var unclosed Reply
	unclosed.Write("<spoken>Cut off")
	unclosed.Close()
	if unclosed.InSpoken() {
		t.Error("InSpoken is true after Close")
	}
	var stopped Reply
	stopped.Write("<spoken>Two:\n- one")
	if stopped.InSpoken() {
		t.Error("InSpoken is true after the hard stop")
	}
}
