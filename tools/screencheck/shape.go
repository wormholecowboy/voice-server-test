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
	hasStrayTag          bool     // a block is missing because its tag did not count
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
	// Reply holds the text of earlier messages too. A tag there does no harm to
	// an answer that has both blocks.
	hasTag := strings.Contains(result.Reply, "<spoken>") || strings.Contains(result.Reply, "<screen>")
	got.hasStrayTag = hasTag && !(got.hasSpoken && got.hasScreen)
	_, _, got.hasStatus = agent.StatusLine(result.Screen)

	onScreen := map[string]bool{}
	see := func(text string) {
		for _, sentence := range sentencesOf(text) {
			for _, words := range wordings(sentence) {
				onScreen[words] = true
			}
		}
	}
	section := ""
	lines, isClosed := proseLines(result.Screen)
	got.hasOpenCode = !isClosed
	isRow := agent.TableRows(lines)
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if title := heading.FindString(line); title != "" {
			section = plainWords(line[len(title):])
			see(line[len(title):])
			continue
		}
		texts := []string{line}
		isItem := listItem.MatchString(line)
		inQuestion := strings.HasPrefix(section, "question")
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
		isRepeat := slices.ContainsFunc(wordings(sentence), func(words string) bool {
			return onScreen[words] && len(strings.Fields(words)) >= minRepeat
		})
		if isClaudes && isRepeat {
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
	add(s.hasStrayTag, "text before the first tag, or the blocks in the wrong order")
	add(s.hasOpenCode, "a code block on the screen never closes")
	return found
}

var (
	heading  = regexp.MustCompile(`^#{1,6}\s+`)
	bullet   = regexp.MustCompile(`^(?:[-*+]|•)\s+`)
	listItem = regexp.MustCompile(`^(?:[-*+•]|\d+[.)])\s+`)
)

// proseLines are the lines of a screen outside its code blocks. isClosed is
// false when the last code block does not end.
func proseLines(screen string) (lines []string, isClosed bool) {
	inFence := false
	for _, line := range strings.Split(screen, "\n") {
		isFence := strings.HasPrefix(strings.TrimSpace(line), "```")
		isOneLine := strings.Count(line, "```") > 1 // ```make test```
		if isFence && !isOneLine {
			inFence = !inFence
		}
		if !isFence && !inFence {
			lines = append(lines, line)
		}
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
var label = regexp.MustCompile(`^[^:.?!]{1,40}:\s+`)

// wordings are the plain words of a sentence, with and without its label.
func wordings(sentence string) []string {
	all := []string{plainWords(sentence)}
	if start := label.FindString(sentence); start != "" {
		all = append(all, plainWords(sentence[len(start):]))
	}
	return all
}

// plainWords is a sentence without case, marks and punctuation, to compare it.
func plainWords(sentence string) string {
	words := strings.FieldsFunc(strings.ToLower(sentence), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return strings.Join(words, " ")
}
