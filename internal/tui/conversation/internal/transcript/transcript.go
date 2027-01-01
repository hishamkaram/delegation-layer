// Package transcript keeps a person's place while a conversation grows, loses
// its oldest entries or changes its width.
package transcript

import (
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/block"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/style"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

const trimmedNotice = "Older entries are no longer kept here."

// Move is one step of reading.
type Move uint8

const (
	Up Move = iota
	Down
	PageUp
	PageDown
	Top
	Bottom
)

type Transcript struct {
	width, height int
	blocks        []*block.Block
	trimmed       bool
	// away means that the person reads earlier rows. The first visible row is
	// then row of the entry with the number anchor. Zero is the very top.
	away   bool
	anchor uint64
	row    int
}

func New() *Transcript { return &Transcript{width: 1, height: 1} }

// Resize keeps the entry at the top of the screen where it is.
func (t *Transcript) Resize(width, height int) {
	width, height = max(1, width), max(0, height)
	if width != t.width {
		held := t.held()
		before := 0
		if held != nil {
			before = held.Height()
		}
		t.width = width
		for _, shown := range t.blocks {
			shown.Refresh(width)
		}
		if held != nil && before > 0 {
			t.row = t.row * held.Height() / before
		}
	}
	t.height = height
	t.settle()
}

// Show takes over the entries that are kept now, oldest first.
func (t *Transcript) Show(entries []*conversation.Entry, trimmed bool) {
	known := make(map[uint64]*block.Block, len(t.blocks))
	for _, shown := range t.blocks {
		known[shown.Entry().Number] = shown
	}
	blocks := make([]*block.Block, len(entries))
	for index, entry := range entries {
		if shown := known[entry.Number]; shown != nil && shown.Entry() == entry {
			shown.Refresh(t.width)
			blocks[index] = shown
		} else {
			blocks[index] = block.New(entry, t.width)
		}
	}
	t.blocks, t.trimmed = blocks, trimmed
	t.settle()
}

func (t *Transcript) held() *block.Block {
	index := slices.IndexFunc(t.blocks, func(shown *block.Block) bool { return shown.Entry().Number == t.anchor })
	if index < 0 {
		return nil
	}
	return t.blocks[index]
}

// Following reports that new rows appear at the bottom of the screen.
func (t *Transcript) Following() bool { return !t.away }

func (t *Transcript) Scroll(move Move) {
	top, last, page := t.top(), t.last(), max(1, t.height-1)
	switch move {
	case Up:
		top--
	case Down:
		top++
	case PageUp:
		top -= page
	case PageDown:
		top += page
	case Top:
		top = 0
	case Bottom:
		top = last
	}
	t.stand(max(0, min(top, last)))
}

// stand puts one row at the top. The last possible place follows new rows.
func (t *Transcript) stand(top int) {
	t.away = top < t.last()
	if !t.away {
		return
	}
	t.anchor, t.row = 0, 0
	if top -= t.noticeRows(); top < 0 {
		return
	}
	for _, shown := range t.blocks {
		if top < shown.Height() {
			t.anchor, t.row = shown.Entry().Number, top
			return
		}
		top -= shown.Height()
	}
}

// settle repairs the place after entries, rows or the screen changed.
func (t *Transcript) settle() {
	if t.away {
		t.stand(t.top())
	}
}

// top is the first visible row. An entry that is gone gives way to the next.
func (t *Transcript) top() int {
	if !t.away {
		return t.last()
	}
	if t.anchor == 0 {
		return 0
	}
	at := t.noticeRows()
	for _, shown := range t.blocks {
		number := shown.Entry().Number
		if number == t.anchor {
			return at + min(t.row, max(0, shown.Height()-1))
		}
		if number > t.anchor {
			return at
		}
		at += shown.Height()
	}
	return t.last()
}

func (t *Transcript) last() int { return max(0, t.rows()-t.height) }

func (t *Transcript) rows() int {
	rows := t.noticeRows()
	for _, shown := range t.blocks {
		rows += shown.Height()
	}
	return rows
}

func (t *Transcript) noticeRows() int {
	if t.trimmed {
		return 1
	}
	return 0
}

// View draws the visible rows, always as many as the height.
func (t *Transcript) View() string {
	drawn := make([]string, 0, t.height)
	skip := t.top()
	if t.trimmed {
		if skip == 0 && t.height > 0 {
			drawn = append(drawn, style.Semantic(style.OneLine(trimmedNotice, t.width), ui.RoleWarning))
		}
		skip = max(0, skip-1)
	}
	for _, shown := range t.blocks {
		height := shown.Height()
		for index := skip; index < height && len(drawn) < t.height; index++ {
			drawn = append(drawn, shown.Row(index).Draw())
		}
		skip = max(0, skip-height)
	}
	for len(drawn) < t.height {
		drawn = append(drawn, "")
	}
	return strings.Join(drawn, "\n")
}
