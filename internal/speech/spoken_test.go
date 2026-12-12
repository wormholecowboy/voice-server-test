package speech

import (
	"strings"
	"testing"
)

// feed writes chunks one after another and closes, returning the totals.
func feed(chunks ...string) (spoken, display string) {
	var s Spoken
	var sp, disp strings.Builder
	for _, c := range chunks {
		a, b := s.Write(c)
		sp.WriteString(a)
		disp.WriteString(b)
	}
	a, b := s.Close()
	return sp.String() + a, disp.String() + b
}

func TestSpokenBasic(t *testing.T) {
	sp, disp := feed("<spoken>Short answer.</spoken>\n\nThe full answer.")
	if sp != "Short answer." || disp != "The full answer." {
		t.Errorf("spoken %q display %q", sp, disp)
	}
}

func TestSpokenSplitAtEveryByte(t *testing.T) {
	text := "  <spoken>It is on port 8080. Want more?</spoken>\n\nSee `main.go` and </spoken> here."
	wantSp, wantDisp := "It is on port 8080. Want more?", "See `main.go` and </spoken> here."
	for i := 0; i <= len(text); i++ {
		sp, disp := feed(text[:i], text[i:])
		if sp != wantSp || disp != wantDisp {
			t.Fatalf("split at %d: spoken %q display %q", i, sp, disp)
		}
	}
	// One byte at a time too.
	chunks := strings.Split(text, "")
	if sp, disp := feed(chunks...); sp != wantSp || disp != wantDisp {
		t.Errorf("byte by byte: spoken %q display %q", sp, disp)
	}
}

func TestSpokenHoldsOnlyAPossibleTag(t *testing.T) {
	var s Spoken
	if sp, _ := s.Write("<spoken>Hello there</spo"); sp != "Hello there" {
		t.Errorf("first write spoken %q", sp)
	}
	// "</spo" + "x" cannot be the closing tag, so it is released.
	if sp, _ := s.Write("x"); sp != "</spox" {
		t.Errorf("released %q", sp)
	}
	if !s.InBlock() {
		t.Error("left the block too early")
	}
}

func TestSpokenMissingBlockIsDisplay(t *testing.T) {
	sp, disp := feed("Just ", "an answer.")
	if sp != "" || disp != "Just an answer." {
		t.Errorf("spoken %q display %q", sp, disp)
	}
	// A partial tag that turns out not to be one is display too.
	if sp, disp := feed("<spo", "il>x"); sp != "" || disp != "<spoil>x" {
		t.Errorf("spoken %q display %q", sp, disp)
	}
}

func TestSpokenLateOrSecondBlockIsDisplay(t *testing.T) {
	late := "This answer explains the parser: <spoken>x</spoken>"
	if sp, disp := feed(late); sp != "" || disp != late {
		t.Errorf("late tag: spoken %q display %q", sp, disp)
	}
	pad := strings.Repeat(" ", 40) + "<spoken>x</spoken>"
	if sp, _ := feed(pad); sp != "" {
		t.Errorf("tag after 40 characters spoken %q", sp)
	}
	sp, disp := feed("<spoken>One.</spoken> Then <spoken>two</spoken>.")
	if sp != "One." || disp != "Then <spoken>two</spoken>." {
		t.Errorf("second block: spoken %q display %q", sp, disp)
	}
}

func TestSpokenUnclosedBlockClosedByClose(t *testing.T) {
	var s Spoken
	sp, _ := s.Write("<spoken>Cut off mid </spok")
	sp2, disp := s.Close()
	if sp+sp2 != "Cut off mid </spok" || disp != "" {
		t.Errorf("spoken %q display %q", sp+sp2, disp)
	}
}

func TestSplitEqualsWriteAndClose(t *testing.T) {
	for _, text := range []string{
		"<spoken>A.</spoken>\nB.",
		"no block",
		"<spoken>unclosed",
		"   ",
		"",
		"<spo",
	} {
		sp, disp := Split(text)
		var s Spoken
		a, b := s.Write(text)
		c, d := s.Close()
		if sp != a+c || disp != b+d {
			t.Errorf("%q: Split %q/%q, Write+Close %q/%q", text, sp, disp, a+c, b+d)
		}
	}
}

func TestSpokenNeverPassesItsTags(t *testing.T) {
	sp, disp := Split("<spoken>Hi.</spoken>")
	if strings.Contains(sp+disp, "spoken>") {
		t.Errorf("tags leaked: %q %q", sp, disp)
	}
}
