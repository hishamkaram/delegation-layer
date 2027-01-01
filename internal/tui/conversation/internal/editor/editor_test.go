package editor

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func opened() *Editor {
	e := New()
	e.Resize(20, 3)
	e.Focus()
	return e
}

func update(t *testing.T, e *Editor, message tea.Msg, room int) error {
	t.Helper()
	switch typed := message.(type) {
	case tea.PasteMsg:
		return e.Paste(typed.Content, room)
	case tea.KeyPressMsg:
		return e.Press(typed, room)
	}
	t.Fatalf("%T is not written", message)
	return nil
}

func TestAPasteIsTakenWholeOrNotAtAll(t *testing.T) {
	const pasted = "one\r\n\ttwo\rthree\n"
	e := opened()
	if err := update(t, e, tea.PasteMsg{Content: pasted}, 100); err != nil || e.Text() != "one\n    two\nthree\n" {
		t.Fatalf("%q %v", e.Text(), err)
	}
	if err := update(t, e, tea.PasteMsg{Content: "x"}, len(e.Text())); err == nil || strings.Contains(e.Text(), "x") {
		t.Fatalf("a full text took more: %v", err)
	}
	long := strings.Repeat("a line of text\n", 20_000)
	e = opened()
	if err := update(t, e, tea.PasteMsg{Content: long}, 1<<20); err != nil || e.Text() != long {
		t.Fatalf("%d of %d bytes were taken: %v", len(e.Text()), len(long), err)
	}
}

func TestOnlyItsOwnKeyAddsALine(t *testing.T) {
	e := opened()
	for _, key := range []tea.KeyPressMsg{{Code: 'a', Text: "a"}, {Code: 'j', Mod: tea.ModCtrl}, {Code: 'b', Text: "b"}, {Code: tea.KeyEnter}, {Code: 'v', Mod: tea.ModCtrl}} {
		if err := update(t, e, key, 100); err != nil {
			t.Fatal(err)
		}
	}
	if e.Text() != "a\nb" {
		t.Fatalf("%q", e.Text())
	}
}

func TestTheEdgesOfTheTextLeadOut(t *testing.T) {
	e := opened()
	e.SetText(strings.Repeat("word ", 10) + "\nlast")
	if e.AtTop() || !e.AtBottom() {
		t.Fatalf("top %t, bottom %t", e.AtTop(), e.AtBottom())
	}
	for range 10 {
		if err := update(t, e, tea.KeyPressMsg{Code: tea.KeyUp}, 100); err != nil {
			t.Fatal(err)
		}
	}
	if !e.AtTop() || e.AtBottom() {
		t.Fatalf("top %t, bottom %t", e.AtTop(), e.AtBottom())
	}
}

func TestTheViewFitsAndShowsNoControlBytes(t *testing.T) {
	e := opened()
	if err := update(t, e, tea.PasteMsg{Content: "\x1b[31mred\x07 " + strings.Repeat("你好", 30)}, 1000); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(e.Text(), "\x1b\x07") {
		t.Fatalf("%q", e.Text())
	}
	e.Resize(20, 3)
	lines := strings.Split(e.View(), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d lines", len(lines))
	}
	for _, line := range lines {
		if ansi.StringWidth(line) > 20 {
			t.Fatalf("%q is wider than the pane", line)
		}
	}
}

// Text is seen from its start as long as there is room, and never without the
// place where it goes on.
func TestTheWholeTextIsInViewIfThereIsRoom(t *testing.T) {
	const room = 12
	for name, typed := range map[string][]tea.Msg{
		"typed words":     letters("first " + strings.Repeat("some words ", 12)),
		"typed wide text": letters("first " + strings.Repeat("好", 90)),
		"typed spaces":    letters("first " + strings.Repeat("a    b ", 20)),
		"one long word":   letters("first" + strings.Repeat("x", 150)),
		"a paste":         {tea.PasteMsg{Content: "first\n\nsecond\nthird"}},
		"many pastes":     {tea.PasteMsg{Content: "first\n"}, tea.PasteMsg{Content: strings.Repeat("a👩‍👩‍👧b ", 20)}},
	} {
		for _, width := range []int{80, 38} {
			e := opened()
			for _, message := range typed {
				if err := update(t, e, message, 4000); err != nil {
					t.Fatal(err)
				}
				e.Resize(width, room)
				if view := ansi.Strip(e.View()); e.Text() != "" && !strings.HasPrefix(view, "> "+e.Text()[:1]) {
					t.Fatalf("%s in %d cells hides its start:\n%s", name, width, view)
				}
			}
			if rows := strings.Split(ansi.Strip(e.View()), "\n"); len(rows) > 1 && strings.TrimSpace(rows[len(rows)-1]) == ">" && strings.TrimSpace(rows[len(rows)-2]) == ">" {
				t.Errorf("%s in %d cells has rows to spare:\n%s", name, width, strings.Join(rows, "\n"))
			}
		}
	}
}

func TestTextWithoutRoomShowsWhereItGoesOn(t *testing.T) {
	e := opened()
	if err := update(t, e, tea.PasteMsg{Content: "first\nsecond\nthird\nlast"}, 100); err != nil {
		t.Fatal(err)
	}
	for _, size := range []struct {
		limit       int
		first, last bool
	}{{2, false, true}, {4, true, true}, {1, false, true}} {
		e.Resize(20, size.limit)
		view := e.View()
		if strings.Count(view, "\n") != size.limit-1 || strings.Contains(view, "first") != size.first || strings.Contains(view, "last") != size.last {
			t.Fatalf("%+v:\n%s", size, view)
		}
	}
	// The limit is one of the view, not of the text.
	if err := update(t, e, tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}, 100); err != nil || !strings.HasSuffix(e.Text(), "last\n") {
		t.Fatalf("%q %v", e.Text(), err)
	}
}

func TestTheCursorStaysInViewWhenTheWidthOrTheTextChanges(t *testing.T) {
	e := opened()
	for _, words := range []int{60, 3, 200} {
		e.SetText(strings.Repeat("some words ", words) + "END")
		for _, width := range []int{80, 38, 20, 12, 80} {
			for _, limit := range []int{3, 1, 6} {
				e.Resize(width, limit)
				if view := ansi.Strip(e.View()); !strings.Contains(view, "END") {
					t.Fatalf("%d words in %d cells and %d rows hide the cursor:\n%s", words, width, limit, view)
				}
			}
		}
	}
}

// The cursor is always drawn once, in the row where the next character goes, and
// never makes a row wider than the editor.
func TestTheCursorIsDrawnWhereThePersonWrites(t *testing.T) {
	const on, off = "\x1b[7m", "\x1b[m"
	for name, test := range map[string]struct {
		text string
		left int
		want string
	}{
		"behind the text":              {"one", 0, "> one" + on + " " + off},
		"on a letter":                  {"one", 2, "> o" + on + "n" + off + "e"},
		"on a wide character":          {"a你b", 2, "> a" + on + "你" + off + "b"},
		"on a line break":              {"one\ntwo", 4, "> one" + on + " " + off + "\n> two"},
		"in an empty last line":        {"one\n", 0, "> one\n> " + on + " " + off},
		"behind a full row":            {"abcdefghi", 0, "> abcdefghi" + on + " " + off},
		"behind spaces without a cell": {"abcdefghi    ", 0, "> abcdefghi" + on + " " + off},
		"on one of those spaces":       {"abcdefghi    ", 1, "> abcdefghi" + on + " " + off},
	} {
		e := New()
		e.Focus()
		e.SetText(test.text)
		for range test.left {
			if err := e.Press(tea.KeyPressMsg{Code: tea.KeyLeft}, 100); err != nil {
				t.Fatal(err)
			}
		}
		e.Resize(12, 5)
		if got := e.View(); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
		if e.Blur(); strings.Contains(e.View(), on) {
			t.Errorf("%s: a cursor without the focus", name)
		}
	}
}

// Marks that turn the direction of the text stay in it, but the terminal does
// not get them.
func TestDirectionMarksCannotScrambleTheScreen(t *testing.T) {
	e := opened()
	if err := e.Paste("a\u202eb\u202cc", 100); err != nil || e.Text() != "a\u202eb\u202cc" {
		t.Fatalf("%q %v", e.Text(), err)
	}
	e.Resize(20, 3)
	if view := ansi.Strip(e.View()); view != "> abc " {
		t.Fatalf("%q", view)
	}
}

func letters(text string) []tea.Msg {
	var typed []tea.Msg
	for _, letter := range text {
		typed = append(typed, tea.KeyPressMsg{Code: letter, Text: string(letter)})
	}
	return typed
}
