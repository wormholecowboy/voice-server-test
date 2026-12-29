package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/wormholecowboy/voice-server-test/internal/agent"
	"github.com/wormholecowboy/voice-server-test/internal/agui"
	"github.com/wormholecowboy/voice-server-test/internal/speech"
	"github.com/wormholecowboy/voice-server-test/internal/tts"
)

// The limits of the PRD (R12) for one screen.
const (
	maxBullets = 8
	maxColumns = 4
)

// minRepeat is how many words a sentence needs before it counts as repeated:
// "Yes." can stand in the voice and on the screen.
const minRepeat = 3

// shape is what one reply looks like. The first part has rules (problems), the
// second is only information.
type shape struct {
	hasSpoken, hasScreen bool // Claude wrote the block
	hasStatus            bool // the first line of the screen is a Status line
	bullets, columns     int
	repeated             []string // sentences of the voice that the screen has too
	hasStrayTag          bool     // the tag of a block did not count
	hasEndTag            bool     // the screen went on past its </screen>
	hasOpenCode          bool     // a code block that never closes, so it holds the rest of the screen

	words, sentences int // of the voice
	questions        int // under "## Question", the choices not counted
	nextLines        int // under "## Next"
}

// shapeOf reads the shape of a reply from the log line of its turn.
func shapeOf(result agui.TurnResult) shape {
	got := shape{
		hasSpoken: !result.SpokenFallback && result.ScreenSpoken != "",
		hasScreen: !result.ScreenFallback,
		words:     len(strings.Fields(result.ScreenSpoken)),
	}
	// Reply holds the text of earlier messages too. A <spoken> there does no harm
	// to an answer that has both blocks, but the text of a second screen is lost.
	isHalf := !got.hasSpoken || !got.hasScreen
	hasTag := strings.Contains(result.Reply, "<spoken>") || strings.Contains(result.Reply, "<screen>")
	got.hasStrayTag = isHalf && hasTag || strings.Contains(notATag.ReplaceAllString(result.Reply, ""), "<screen>")
	got.hasEndTag = strings.Contains(notATag.ReplaceAllString(result.Screen, ""), "</screen>")
	_, _, got.hasStatus = agent.StatusLine(result.Screen)

	var onScreen []wording
	see := func(text string) {
		for _, sentence := range sentencesOf(text) {
			onScreen = append(onScreen, wordingOf(sentence))
		}
	}
	section := ""
	lines, isClosed := proseLines(result.Screen)
	got.hasOpenCode = !isClosed
	isRow := agent.TableRows(lines)
	for i, line := range lines {
		line = strings.TrimSpace(line)
		inQuestion := strings.HasPrefix(section, "question")
		if mark := heading.FindString(line); mark != "" {
			title := line[len(mark):]
			see(title)
			// "### Q1" is a part of "## Question", and "## Q1: Which one?" stands in its place.
			if handle.MatchString(title) && (inQuestion || strings.Contains(title, "?")) {
				section = "question"
				if strings.Contains(title, "?") {
					got.questions++
				}
				continue
			}
			section = plainWords(title)
			continue
		}
		texts := []string{line}
		isItem := listItem.MatchString(line)
		switch {
		case isRow[i]:
			texts = cells(line)
			if isHead := i == 0 || !isRow[i-1]; isHead { // a pipe in a row below can be code
				got.columns = max(got.columns, len(texts))
			}
		case bullet.MatchString(line), isItem && !inQuestion: // the choices are no facts
			got.bullets++
		}
		if _, text, isStatus := agent.StatusLine(line); isStatus {
			texts = []string{text}
		}
		if inQuestion && !isItem && strings.Contains(line, "?") {
			got.questions++
		}
		if section == "next" && line != "" {
			got.nextLines++
		}
		for _, text := range texts {
			see(text)
		}
	}
	for _, sentence := range sentencesOf(result.ScreenSpoken) {
		got.sentences++
		// The server makes a missing block from the other one.
		isClaudes := got.hasSpoken && got.hasScreen
		if isClaudes && slices.ContainsFunc(onScreen, wordingOf(sentence).repeats) {
			got.repeated = append(got.repeated, sentence)
		}
	}
	return got
}

// problems are the rules that the reply breaks (G4 of the PRD). None: it is good.
func (s shape) problems() []string {
	var found []string
	add := func(isBroken bool, format string, values ...any) {
		if isBroken {
			found = append(found, fmt.Sprintf(format, values...))
		}
	}
	add(!s.hasSpoken, "no <spoken> block")
	add(!s.hasScreen, "no <screen> block")
	add(s.hasScreen && !s.hasStatus, "no Status line first") // the server puts one on its own screen
	add(s.bullets > maxBullets, "%d bullets, at most %d", s.bullets, maxBullets)
	add(s.columns > maxColumns, "%d table columns, at most %d", s.columns, maxColumns)
	for _, sentence := range s.repeated {
		add(true, "voice and screen both say %q", sentence)
	}
	add(s.hasStrayTag, "a block does not count: text before it or between the blocks, the wrong order, or a second screen")
	add(s.hasEndTag, "a </screen> is on the screen, with the text after it")
	add(s.hasOpenCode, "a code block on the screen never closes")
	return found
}

const tagName = `<(?:spoken|screen)>`

var (
	heading  = regexp.MustCompile(`^#{1,6}\s+`)
	bullet   = regexp.MustCompile(`^(?:[-*+]|•)\s+`)
	listItem = regexp.MustCompile(`^(?:[-*+•]|\d+[.)])\s+`)
	handle   = regexp.MustCompile(`^\W*Q\d`)
	// notATag is a tag that the text only names: in code, or as a word of a
	// sentence, as in "the app reads <screen> as a tag".
	notATag = regexp.MustCompile("(?s)```.*?```|`[^`\n]*`|" + `\*` + tagName + `\*|"` + tagName + `"|[\s(\[](?:` + tagName + `/)?` + tagName + `(?:[)\].,;:!?/]| [a-z]|\z)`)
)

// proseLines are the lines of a screen outside its code blocks, with an empty
// line for each line of code. isClosed is false when the last code block does
// not end.
func proseLines(screen string) (lines []string, isClosed bool) {
	inFence := false
	for _, line := range strings.Split(screen, "\n") {
		isFence := strings.HasPrefix(strings.TrimSpace(line), "```")
		isOneLine := strings.Count(line, "```") > 1 // ```make test```
		if isFence && !isOneLine {
			inFence = !inFence
		}
		if isFence || inFence {
			line = ""
		}
		lines = append(lines, line)
	}
	return lines, !inFence
}

// cells cuts a table row at its pipes. A pipe after a backslash is text.
func cells(row string) []string {
	const escaped = "\x00"
	row = strings.ReplaceAll(strings.TrimSpace(row), `\|`, escaped)
	row = strings.TrimSuffix(strings.TrimPrefix(row, "|"), "|")
	var out []string
	for _, cell := range strings.Split(row, "|") {
		out = append(out, strings.TrimSpace(strings.ReplaceAll(cell, escaped, "|")))
	}
	return out
}

// sentencesOf cuts Markdown into sentences the way the voice does, but a short
// one is not joined to the next.
func sentencesOf(markdown string) []string {
	splitter := speech.Splitter{KeepShort: true}
	return append(splitter.Write(tts.SpeechText(markdown)), splitter.Flush()...)
}

// label is the short text before a colon at the start of a sentence, such as
// "Bug: " or "Q1 (Important): ".
var label = regexp.MustCompile(`^[^:]{1,40}:\s+`)

// wording is what a sentence says, to compare it.
type wording struct {
	full, bare string // plain words, with and without the label; the same when there is none
}

func wordingOf(sentence string) wording {
	w := wording{full: plainWords(sentence)}
	w.bare = plainWords(sentence[len(label.FindString(sentence)):])
	return w
}

// repeats reports whether both sentences say the same. Two different labels
// make two facts: "On the laptop: …" and "On the mini: …".
func (w wording) repeats(other wording) bool {
	same := func(a, b string) bool { return a == b && len(strings.Fields(a)) >= minRepeat }
	return same(w.full, other.full) || same(w.full, other.bare) || same(w.bare, other.full)
}

// plainWords is a sentence without case, marks and punctuation, to compare it.
func plainWords(sentence string) string {
	words := strings.FieldsFunc(strings.ToLower(sentence), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return strings.Join(words, " ")
}
