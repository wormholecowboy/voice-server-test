package agent

import (
	"regexp"
	"strings"

	"github.com/wormholecowboy/voice-server-test/internal/speech"
	"github.com/wormholecowboy/voice-server-test/internal/tts"
)

// Answer is what the final message of a turn gives the voice, the main tab
// and the debug tab.
type Answer struct {
	Spoken         string // the voice block, or the fallback when there is none
	SpokenFallback bool
	Screen         string // Markdown; "" only for a follow-up
	ScreenFallback bool   // Claude sent no screen block, so the server made it
	Other          string // text outside both blocks

	fallback []string // the sentences of a fallback Spoken
}

// SplitReply cuts the text of a turn's final message into its parts and fills
// in what Claude left out.
func SplitReply(raw string, followUp bool) Answer {
	return newAnswer(speech.SplitReply(raw, followUp), followUp)
}

// newAnswer fills in what the parts of the final message lack. The rest of a
// voice block that went on too long goes under Claude's screen. With no screen
// block, a rest with a status is the screen, one that lost its tag. A follow-up
// has no screen: a screen block in its answer counts as other text.
func newAnswer(parts speech.Parts, followUp bool) Answer {
	ans := Answer{
		Spoken: strings.TrimSpace(parts.Spoken),
		Screen: strings.TrimSpace(parts.Screen),
		Other:  strings.TrimSpace(parts.Other),
	}
	rest := strings.TrimSpace(parts.Rest)
	restScreen, hasStatus := statusOnTop(rest)
	ans.ScreenFallback = ans.Screen == "" && !followUp
	switch {
	case ans.Screen != "" || followUp:
		ans.Screen, rest = joinTexts(ans.Screen, rest), ""
	case hasStatus:
		ans.Screen, rest = joinTexts(restScreen, dropBlockTags(ans.Other)), ""
	}
	// The voice comes first: it must read Claude's own screen, never a built one.
	if ans.Spoken == "" {
		ans.fallback = FallbackSpoken(ans.Screen, joinTexts(rest, ans.Other))
		ans.SpokenFallback = len(ans.fallback) > 0
	}
	switch {
	case followUp:
		ans.Other = joinTexts(ans.Screen, ans.Other)
		ans.Screen = ""
	case ans.Screen == "":
		ans.Screen = BuildScreen(ans.Spoken, joinTexts(rest, ans.Other))
	}
	if ans.SpokenFallback {
		ans.Spoken = strings.Join(ans.fallback, " ")
	}
	return ans
}

// statusOnTop moves the lines before the first Status line of text under the
// rest of it. ok is false when text has no such line outside a code fence.
func statusOnTop(text string) (moved string, ok bool) {
	lines := strings.Split(text, "\n")
	inFence := false
	for i, line := range lines {
		isFence := strings.HasPrefix(strings.TrimSpace(line), "```") && strings.Count(line, "```") == 1
		if isFence {
			inFence = !inFence
		}
		if _, _, isStatus := StatusLine(line); isStatus && !inFence {
			return joinTexts(strings.Join(lines[i:], "\n"), strings.Join(lines[:i], "\n")), true
		}
	}
	return text, false
}

// StatusLine reads a screen's Status line, its first line that is not blank.
// A colon after the token is not part of the text.
// ok is false when that line does not start with a status token.
func StatusLine(screen string) (token, text string, ok bool) {
	line, _, _ := strings.Cut(strings.TrimSpace(screen), "\n")
	for _, token := range speech.StatusTokens {
		if text, found := strings.CutPrefix(line, token); found {
			return token, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), ":")), true
		}
	}
	return "", "", false
}

// maxFallbackSentences is how much of a screen or of other text the voice
// reads when Claude sent no voice block.
const maxFallbackSentences = 2

// FallbackSpoken returns the sentences to speak for a final message with no
// voice block: the text of the screen's Status line, else the first sentences
// of the screen, else the first ones of the other text.
func FallbackSpoken(screen, other string) []string {
	if _, text, ok := StatusLine(screen); ok {
		if sentences := speakable(text); len(sentences) > 0 {
			return sentences
		}
	}
	// Headings say nothing ("Facts"), unless there is nothing else.
	screen, other = dropBlockTags(screen), dropBlockTags(other)
	for _, text := range []string{dropHeadings(screen), dropHeadings(other), screen, other} {
		if sentences := speakable(text); len(sentences) > 0 {
			return sentences[:min(len(sentences), maxFallbackSentences)]
		}
	}
	return nil
}

// unspeakable are the status tokens and the ✓ and ✗ of a claim. They go
// wherever they stand, because a voice cannot say them.
var unspeakable = removerOf(append([]string{"✓", "✗"}, speech.StatusTokens...))

func removerOf(texts []string) *strings.Replacer {
	var pairs []string
	for _, text := range texts {
		pairs = append(pairs, text, "")
	}
	return strings.NewReplacer(pairs...)
}

var (
	headingLine = regexp.MustCompile(`^(?:#{2,6}|#(?:\s|$))\s*`)
	listMarker  = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+`)
	tableRule   = regexp.MustCompile(`^[-:|\s]+$`)
)

// dropHeadings removes the heading lines, but not a Status line that was
// written as a heading.
func dropHeadings(markdown string) string {
	var kept []string
	for _, line := range strings.Split(markdown, "\n") {
		mark := headingLine.FindString(strings.TrimSpace(line))
		_, _, isStatus := StatusLine(strings.TrimSpace(line)[len(mark):])
		if mark == "" || isStatus {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// speakable cuts Markdown into sentences for the voice, without its marks,
// status tokens, claim tags and block tags. Each table row is a sentence.
func speakable(markdown string) []string {
	lines := strings.Split(dropBlockTags(markdown), "\n")
	isRow := tableRows(lines)
	for i, line := range lines {
		line = strings.TrimSpace(line)
		marker := listMarker.FindString(line)
		switch {
		case isRow[i]:
			line = speakableRow(line)
		case marker != "":
			line = marker + dropInferredTag(line[len(marker):])
		}
		lines[i] = unspeakable.Replace(line)
	}
	var splitter speech.Splitter
	return append(splitter.Write(tts.SpeechText(strings.Join(lines, "\n"))), splitter.Flush()...)
}

// tableRows marks the lines that are table rows: those that start with a pipe,
// and those with a pipe around a rule such as "--- | ---".
func tableRows(lines []string) []bool {
	isRow := make([]bool, len(lines))
	for i, line := range lines {
		isRule := tableRule.MatchString(line) && strings.Contains(line, "-") && strings.Contains(line, "|")
		if isRule && i > 0 && strings.Contains(lines[i-1], "|") {
			isRow[i-1] = true
		}
		inTable := isRule || i > 0 && isRow[i-1] && strings.Contains(line, "|")
		if inTable || strings.HasPrefix(strings.TrimSpace(line), "|") {
			isRow[i] = true
		}
	}
	return isRow
}

// speakableRow turns a table row into its cells with commas between them. The
// row under a table's head has nothing to say.
func speakableRow(row string) string {
	if tableRule.MatchString(row) {
		return ""
	}
	var cells []string
	for _, cell := range strings.Split(row, "|") {
		cell = strings.TrimSpace(unspeakable.Replace(dropInferredTag(strings.TrimSpace(cell))))
		if cell != "" {
			cells = append(cells, cell)
		}
	}
	return strings.Join(cells, ", ")
}

// dropInferredTag removes the ~ of a claim from the start of a list item or a
// table cell. It is a tag only with a space or the end after it, so
// ~/.voice-server stays.
func dropInferredTag(text string) string {
	if rest, found := strings.CutPrefix(text, "~"); found && (rest == "" || rest[0] == ' ' || rest[0] == '\t') {
		return strings.TrimSpace(rest)
	}
	return text
}

// BuildScreen makes the screen of a normal turn whose final message has none:
// an [info] status and the text that Claude did send.
func BuildScreen(spoken, other string) string {
	text := joinTexts(dropBlockTags(spoken), dropBlockTags(other))
	return strings.TrimSpace("[info]\n" + text)
}

// blockTag finds the tags of the voice and screen blocks. They stay in the
// other text when Claude writes something before the first one.
var blockTag = regexp.MustCompile(`</?(?:spoken|screen)>`)

// opensWord and endsWord match the text before and after a word in a sentence.
var (
	opensWord = regexp.MustCompile(`[\s(\["'“‘/]$`)
	endsWord  = regexp.MustCompile(`^[\s)\]"'”’.,;:!?/]`)
)

// dropBlockTags removes the block tags from text. A tag that touches the text
// next to it leaves a line break, so that "Done.</spoken><screen>[done]" does
// not run together. A tag that is named in a sentence, such as "(<screen>),",
// or in code leaves none.
func dropBlockTags(text string) string {
	var kept strings.Builder
	from := 0
	for _, at := range blockTag.FindAllStringIndex(text, -1) {
		before, after := text[:at[0]], text[at[1]:]
		kept.WriteString(text[from:at[0]])
		from = at[1]
		line := before[strings.LastIndexByte(before, '\n')+1:]
		inCode := strings.Count(line, "`")%2 == 1 && !strings.HasPrefix(line, "```")
		inSentence := opensWord.MatchString(before) && endsWord.MatchString(after)
		if !inCode && !inSentence && !between(before, after, "`*_") {
			kept.WriteString("\n")
		}
	}
	kept.WriteString(text[from:])
	return kept.String()
}

// between reports whether the same one of marks ends before and starts after,
// as in "**<screen>**".
func between(before, after, marks string) bool {
	return before != "" && after != "" && before[len(before)-1] == after[0] && strings.IndexByte(marks, after[0]) >= 0
}

// joinTexts puts a blank line between the texts that are not blank.
func joinTexts(texts ...string) string {
	var filled []string
	for _, text := range texts {
		if text = strings.TrimSpace(text); text != "" {
			filled = append(filled, text)
		}
	}
	return strings.Join(filled, "\n\n")
}
