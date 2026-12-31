// Package editor is the line a person writes on. It refuses text that it cannot
// hold whole, because the text area under it would cut it without a word.
package editor

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
)

// maxLines is where the text area starts to drop lines.
const maxLines = 10_000

// Marker stands before every row.
const Marker = "> "

type Editor struct{ area textarea.Model }

func New() *Editor {
	area := textarea.New()
	area.CharLimit, area.MaxHeight, area.ShowLineNumbers, area.Prompt = 0, 0, false, Marker
	area.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("ctrl+j", "shift+enter", "alt+enter"))
	// The terminal pastes by itself. Reading or writing the clipboard here would
	// need another program.
	area.KeyMap.Paste.SetEnabled(false)
	area.KeyMap.CopySelection.SetEnabled(false)
	return &Editor{area: area}
}

// Prompt is what an empty line shows.
func (e *Editor) Prompt(text string) { e.area.Placeholder = text }

func (e *Editor) Text() string { return e.area.Value() }

func (e *Editor) SetText(text string) { e.area.SetValue(text) }

func (e *Editor) Focus() tea.Cmd { return e.area.Focus() }

func (e *Editor) Blur() { e.area.Blur() }

// Resize gives the text its width and as many rows as it takes, at most limit.
// The text area measures and scrolls itself, but only here: with a largest
// height it would refuse further lines and forget how it wrapped the others.
func (e *Editor) Resize(width, limit int) {
	e.area.DynamicHeight, e.area.MaxHeight = true, max(1, limit)
	e.area.SetWidth(max(1, width))
	e.area.DynamicHeight, e.area.MaxHeight = false, 0
	// It can only scroll within what it drew last, so it draws the new rows
	// before it looks for the cursor.
	_ = e.area.View()
	e.area.SetHeight(e.area.Height())
}

func (e *Editor) View() string { return e.area.View() }

// AtTop and AtBottom report that the cursor is on the first or last row, from
// where up and down lead out of the text.
func (e *Editor) AtTop() bool { return e.area.Line() == 0 && e.area.LineInfo().RowOffset == 0 }

func (e *Editor) AtBottom() bool {
	line := e.area.LineInfo()
	return e.area.Line() == e.area.LineCount()-1 && line.RowOffset >= line.Height-1
}

// Update edits the text. It refuses an addition that would make the text larger
// than room bytes, and then says why. A tab becomes four spaces.
func (e *Editor) Update(message tea.Msg, room int) (tea.Cmd, error) {
	added := ""
	switch typed := message.(type) {
	case tea.PasteMsg:
		added = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "    ").Replace(typed.Content)
		message = tea.PasteMsg{Content: added}
	case tea.KeyPressMsg:
		added = typed.Text
		if key.Matches(typed, e.area.KeyMap.InsertNewline) {
			added = "\n"
		}
	}
	switch {
	case added == "":
	case e.area.LineCount()+strings.Count(added, "\n") > maxLines:
		return nil, fmt.Errorf("not added: the text would have more than %d lines", maxLines)
	case len(e.area.Value())+len(added) > room:
		return nil, fmt.Errorf("not added: this text may have at most %d bytes", room)
	}
	var cmd tea.Cmd
	e.area, cmd = e.area.Update(message)
	return cmd, nil
}
