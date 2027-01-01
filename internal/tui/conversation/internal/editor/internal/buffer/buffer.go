// Package buffer holds a text, the place in it where a person writes, and the
// rows that it takes. An edit wraps only the rows near it again, so a long text
// costs no more to write in than a short one.
package buffer

import (
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/wrapping"
)

// Buffer has always at least one row.
type Buffer struct {
	text  string
	width int
	// starts says where each row begins.
	starts []int
	// at is where the next character goes. goal is the cell that moves between
	// rows aim for, or -1.
	at, goal int
}

// New wraps at width cells.
func New(width int) *Buffer { return &Buffer{width: max(1, width), starts: []int{0}, goal: -1} }

func (b *Buffer) Text() string { return b.text }

func (b *Buffer) Len() int { return len(b.text) }

// Rows counts the rows.
func (b *Buffer) Rows() int { return len(b.starts) }

// Row returns one row. Spaces at its end can be wider than the row.
func (b *Buffer) Row(index int) string { return b.text[b.starts[index]:b.end(index)] }

// end leaves out the line break.
func (b *Buffer) end(index int) int {
	if index == len(b.starts)-1 {
		return len(b.text)
	}
	if next := b.starts[index+1]; b.text[next-1] != '\n' {
		return next
	}
	return b.starts[index+1] - 1
}

// Cursor returns the row where the person writes and the bytes before that
// place in the row.
func (b *Buffer) Cursor() (row, offset int) {
	row = b.row(b.at)
	return row, b.at - b.starts[row]
}

// row finds the last row that begins at or before a place.
func (b *Buffer) row(at int) int {
	index, found := slices.BinarySearch(b.starts, at)
	if !found {
		index--
	}
	return index
}

// Resize wraps the text at another width.
func (b *Buffer) Resize(width int) {
	if width = max(1, width); width != b.width {
		b.width, b.goal = width, -1
		b.wrap([]int{0}, nil, 0)
	}
}

// Set replaces the text. The person goes on at its end.
func (b *Buffer) Set(text string) { b.replace(0, len(b.text), text) }

// Insert adds text where the person writes.
func (b *Buffer) Insert(text string) { b.replace(b.at, b.at, text) }

func (b *Buffer) replace(from, to int, with string) {
	// A shorter word can go back to the row above, and what that row can take
	// decides about the one above it.
	keep := max(0, b.row(from)-2)
	after, _ := slices.BinarySearch(b.starts, to)
	later := b.starts[after:]
	b.text = strings.Join([]string{b.text[:from], with, b.text[to:]}, "")
	b.at, b.goal = from+len(with), -1
	b.wrap(slices.Clone(b.starts[:keep+1]), later, len(with)-(to-from))
}

// wrap finds the rows after the last of starts. later are the rows from before
// the change whose text only moved by shift bytes. Once one of them begins a row
// again, so do all that follow.
func (b *Buffer) wrap(starts, later []int, shift int) {
	for start := starts[len(starts)-1]; ; {
		length, more := wrapping.Next(b.text[start:], b.width)
		if !more {
			break
		}
		start += length
		for len(later) > 0 && later[0]+shift < start {
			later = later[1:]
		}
		if len(later) > 0 && later[0]+shift == start {
			for _, moved := range later {
				starts = append(starts, moved+shift)
			}
			break
		}
		starts = append(starts, start)
	}
	b.starts = starts
}
