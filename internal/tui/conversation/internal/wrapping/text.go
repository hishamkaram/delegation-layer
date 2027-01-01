// Package wrapping breaks text that still grows into rows of one width.
package wrapping

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
)

// maxRowBytes ends a row of characters that take no space.
const maxRowBytes = 4 << 10

// Text holds the rows of one text. Adding to its end changes only the last row,
// so the pieces in which a text arrives make no difference.
type Text struct {
	width   int
	cleaner terminal.Text
	// partial is the start of a character whose other bytes are still to come.
	partial string
	rows    []string
	// open is the last line from where its unfinished row starts.
	open string
}

func New(width int) *Text { return &Text{width: max(1, width)} }

// Rows returns the rows of a text that is complete.
func Rows(text string, width int) []string {
	wrapped := New(width)
	wrapped.Write(text)
	rows := make([]string, wrapped.Len())
	for index := range rows {
		rows[index] = wrapped.Row(index)
	}
	return rows
}

// Write adds text from an untrusted source at the end.
func (t *Text) Write(added string) {
	added = t.partial + added
	whole := completeLength(added)
	t.partial = added[whole:]
	shown := strings.ReplaceAll(t.cleaner.Write(added[:whole]), "\t", "    ")
	for {
		line, rest, ended := strings.Cut(shown, "\n")
		t.extend(line)
		if !ended {
			return
		}
		t.rows = append(t.rows, strings.TrimRight(t.open, " "))
		t.open, shown = "", rest
	}
}

func (t *Text) extend(added string) {
	t.open += added
	for {
		row, rest, full := split(t.open, t.width)
		if !full {
			return
		}
		t.rows, t.open = append(t.rows, strings.TrimRight(row, " ")), rest
	}
}

// Len counts the rows. An empty last line is no row.
func (t *Text) Len() int {
	if t.open == "" {
		return len(t.rows)
	}
	return len(t.rows) + 1
}

func (t *Text) Row(index int) string {
	if index == len(t.rows) {
		return strings.TrimRight(t.open, " ")
	}
	return t.rows[index]
}

// completeLength leaves out an unfinished character at the end.
func completeLength(text string) int {
	for size := 1; size < utf8.UTFMax && size <= len(text); size++ {
		start := len(text) - size
		if utf8.RuneStart(text[start]) {
			if !utf8.FullRuneInString(text[start:]) {
				return start
			}
			break
		}
	}
	return len(text)
}

// Next returns where the second row of a text begins, or that there is none. It
// looks at no more than one row may hold, however long the text is.
func Next(text string, width int) (start int, more bool) {
	line := text[:min(len(text), 2*maxRowBytes)]
	end := strings.IndexByte(line, '\n')
	if end < 0 {
		_, rest, full := split(line, width)
		return len(line) - len(rest), full
	}
	if _, rest, full := split(line[:end], width); full {
		return end - len(rest), true
	}
	return end + 1, true
}

// split takes the first row off a line that is too long for one. It breaks
// between words if it can. Spaces never start a new row alone.
func split(line string, width int) (row, rest string, full bool) {
	cells, content, wordEnd, nextWord := 0, false, 0, 0
	for at := 0; at < len(line); {
		size, wide := Character(line[at:])
		space := size == 1 && line[at] == ' '
		if at > 0 && (!space && cells+wide > width || at+size > maxRowBytes) {
			if wordEnd > 0 {
				return line[:wordEnd], line[nextWord:], true
			}
			return line[:at], line[at:], true
		}
		switch {
		case !space:
			content = true
		case content:
			if line[at-1] != ' ' {
				wordEnd = at
			}
			nextWord = at + 1
		}
		cells += wide
		at += size
	}
	return "", "", false
}

// Character measures what the terminal draws as one character.
func Character(text string) (size, cells int) {
	if text[0] < utf8.RuneSelf && (len(text) == 1 || text[1] < utf8.RuneSelf) {
		return 1, 1
	}
	if len(text) > maxRowBytes {
		text = text[:completeLength(text[:maxRowBytes])]
	}
	drawn, cells := ansi.FirstGraphemeCluster(text, ansi.GraphemeWidth)
	return len(drawn), cells
}
