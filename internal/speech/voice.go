package speech

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxVoiceSentences is where a voice block ends at the latest. The prompt asks
// for one to three sentences, so a longer one is most likely a screen that
// lost its tag.
const maxVoiceSentences = 6

// maxVoiceLines is the same limit for lines with no end mark, such as
// "Port: 8080". A wrapped sentence can have many lines, so it is higher. It
// can stop the voice inside such a sentence.
const maxVoiceLines = 12

// maxWordTail is how much of a long word is kept to see if it ends a sentence.
const maxWordTail = 64

// StatusTokens are the only texts that can start a screen's Status line.
var StatusTokens = []string{"[done]", "[needs-you]", "[failed]", "[info]"}

// blockMarks start a Markdown block with no space needed after them.
var blockMarks = []string{"|", "```", "•"}

// factMarks start a line of the screen too. But a voice can begin with one, as
// in "✓ Built it.", and then its other lines can too.
var factMarks = []string{"✓", "✗"}

// voicePlace follows a voice block, byte by byte: the line, the sentence and
// how many sentences are over. The zero value is the start of a block.
type voicePlace struct {
	started    bool // something other than blanks has come
	factFirst  bool // the first text was one of factMarks
	newLine    bool // only blanks since a line break in the block
	inLine     bool // something other than blanks stands on this line
	inSentence bool // a sentence has started and is not over for sure
	maybeOver  bool // its end mark and a blank came
	shortened  bool // that mark can belong to "p.m." or "No.": the next word decides
	wrapped    bool // the last line that is not blank stopped inside a sentence
	inCode     bool // an odd number of backticks stands on this line
	inQuote    bool // the same for "
	ended      bool // the message is over: nothing comes after the text
	word       string
	sentences  int
	lines      int // with text on them, the current one not counted
}

func (v *voicePlace) next(b byte) {
	if strings.IndexByte(blank, b) < 0 {
		if v.isOver(b) {
			v.sentences++
		}
		switch b {
		case '`':
			v.inCode = !v.inCode
		case '"':
			v.inQuote = !v.inQuote
		}
		v.started, v.newLine, v.inLine = true, false, true
		v.inSentence, v.maybeOver = true, false
		if v.word += string([]byte{b}); len(v.word) > 2*maxWordTail {
			v.word = v.word[len(v.word)-maxWordTail:]
		}
		return
	}
	if v.word != "" {
		v.maybeOver, v.shortened = endsSentence(v.word), isShortened(v.word)
		v.wrapped = !v.maybeOver && !strings.HasSuffix(v.word, ":")
	}
	v.word = ""
	if b != '\n' {
		return
	}
	isBlankLine := !v.inLine
	if v.inSentence && !v.wrapped || isBlankLine && v.wrapped {
		v.sentences++
	}
	if isBlankLine {
		v.wrapped = false
	} else {
		v.lines++
	}
	v.newLine, v.inLine, v.inSentence, v.maybeOver = true, false, false, false
	v.inCode, v.inQuote = false, false
}

// isOver reports whether a sentence ended before the word that starts with b.
// None did in "9 p.m. in" and "No. 3".
func (v *voicePlace) isOver(b byte) bool {
	goesOn := b >= 'a' && b <= 'z' || b >= '0' && b <= '9'
	return v.maybeOver && !(v.shortened && goesOn)
}

// isShortened reports whether the dot at the end of a word can be a part of it.
func isShortened(word string) bool {
	stem, hasDot := strings.CutSuffix(word, ".")
	return hasDot && (stem == "No" || strings.Contains(stem, "."))
}

// endsSentence reports whether a word with a blank after it ends a sentence,
// by the rules of Splitter.
func endsSentence(word string) bool {
	word = strings.TrimRight(word, strings.Join(closers, ""))
	stem := strings.TrimRight(word, ".?!")
	if stem == word {
		return false
	}
	return !strings.HasSuffix(word, ".") || !abbreviations[strings.ToLower(lastWord(stem))]
}

// verdict says what stands at a place in a voice block.
type verdict int

const (
	voiceText    verdict = iota // text for the voice
	needMore                    // the next chunk decides
	voiceCloses                 // </spoken>
	screenOpens                 // <screen>
	screenCloses                // </screen>
	voiceStops                  // no tag, but this is no voice text any more
	statusFirst                 // a status token before any voice text: skip it
)

// readVoice says what text starts with, inside a voice block. For a follow-up,
// only a tag or a status token stops the voice: there is no screen that could
// show the rest.
func (v *voicePlace) readVoice(text string, followUp bool) verdict {
	if found := v.readTag(text); found != voiceText {
		return found
	}
	sentences, isStart := v.sentences, !v.inSentence
	if v.isOver(text[0]) {
		sentences, isStart = sentences+1, true
	}
	isTooLong := isStart && sentences >= maxVoiceSentences || v.lines >= maxVoiceLines
	if isTooLong && !followUp {
		return voiceStops
	}
	if isStart || endsSentence(v.word) {
		found := startsStatus(text)
		if found == voiceStops && !v.started {
			return statusFirst
		}
		if found != voiceText {
			return found
		}
	}
	if v.inLine || followUp {
		return voiceText
	}
	found := startsWithOne(text, factMarks)
	if found == voiceStops && !v.started {
		v.factFirst = true
	}
	if found == needMore || found == voiceStops && !v.factFirst {
		return found
	}
	return startsBlock(text, v.wrapped)
}

// readTag is readVoice for the tags alone. <screen> on a new line opens the
// screen. Elsewhere it can also be a word of the sentence: see namesTag.
func (v *voicePlace) readTag(text string) verdict {
	if strings.HasPrefix(text, spokenCloseTag) {
		return voiceCloses
	}
	after, isScreen := strings.CutPrefix(text, screenOpenTag)
	if isScreen && v.newLine {
		return screenOpens
	}
	if isScreen {
		return v.namesTag(after)
	}
	if strings.HasPrefix(spokenCloseTag, text) || strings.HasPrefix(screenOpenTag, text) {
		return needMore
	}
	return voiceText
}

// namesTag decides on a <screen> in a line of the voice by the text around it.
// The sentence names the tag when the tag stands inside code or quotes, or when
// the sentence goes on after it, as in "the app reads <screen> as a tag". A line
// break or a status after the tag opens the screen. So does a text that starts
// like a sentence or a Markdown block, but a blank before it counts only when
// no sentence is open.
func (v *voicePlace) namesTag(after string) verdict {
	isStart := !v.inSentence || v.maybeOver || endsSentence(v.word)
	if found := v.inMarks(after, isStart); found != screenOpens {
		return found
	}
	text := strings.TrimLeft(after, " \t")
	if text == "" {
		return needMore
	}
	if text[0] == '\n' || text[0] == '\r' {
		return screenOpens
	}
	found, touches := startsStatus(text), len(text) == len(after)
	if found == voiceText && (touches || isStart) {
		found = startsBlock(text, false)
	}
	if found == voiceStops {
		return screenOpens
	}
	if found == needMore {
		return needMore
	}
	if !touches && !isStart {
		return voiceText
	}
	if !utf8.FullRuneInString(text) {
		return needMore
	}
	first, _ := utf8.DecodeRuneInString(text)
	if touches && isStart {
		if strings.ContainsRune(joiners, first) {
			return voiceText
		}
		return screenOpens
	}
	if unicode.IsUpper(first) || unicode.IsDigit(first) || strings.ContainsRune("✓✗`\"", first) {
		return screenOpens
	}
	return voiceText
}

// joiners join a word to the tag before it, or end the sentence after it.
const joiners = ".,;:!?…)]}/-<'’”"

// inMarks returns voiceText when a tag with this text after it stands inside
// code or quotes: the marks touch it on both sides, or a mark is open before it
// and its pair comes on the same line. After a sentence end, only a backtick
// counts as open, and only when no status follows the tag. It returns
// screenOpens when the tag does not stand in such marks.
func (v *voicePlace) inMarks(after string, isStart bool) verdict {
	for _, mark := range []string{"`", `"`} {
		beforeMark := strings.TrimRight(v.word, mark)
		if len(beforeMark) < len(v.word) && opensAfter(beforeMark) && strings.HasPrefix(after, mark) {
			return voiceText
		}
	}
	hasStatus := startsStatus(strings.TrimLeft(after, " \t")) == voiceStops
	if isStart && (!v.inCode || hasStatus) {
		return screenOpens // an open " is more often a stray one, as in 5"
	}
	line, _, lineEnds := strings.Cut(after, "\n")
	line, _, blockEnds := strings.Cut(line, spokenCloseTag)
	if v.inCode && strings.Contains(line, "`") || v.inQuote && strings.Contains(line, `"`) {
		return voiceText
	}
	if (v.inCode || v.inQuote) && !lineEnds && !blockEnds && !v.ended {
		return needMore
	}
	return screenOpens
}

// opensAfter reports whether a backtick or quote opens after this part of a
// word. After a letter or an end mark it closes, as in "I ran `make`".
func opensAfter(beforeMark string) bool {
	last, _ := utf8.DecodeLastRuneInString(beforeMark)
	return beforeMark == "" || strings.ContainsRune("`\"([{<*_“‘'/=—", last)
}

// startsWithOne returns voiceStops when text starts with one of marks, and
// needMore when it still can.
func startsWithOne(text string, marks []string) verdict {
	found := voiceText
	for _, mark := range marks {
		if strings.HasPrefix(text, mark) {
			return voiceStops
		}
		if strings.HasPrefix(mark, text) {
			found = needMore
		}
	}
	return found
}

// startsStatus is startsWithOne for the status tokens, also in bold.
func startsStatus(text string) verdict {
	token := strings.TrimPrefix(text, "**")
	if token == "" || text == "*" {
		return needMore
	}
	return startsWithOne(token, StatusTokens)
}

// afterStatus takes the status token at the start of text away, with a colon
// after it and with its bold marks. known is false when the next chunk decides.
func afterStatus(text string) (rest string, known bool) {
	_, rest, _ = strings.Cut(text, "]")
	if rest == "" {
		return "", false
	}
	rest = strings.TrimPrefix(rest, ":")
	isBold := text[0] == '*'
	if !isBold {
		return rest, true
	}
	if len(rest) < len("**") && strings.HasPrefix("**", rest) {
		return "", false
	}
	if rest, isClosed := strings.CutPrefix(rest, "**"); isClosed {
		return strings.TrimPrefix(rest, ":"), rest != ""
	}
	rest = strings.TrimLeft(rest, " \t")
	if rest == "" {
		return "", false
	}
	if strings.IndexByte("<*\r\n", rest[0]) >= 0 {
		return rest, true
	}
	// The bold text goes on after the token.
	return "**" + rest, true
}

// startsBlock returns voiceStops when text, at the start of a line, starts a
// heading, a list, a table or a code block. After a line that stopped inside a
// sentence, only 1 starts a numbered list, as in Markdown.
func startsBlock(text string, wrapped bool) verdict {
	if found := startsWithOne(text, blockMarks); found != voiceText {
		return found
	}
	var rest string // the text after the mark
	switch first := text[0]; {
	case first == '#':
		rest = strings.TrimLeft(text, "#")
		if len(text)-len(rest) > 6 {
			return voiceText
		}
	case first == '-' || first == '*' || first == '+':
		rest = text[1:]
	case first >= '0' && first <= '9':
		rest = strings.TrimLeft(text, "0123456789")
		number := text[:len(text)-len(rest)]
		if len(number) > 2 || wrapped && number != "1" {
			return voiceText // a year or an amount
		}
		if rest != "" && rest[0] != '.' && rest[0] != ')' {
			return voiceText
		}
		if rest != "" {
			rest = rest[1:]
		}
	default:
		return voiceText
	}
	if rest == "" {
		return needMore
	}
	if strings.IndexByte(blank, rest[0]) >= 0 {
		return voiceStops
	}
	return voiceText
}
