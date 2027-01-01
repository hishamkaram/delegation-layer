package buffer

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/wrapping"
)

// at writes a text with | where the person is.
func at(b *Buffer) string { return b.text[:b.at] + "|" + b.text[b.at:] }

func put(width int, text string) *Buffer {
	before, after, _ := strings.Cut(text, "|")
	b := New(width)
	b.Set(before + after)
	b.move(len(before))
	return b
}

func TestKeysMoveAndDelete(t *testing.T) {
	for name, test := range map[string]struct {
		text string
		do   func(*Buffer)
		want string
	}{
		"left over an emoji":             {"a👩‍👩‍👧|b", (*Buffer).Left, "a|👩‍👩‍👧b"},
		"right over an emoji":            {"a|👩‍👩‍👧b", (*Buffer).Right, "a👩‍👩‍👧|b"},
		"left over a line break":         {"one\n|two", (*Buffer).Left, "one|\ntwo"},
		"left at the start":              {"|one", (*Buffer).Left, "|one"},
		"right at the end":               {"one|", (*Buffer).Right, "one|"},
		"word left":                      {"one two  |three", (*Buffer).WordLeft, "one |two  three"},
		"word left over a line":          {"one\n|two", (*Buffer).WordLeft, "|one\ntwo"},
		"word right":                     {"one|  two three", (*Buffer).WordRight, "one  two| three"},
		"line start":                     {"one\ntwo t|hree", (*Buffer).LineStart, "one\n|two three"},
		"line end":                       {"o|ne\ntwo", (*Buffer).LineEnd, "one|\ntwo"},
		"start":                          {"one\nt|wo", (*Buffer).Start, "|one\ntwo"},
		"end":                            {"o|ne\ntwo", (*Buffer).End, "one\ntwo|"},
		"delete left":                    {"on|e", (*Buffer).DeleteLeft, "o|e"},
		"delete left at the start":       {"|one", (*Buffer).DeleteLeft, "|one"},
		"delete only an Arabic mark":     {"بَ|ت", (*Buffer).DeleteLeft, "ب|ت"},
		"delete right":                   {"o|ne", (*Buffer).DeleteRight, "o|e"},
		"delete right at the end":        {"one|", (*Buffer).DeleteRight, "one|"},
		"delete word left":               {"one two  |three", (*Buffer).DeleteWordLeft, "one |three"},
		"delete word left stays in line": {"one\n  |two", (*Buffer).DeleteWordLeft, "one\n|two"},
		"delete word left joins lines":   {"one\n|two", (*Buffer).DeleteWordLeft, "one|two"},
		"delete word right":              {"one|  two three", (*Buffer).DeleteWordRight, "one| three"},
		"delete word right joins lines":  {"one|\ntwo", (*Buffer).DeleteWordRight, "one|two"},
		"delete to the line start":       {"one\ntwo t|hree", (*Buffer).DeleteLineStart, "one\n|hree"},
		"delete to the line end":         {"o|ne\ntwo", (*Buffer).DeleteLineEnd, "o|\ntwo"},
		"delete a line break":            {"one|\ntwo", (*Buffer).DeleteLineEnd, "one|two"},
		"up keeps the cell":              {"one two\nsix s|even", (*Buffer).Up, "one t|wo\nsix seven"},
		"up to a shorter line":           {"a\nlonger|", (*Buffer).Up, "a|\nlonger"},
		"up on the first row":            {"on|e", (*Buffer).Up, "on|e"},
		"down through a long line":       {"|one two three four", (*Buffer).Down, "one two |three four"},
		"down stays in a full row":       {"longer\nlong|\nabcdefghijkl", (*Buffer).Down, "longer\nlong\nabcd|efghijkl"},
		"down past wide characters":      {"abc|d\n你好吗", (*Buffer).Down, "abcd\n你|好吗"},
	} {
		b := put(10, test.text)
		if test.do(b); at(b) != test.want {
			t.Errorf("%s: %q, want %q", name, at(b), test.want)
		}
	}
}

func TestMovesBetweenRowsKeepTheirCell(t *testing.T) {
	b := put(20, "longest li|ne\nab\nlonger line")
	b.Down()
	b.Down()
	if got := at(b); got != "longest line\nab\nlonger lin|e" {
		t.Fatalf("%q", got)
	}
	b.Left()
	b.Up()
	b.Up()
	if got := at(b); got != "longest l|ine\nab\nlonger line" && got != "longest li|ne\nab\nlonger line" {
		t.Fatalf("%q", got)
	}
}

// An edit wraps only the rows near it, but the rows must be the same as if the
// whole text was wrapped again.
func TestAnEditLeavesTheRowsOfTheWholeText(t *testing.T) {
	parts := []string{"word", "a", " ", "   ", "\n", "\n\n", "你", "é", "\u0301", "👩", "\u200d", "👧", "\ufe0f", "\ufe0e", "❤", "🇪", "🇬", "سلام", "longerwordthanthewidth", "one two three four five six"}
	edits := []func(*Buffer){
		(*Buffer).DeleteLeft, (*Buffer).DeleteRight, (*Buffer).DeleteWordLeft, (*Buffer).DeleteWordRight, (*Buffer).DeleteLineStart, (*Buffer).DeleteLineEnd,
		(*Buffer).Left, (*Buffer).Right, (*Buffer).WordLeft, (*Buffer).WordRight, (*Buffer).Up, (*Buffer).Down, (*Buffer).Start, (*Buffer).End,
	}
	random := rand.New(rand.NewPCG(3, 4))
	for range 400 {
		b := New(1 + random.IntN(24))
		for step := range 150 {
			before := at(b)
			if random.IntN(3) > 0 {
				b.Insert(parts[random.IntN(len(parts))])
			} else {
				edits[random.IntN(len(edits))](b)
			}
			whole := New(b.width)
			whole.Set(b.text)
			if !slices.Equal(b.starts, whole.starts) {
				t.Fatalf("step %d at width %d: %q became %q\n got %v\nwant %v", step, b.width, before, at(b), b.starts, whole.starts)
			}
			if row, offset := b.Cursor(); offset > len(b.Row(row)) {
				t.Fatalf("the cursor is %d bytes into %q", offset, b.Row(row))
			}
		}
	}
}

// Rows of the editor and of the transcript break in the same places.
func TestRowsAreThoseOfTheTranscript(t *testing.T) {
	const text = "  an indented line that is long\n\nabcdefghijklmnopqrstuvwxyz 你好吗 你好吗\nend"
	for width := 1; width < 40; width++ {
		b := New(width)
		b.Set(text)
		var got []string
		for index := range b.Rows() {
			got = append(got, strings.TrimRight(b.Row(index), " "))
		}
		if want := wrapping.Rows(text, width); !slices.Equal(got, want) {
			t.Fatalf("width %d\n got %q\nwant %q", width, got, want)
		}
	}
}
