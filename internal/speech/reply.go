// Package speech picks the spoken part and the screen part out of Claude's
// replies and cuts the spoken part into sentences for TTS, all while the
// reply streams in.
package speech

import "strings"

const (
	spokenOpenTag  = "<spoken>"
	spokenCloseTag = "</spoken>"
	screenOpenTag  = "<screen>"
	screenCloseTag = "</screen>"
	// maxLead is how far into a message the first opening tag may end.
	maxLead = 40
	// fenceMark opens or closes a code fence at the start of a screen line.
	fenceMark = "```"
	// blank is what may stand before a tag.
	blank = " \t\r\n"
)

// Parts is a reply, or the next piece of one, cut by where it goes. The tags
// that cut it are in none of the three.
type Parts struct {
	Spoken string // for the voice
	Screen string // Markdown for the main tab
	Other  string // text outside both blocks, for the debug tab only
}

type replyState int

const (
	inStart       replyState = iota // not yet known whether the message starts with a block
	inSpoken                        // inside <spoken>…</spoken>
	inAfterSpoken                   // just after </spoken>: <screen> may still come
	inScreen                        // inside <screen>…</screen>
	inOther                         // everything else, to the end of the message
)

// Reply cuts one text message into its spoken block, its screen block and
// the rest while the message streams in. The zero value is ready to use.
//
//   - <spoken> and <screen> count only at the start of the message, after
//     whitespace and within the first 40 characters, and <screen> also right
//     after </spoken>. Any other tag is plain text of the part it stands in.
//   - <screen> on a new line inside an open spoken block closes that block,
//     so a forgotten </spoken> does not make the voice read the screen (D2 of
//     the two-channels plan). In the middle of a line, or on the line of
//     <spoken> itself, it is spoken text.
//   - The screen ends at the first </screen> outside code (screenEnd), or at
//     the end of the message.
type Reply struct {
	state replyState
	held  string // bytes whose part is not yet known

	atLineStart bool // spoken: only blanks since the last line break in the block
	trimOther   bool // other: still at the whitespace right after </screen>
	code        codeSpans
}

// Write takes the next chunk and returns the text whose part is now known.
// It holds back only what can still become a tag.
func (r *Reply) Write(chunk string) Parts {
	var spoken, screen, other strings.Builder
	r.held += chunk
	for more := true; more; {
		switch r.state {
		case inStart:
			more = r.readStart()
		case inSpoken:
			more = r.readSpoken(&spoken)
		case inAfterSpoken:
			more = r.readAfterSpoken()
		case inScreen:
			more = r.readScreen(&screen)
		case inOther:
			r.readOther(&other)
			more = false
		}
	}
	return Parts{Spoken: spoken.String(), Screen: screen.String(), Other: other.String()}
}

// Close ends the message and returns what was still held back. An open
// block ends here.
func (r *Reply) Close() Parts {
	rest, state := r.held, r.state
	r.held, r.state = "", inOther
	switch state {
	case inSpoken:
		return Parts{Spoken: rest}
	case inScreen:
		// A </screen> after a backtick that never got its pair.
		if after, ended := strings.CutPrefix(rest, screenCloseTag); ended {
			return Parts{Other: strings.TrimLeft(after, blank)}
		}
		return Parts{Screen: rest}
	}
	return Parts{Other: rest}
}

// InSpoken reports whether the parser is inside the spoken block, so more
// spoken text may follow.
func (r *Reply) InSpoken() bool { return r.state == inSpoken }

// SplitReply cuts a whole reply. It is Write(text) followed by Close().
func SplitReply(text string) Parts {
	var r Reply
	body, end := r.Write(text), r.Close()
	return Parts{
		Spoken: body.Spoken + end.Spoken,
		Screen: body.Screen + end.Screen,
		Other:  body.Other + end.Other,
	}
}

// Each read function takes what it can from held. It returns true when the
// state changed and the rest of held is for the next state, and false when
// it needs the next chunk.

func (r *Reply) readStart() bool {
	text := strings.TrimLeft(r.held, blank)
	tagEnd := len(r.held) - len(text) + len(spokenOpenTag) // both opening tags have this length
	if tagEnd > maxLead {
		r.state = inOther
		return true
	}
	if after, found := strings.CutPrefix(text, spokenOpenTag); found {
		r.held, r.state = after, inSpoken
		return true
	}
	if after, found := strings.CutPrefix(text, screenOpenTag); found {
		r.openScreen(after)
		return true
	}
	if strings.HasPrefix(spokenOpenTag, text) || strings.HasPrefix(screenOpenTag, text) {
		return false
	}
	r.state = inOther
	return true
}

func (r *Reply) readSpoken(spoken *strings.Builder) bool {
	for {
		if r.atLineStart {
			text := strings.TrimLeft(r.held, " \t\r")
			if after, found := strings.CutPrefix(text, screenOpenTag); found {
				r.openScreen(after)
				return true
			}
			if strings.HasPrefix(screenOpenTag, text) {
				return false
			}
			r.atLineStart = false
		}
		tagAt := strings.Index(r.held, spokenCloseTag)
		lineEnd := strings.IndexByte(r.held, '\n')
		if lineEnd >= 0 && (tagAt < 0 || lineEnd < tagAt) {
			spoken.WriteString(r.take(lineEnd + 1))
			r.atLineStart = true
			continue
		}
		if tagAt >= 0 {
			spoken.WriteString(r.take(tagAt))
			r.held = r.held[len(spokenCloseTag):]
			r.state = inAfterSpoken
			return true
		}
		spoken.WriteString(r.take(len(r.held) - partialSuffix(r.held, spokenCloseTag)))
		return false
	}
}

func (r *Reply) readAfterSpoken() bool {
	r.held = strings.TrimLeft(r.held, blank)
	if after, found := strings.CutPrefix(r.held, screenOpenTag); found {
		r.openScreen(after)
		return true
	}
	if strings.HasPrefix(screenOpenTag, r.held) {
		return false
	}
	r.state = inOther
	return true
}

func (r *Reply) readScreen(screen *strings.Builder) bool {
	known, ended := r.code.screenEnd(r.held)
	screen.WriteString(r.take(known))
	if !ended {
		return false
	}
	r.held = r.held[len(screenCloseTag):]
	r.state, r.trimOther = inOther, true
	return true
}

func (r *Reply) readOther(other *strings.Builder) {
	if r.trimOther {
		r.held = strings.TrimLeft(r.held, blank)
		r.trimOther = r.held == ""
	}
	other.WriteString(r.take(len(r.held)))
}

func (r *Reply) openScreen(after string) {
	r.held, r.state = after, inScreen
}

// take removes the first n bytes of held and returns them.
func (r *Reply) take(n int) string {
	text := r.held[:n]
	r.held = r.held[n:]
	return text
}

// codeSpans follows the code in a screen, byte by byte. A line that starts
// with ``` opens or closes a fence. Outside a fence, backticks pair from left
// to right on one line. The zero value is the start of a screen.
type codeSpans struct {
	inFence  bool
	inInline bool // a backtick on this line still has no pair (no meaning in a fence)
	lineText bool // the line has something other than its first backticks
	ticks    int  // backticks at the start of the line
}

// screenEnd reads text up to the </screen> that ends the screen, and reports
// how many bytes belong to the screen for sure. ended is true when the tag
// stands right after them. Without it, the bytes after known can still become
// that tag and must be passed again, with more text after them.
func (c *codeSpans) screenEnd(text string) (known int, ended bool) {
	for i := 0; i < len(text); i++ {
		if text[i] != '<' || c.inFence {
			c.next(text[i])
			continue
		}
		after, isTag := strings.CutPrefix(text[i:], screenCloseTag)
		if !isTag {
			if strings.HasPrefix(screenCloseTag, text[i:]) {
				return i, false
			}
			c.next(text[i])
			continue
		}
		if !c.inInline {
			return i, true
		}
		// After a backtick with no pair yet, the rest of the line decides:
		// a second backtick makes the tag code.
		decider := strings.IndexAny(after, "`\n")
		if decider < 0 {
			return i, false
		}
		if after[decider] == '\n' {
			return i, true
		}
		c.next(text[i])
	}
	return len(text), false
}

// next moves past one byte of screen text.
func (c *codeSpans) next(b byte) {
	if b == '\n' {
		c.inInline, c.lineText, c.ticks = false, false, 0
		return
	}
	if b != '`' {
		c.lineText = true
		return
	}
	if c.lineText {
		c.inInline = !c.inInline
		return
	}
	c.ticks++
	if c.ticks < len(fenceMark) {
		c.inInline = !c.inInline
	}
	if c.ticks == len(fenceMark) {
		c.inFence, c.inInline = !c.inFence, false
	}
	// More backticks belong to the mark, so they pair with nothing.
}

// partialSuffix returns the length of the longest proper suffix of s that
// is a prefix of tag.
func partialSuffix(s, tag string) int {
	for n := min(len(tag)-1, len(s)); n > 0; n-- {
		if strings.HasSuffix(s, tag[:n]) {
			return n
		}
	}
	return 0
}
