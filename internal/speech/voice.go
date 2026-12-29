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

// maxWordTail is how much of a long word is kept to see if it ends a sentence.
const maxWordTail = 64

// StatusTokens are the only texts that can start a screen's Status line.
var StatusTokens = []string{"[done]", "[needs-you]", "[failed]", "[info]"}

// blockMarks start a Markdown block with no space needed after them.
var blockMarks = []string{"|", "```", "•"}

// voicePlace follows a voice block, byte by byte: the line, the sentence and
// how many sentences are over. The zero value is the start of a block.
type voicePlace struct {
	started    bool // something other than blanks has come
	newLine    bool // only blanks since a line break in the block
	inLine     bool // something other than blanks stands on this line
	inSentence bool // a sentence has started and is not over for sure
	maybeOver  bool // its end mark and a blank came: the next word decides
	wrapped    bool // the line before this one stopped inside a sentence
	word       string
	sentences  int
}

func (v *voicePlace) next(b byte) {
	if strings.IndexByte(blank, b) < 0 {
		if v.maybeOver && !goesOn(b) {
			v.sentences++
		}
		v.started, v.newLine, v.inLine = true, false, true
		v.inSentence, v.maybeOver = true, false
		if v.word += string([]byte{b}); len(v.word) > 2*maxWordTail {
			v.word = v.word[len(v.word)-maxWordTail:]
		}
		return
	}
	if v.word != "" {
		v.maybeOver = endsSentence(v.word)
		v.wrapped = !v.maybeOver && !strings.HasSuffix(v.word, ":")
	}
	v.word = ""
	if b != '\n' {
		return
	}
	if v.inSentence {
		v.sentences++
	}
	if !v.inLine {
		v.wrapped = false // a blank line
	}
	v.newLine, v.inLine, v.inSentence, v.maybeOver = true, false, false, false
}

// goesOn reports whether a word that starts with b goes on with the sentence
// before it, so that "9 p.m. in" and "No. 3" hold no sentence end.
func goesOn(b byte) bool { return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' }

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
	if v.maybeOver && !goesOn(text[0]) {
		sentences, isStart = sentences+1, true
	}
	if isStart && sentences >= maxVoiceSentences && !followUp {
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

// namesTag decides on a <screen> in a line of the voice by the text after it.
// It opens the screen before a line break, a status, a Markdown block, and a
// word that starts like a sentence: one that touches the tag, or one after a
// blank when no sentence is open before the tag. Anything else means that the
// sentence names the tag, as in "the app reads <screen> as a tag" or
// "<screen>/<spoken>".
func (v *voicePlace) namesTag(after string) verdict {
	text := strings.TrimLeft(after, " \t")
	if text == "" {
		return needMore
	}
	if text[0] == '\n' || text[0] == '\r' {
		return screenOpens
	}
	for _, found := range []verdict{startsStatus(text), startsBlock(text, false)} {
		if found == voiceStops {
			return screenOpens
		}
		if found == needMore {
			return needMore
		}
	}
	touches := len(text) == len(after)
	if !touches && v.inSentence && !v.maybeOver {
		return voiceText
	}
	if text[0] == '`' || text[0] == '"' {
		// The mark after a named tag has its pair before the tag.
		if strings.HasSuffix(v.word, text[:1]) {
			return voiceText
		}
		return screenOpens
	}
	if !utf8.FullRuneInString(text) {
		return needMore
	}
	first, _ := utf8.DecodeRuneInString(text)
	if unicode.IsUpper(first) || unicode.IsDigit(first) || first == '✓' || first == '✗' {
		return screenOpens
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

// startsStatus is startsWithOne for the status tokens, also in bold.
func startsStatus(text string) verdict {
	token := strings.TrimPrefix(text, "**")
	if token == "" || text == "*" {
		return needMore
	}
	return startsWithOne(token, StatusTokens)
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
