// Package editor is the line a person writes on: which key does what, and how
// the text, its place for the next character and the prompt are drawn.
package editor

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/editor/internal/buffer"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/wrapping"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
)

// Marker stands before every row.
const Marker = "> "

// firstWidth holds until the first Resize.
const firstWidth = 80

type Editor struct {
	text    *buffer.Buffer
	prompt  string
	focused bool
	// The view shows height rows from top on.
	width, height, top int
}

func New() *Editor {
	e := &Editor{text: buffer.New(firstWidth)}
	e.Resize(firstWidth, 1)
	return e
}

// Prompt is what an empty line shows.
func (e *Editor) Prompt(text string) { e.prompt = text }

func (e *Editor) Text() string { return e.text.Text() }

func (e *Editor) SetText(text string) { e.text.Set(clean(text)) }

func (e *Editor) Focus() { e.focused = true }

func (e *Editor) Blur() { e.focused = false }

// Resize gives the text its width and as many rows as it takes, at most limit.
// One cell stays free for the cursor behind a full row.
func (e *Editor) Resize(width, limit int) {
	e.width = max(1, width-len(Marker)-1)
	e.text.Resize(e.width)
	e.height = min(e.text.Rows(), max(1, limit))
	row, _ := e.text.Cursor()
	e.top = min(max(e.top, row-e.height+1), row, e.text.Rows()-e.height)
}

// View draws exactly as many rows as Resize left.
func (e *Editor) View() string {
	if e.text.Len() == 0 {
		// The cursor stands on its first character and needs no cell behind it.
		return e.draw(e.prompt, 0, e.width+1, lipgloss.NewStyle().Faint(true))
	}
	cursor, offset := e.text.Cursor()
	rows := make([]string, e.height)
	for index := range rows {
		if at := e.top + index; at == cursor {
			rows[index] = e.draw(e.text.Row(at), offset, e.width, lipgloss.NewStyle())
		} else {
			rows[index] = Marker + fit(e.text.Row(at), e.width)
		}
	}
	return strings.Join(rows, "\n")
}

// draw shows at most width cells of the row that has the cursor. Behind them is
// one more for it, so spaces that are wider than the row cannot push it out.
func (e *Editor) draw(row string, cursor, width int, text lipgloss.Style) string {
	if !e.focused {
		return Marker + text.Render(fit(row, width))
	}
	before, under, after := fit(row[:cursor], width), " ", ""
	if cursor < len(row) {
		size, _ := wrapping.Character(row[cursor:])
		under, after = row[cursor:cursor+size], row[cursor+size:]
	}
	left := width + 1 - ansi.StringWidth(before)
	if under = terminal.Safe(under); ansi.StringWidth(under) == 0 || ansi.StringWidth(under) > left {
		under = " "
	}
	after = fit(after, max(0, width-ansi.StringWidth(before)-ansi.StringWidth(under)))
	return Marker + text.Render(before) + text.Reverse(true).Render(under) + text.Render(after)
}

func fit(row string, width int) string { return ansi.Truncate(terminal.Safe(row), width, "") }

// AtTop and AtBottom report that the cursor is on the first or last row, from
// where up and down lead out of the text.
func (e *Editor) AtTop() bool {
	row, _ := e.text.Cursor()
	return row == 0
}

func (e *Editor) AtBottom() bool {
	row, _ := e.text.Cursor()
	return row == e.text.Rows()-1
}

// Press does what a key means here. It refuses an addition that would make the
// text larger than room bytes, and then says why.
func (e *Editor) Press(key tea.KeyPressMsg, room int) error {
	if edit, found := keys[key.String()]; found {
		edit(e.text)
		return nil
	}
	if newLine[key.String()] {
		return e.add("\n", room)
	}
	return e.add(key.Text, room)
}

// Paste adds text whole or not at all.
func (e *Editor) Paste(text string, room int) error { return e.add(text, room) }

func (e *Editor) add(text string, room int) error {
	if text = clean(text); text == "" {
		return nil
	}
	if e.text.Len()+len(text) > room {
		return fmt.Errorf("not added: this text may have at most %d bytes", room)
	}
	e.text.Insert(text)
	return nil
}

// clean leaves out control characters. A tab becomes four spaces.
func clean(text string) string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "    ").Replace(text)
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}
