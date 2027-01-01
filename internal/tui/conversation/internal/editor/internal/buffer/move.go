package buffer

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/wrapping"
)

func (b *Buffer) Left()      { b.move(b.before()) }
func (b *Buffer) Right()     { b.move(b.after()) }
func (b *Buffer) WordLeft()  { b.move(b.wordStart()) }
func (b *Buffer) WordRight() { b.move(b.wordEnd()) }
func (b *Buffer) LineStart() { b.move(b.lineStart()) }
func (b *Buffer) LineEnd()   { b.move(b.lineEnd()) }
func (b *Buffer) Start()     { b.move(0) }
func (b *Buffer) End()       { b.move(len(b.text)) }

// Up and Down go to the same cell of the next row, or as near as it gets. They
// keep aiming for the cell where the first of them started.
func (b *Buffer) Up()   { b.vertical(-1) }
func (b *Buffer) Down() { b.vertical(1) }

// DeleteLeft takes one code point, so that a mark on a letter can be corrected
// alone. DeleteRight takes what is drawn as one character.
func (b *Buffer) DeleteLeft() {
	_, size := utf8.DecodeLastRuneInString(b.text[:b.at])
	b.replace(b.at-size, b.at, "")
}

func (b *Buffer) DeleteRight() { b.replace(b.at, b.after(), "") }

// The larger deletions stay within their line. At its edge they take the line
// break.
func (b *Buffer) DeleteWordLeft()  { b.deleteLeftTo(max(b.wordStart(), b.lineStart())) }
func (b *Buffer) DeleteWordRight() { b.deleteRightTo(min(b.wordEnd(), b.lineEnd())) }
func (b *Buffer) DeleteLineStart() { b.deleteLeftTo(b.lineStart()) }
func (b *Buffer) DeleteLineEnd()   { b.deleteRightTo(b.lineEnd()) }

func (b *Buffer) deleteLeftTo(from int) {
	if from == b.at {
		b.DeleteLeft()
		return
	}
	b.replace(from, b.at, "")
}

func (b *Buffer) deleteRightTo(to int) {
	if to == b.at {
		b.DeleteRight()
		return
	}
	b.replace(b.at, to, "")
}

func (b *Buffer) move(to int) { b.at, b.goal = to, -1 }

func (b *Buffer) vertical(by int) {
	row, offset := b.Cursor()
	target := row + by
	if target < 0 || target >= len(b.starts) {
		return
	}
	if b.goal < 0 {
		b.goal = cells(b.Row(row)[:offset])
	}
	at, end, used := b.starts[target], b.end(target), 0
	for at < end {
		size, wide := wrapping.Character(b.text[at:end])
		// Behind the last character of a row without a line break, the next row
		// begins already.
		if used+wide > b.goal || target+1 < len(b.starts) && at+size == b.starts[target+1] {
			break
		}
		at, used = at+size, used+wide
	}
	b.at = at
}

func cells(text string) int {
	used := 0
	for text != "" {
		size, wide := wrapping.Character(text)
		text, used = text[size:], used+wide
	}
	return used
}

// before is where the character left of the cursor begins. Rows begin with a
// whole character, so it is looked for from the start of its row.
func (b *Buffer) before() int {
	if b.at == 0 {
		return 0
	}
	at := b.starts[b.row(b.at-1)]
	for {
		size, _ := wrapping.Character(b.text[at:])
		if at+size >= b.at {
			return at
		}
		at += size
	}
}

func (b *Buffer) after() int {
	if b.at == len(b.text) {
		return b.at
	}
	size, _ := wrapping.Character(b.text[b.at:])
	return b.at + size
}

func (b *Buffer) lineStart() int { return strings.LastIndexByte(b.text[:b.at], '\n') + 1 }

func (b *Buffer) lineEnd() int {
	if length := strings.IndexByte(b.text[b.at:], '\n'); length >= 0 {
		return b.at + length
	}
	return len(b.text)
}

func (b *Buffer) wordStart() int {
	word := strings.TrimRightFunc(b.text[:b.at], unicode.IsSpace)
	return len(strings.TrimRightFunc(word, notSpace))
}

func (b *Buffer) wordEnd() int {
	rest := strings.TrimLeftFunc(strings.TrimLeftFunc(b.text[b.at:], unicode.IsSpace), notSpace)
	return len(b.text) - len(rest)
}

func notSpace(r rune) bool { return !unicode.IsSpace(r) }
