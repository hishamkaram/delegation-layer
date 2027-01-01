package block

import (
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/wrapping"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

// Block keeps the rows of one entry for one width. Text that only grew costs
// only its new part.
type Block struct {
	entry   *conversation.Entry
	width   int
	version int
	head    []Row
	// text and taken belong to an entry with text that grows.
	text  *wrapping.Text
	taken int
}

func New(entry *conversation.Entry, width int) *Block {
	b := &Block{entry: entry, width: width}
	b.build()
	return b
}

// Entry names the entry that the rows show.
func (b *Block) Entry() *conversation.Entry { return b.entry }

// Refresh follows changes of the entry and of the width.
func (b *Block) Refresh(width int) {
	if width != b.width || b.version != b.entry.Version {
		b.width = width
		b.build()
		return
	}
	b.grow()
}

func (b *Block) build() {
	b.version, b.text, b.taken = b.entry.Version, nil, 0
	switch b.entry.Kind {
	case conversation.Speech:
		b.head, b.text = heading("Agent", "", ui.RoleNeutral, b.width), wrapping.New(b.width)
	case conversation.Result:
		b.head, b.text = heading("Final result", "verified", ui.RolePositive, b.width), wrapping.New(b.width)
	case conversation.Rejected:
		b.head = rejection(b.entry.Reasons, b.width)
	case conversation.Step:
		b.head = step(b.entry.Tool, b.width)
	case conversation.Notice, conversation.Undescribed, conversation.Skipped, conversation.OrderUnknown:
		b.head = remark(b.entry, b.width)
	case conversation.Question:
		b.head = question(b.entry.Asked, b.width)
	case conversation.Message:
		b.head = message(b.entry.Sent, b.width)
	}
	b.grow()
}

func (b *Block) grow() {
	if b.text != nil && b.entry.TextLength() > b.taken {
		b.text.Write(b.entry.TextFrom(b.taken))
		b.taken = b.entry.TextLength()
	}
}

func (b *Block) Height() int {
	if b.text == nil {
		return len(b.head)
	}
	return len(b.head) + b.text.Len()
}

func (b *Block) Row(index int) Row {
	if index < len(b.head) {
		return b.head[index]
	}
	return Row{Text: b.text.Row(index - len(b.head))}
}

// heading separates an entry from the one before it and says what it is.
func heading(title, fact string, role ui.DisplayRole, width int) []Row {
	if fact != "" {
		title += " · " + fact
	}
	return append([]Row{{}}, rows(title, width, Row{Heading: true, Role: role})...)
}

// rows wraps text and gives every row the same emphasis.
func rows(text string, width int, like Row) []Row {
	var wrapped []Row
	for _, line := range wrapping.Rows(text, width) {
		like.Text = line
		wrapped = append(wrapped, like)
	}
	return wrapped
}
