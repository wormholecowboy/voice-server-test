package speech

import "strings"

// maxVoiceSentences is where a voice block ends at the latest. The prompt asks
// for one to three sentences, so a longer one is most likely a screen that
// lost its tag.
const maxVoiceSentences = 6

// StatusTokens are the only texts that can start a screen's Status line.
var StatusTokens = []string{"[done]", "[needs-you]", "[failed]", "[info]"}

// blockMarks start a Markdown block with no space needed after them.
var blockMarks = []string{"|", "```"}

// voicePlace follows a voice block, byte by byte: the line, the sentence and
// how many sentences are over.
type voicePlace struct {
	newLine    bool // only blanks since a line break in the block
	inLine     bool // something other than blanks stands on this line
	inSentence bool // a sentence has started and is not over
	word       string
	sentences  int
}

func (v *voicePlace) next(b byte) {
	if strings.IndexByte(blank, b) < 0 {
		v.newLine, v.inLine, v.inSentence = false, true, true
		v.word += string([]byte{b})
		return
	}
	lineEnds := b == '\n'
	if v.inSentence && (lineEnds || endsSentence(v.word)) {
		v.sentences++
		v.inSentence = false
	}
	v.word = ""
	if lineEnds {
		v.newLine, v.inLine = true, false
	}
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
)

// readVoice says what text starts with, inside a voice block or after its hard
// stop. For a follow-up, only a tag or a status token stops the voice: there is
// no screen that could show the rest.
func (v *voicePlace) readVoice(text string, followUp bool) verdict {
	if found := v.readTag(text); found != voiceText {
		return found
	}
	if v.inSentence {
		return voiceText
	}
	if v.sentences >= maxVoiceSentences && !followUp {
		return voiceStops
	}
	if found := startsWithOne(text, StatusTokens); found != voiceText {
		return found
	}
	if v.inLine || followUp {
		return voiceText
	}
	return startsBlock(text)
}

// readTag is readVoice for the tags alone. <screen> on a new line opens the
// screen. Elsewhere it can also be a word of the sentence, as in "the app reads
// <screen> as a tag": see namesTag.
func (v *voicePlace) readTag(text string) verdict {
	if strings.HasPrefix(text, spokenCloseTag) {
		return voiceCloses
	}
	after, isScreen := strings.CutPrefix(text, screenOpenTag)
	if isScreen && v.newLine {
		return screenOpens
	}
	if isScreen {
		return namesTag(after)
	}
	if text != "" && (strings.HasPrefix(spokenCloseTag, text) || strings.HasPrefix(screenOpenTag, text)) {
		return needMore
	}
	return voiceText
}

// namesTag decides on a <screen> in a line of the voice by the text after it.
// A sentence goes on with a blank and a word, or with a mark such as a comma.
// A screen starts with a line break, a status token, a Markdown block, or a
// word that touches the tag.
func namesTag(after string) verdict {
	text := strings.TrimLeft(after, " \t")
	if text == "" {
		return needMore
	}
	if text[0] == '\n' || text[0] == '\r' {
		return screenOpens
	}
	if strings.HasPrefix(text, spokenCloseTag) {
		return voiceText
	}
	if strings.HasPrefix(spokenCloseTag, text) {
		return needMore
	}
	if len(text) == len(after) {
		if strings.IndexByte(".,;:!?)]}\"'`", text[0]) >= 0 || strings.HasPrefix(text, "”") || strings.HasPrefix(text, "’") {
			return voiceText
		}
		if len(text) < len("”") && strings.HasPrefix("”", text) || len(text) < len("’") && strings.HasPrefix("’", text) {
			return needMore
		}
		return screenOpens
	}
	for _, found := range []verdict{startsWithOne(text, StatusTokens), startsBlock(text)} {
		if found == voiceStops {
			return screenOpens
		}
		if found == needMore {
			return needMore
		}
	}
	return voiceText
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

// startsBlock returns voiceStops when text, at the start of a line, starts a
// heading, a list, a table or a code block.
func startsBlock(text string) verdict {
	if found := startsWithOne(text, blockMarks); found != voiceText {
		return found
	}
	rest := strings.TrimLeft(text, "#")
	hashes := len(text) - len(rest)
	if hashes == 0 {
		rest = strings.TrimLeft(text, "0123456789")
		digits := len(text) - len(rest)
		switch {
		case digits > 2:
			return voiceText // a year, not a list
		case digits > 0 && rest == "":
			return needMore
		case digits > 0 && (rest[0] == '.' || rest[0] == ')'):
			rest = rest[1:]
		case digits == 0 && strings.IndexByte("-*+", text[0]) >= 0:
			rest = text[1:]
		default:
			return voiceText
		}
	}
	if hashes > 6 {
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
