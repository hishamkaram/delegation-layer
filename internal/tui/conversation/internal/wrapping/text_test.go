package wrapping

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestRowsBreakBetweenWords(t *testing.T) {
	for name, test := range map[string]struct {
		text  string
		width int
		want  []string
	}{
		"empty":                   {"", 5, []string{}},
		"fits":                    {"one two", 7, []string{"one two"}},
		"between words":           {"one two three", 8, []string{"one two", "three"}},
		"spaces at the break":     {"abcde   fgh", 5, []string{"abcde", "fgh"}},
		"long word":               {"abcdefgh", 3, []string{"abc", "def", "gh"}},
		"indented line":           {"  a bc de", 6, []string{"  a bc", "de"}},
		"indented long word":      {"  abcdef", 4, []string{"  ab", "cdef"}},
		"empty line inside":       {"a\n\nb\n", 5, []string{"a", "", "b"}},
		"tab":                     {"\ta", 8, []string{"    a"}},
		"wide characters":         {"你好吗", 4, []string{"你好", "吗"}},
		"wider than the row":      {"你好", 1, []string{"你", "好"}},
		"joined emoji":            {"👩‍👩‍👧x", 2, []string{"👩‍👩‍👧", "x"}},
		"terminal controls":       {"a\x1b[31mb\x1b]0;title\x07c\rd", 9, []string{"abcd"}},
		"spaces wider than a row": {"a" + strings.Repeat(" ", 20), 5, []string{"a"}},
	} {
		if got := Rows(test.text, test.width); !slices.Equal(got, test.want) {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}

func TestPiecesOfATextGiveTheSameRows(t *testing.T) {
	parts := []string{"word", " ", "   ", "\n", "你", "é", "e\u0301", "👩‍👩‍👧", "❤️", "🇪🇬", "longerwordthanthewidth", "\t", "\x1b[1m", "\x1b]8;;x\x1b\\"}
	random := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		var text strings.Builder
		for range 40 {
			text.WriteString(parts[random.IntN(len(parts))])
		}
		width := 1 + random.IntN(20)
		grown := New(width)
		for rest := text.String(); rest != ""; {
			size := 1 + random.IntN(min(5, len(rest)))
			grown.Write(rest[:size])
			rest = rest[size:]
		}
		want := Rows(text.String(), width)
		got := make([]string, grown.Len())
		for index := range got {
			got[index] = grown.Row(index)
			if ansi.StringWidth(got[index]) > max(2, width) {
				t.Fatalf("width %d: row %q is too wide", width, got[index])
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("width %d, text %q\n got %q\nwant %q", width, text.String(), got, want)
		}
	}
}

func TestCharactersWithoutSpaceStillEndARow(t *testing.T) {
	rows := Rows("e"+strings.Repeat("\u0301", 100_000), 10)
	for _, row := range rows {
		if len(row) > maxRowBytes {
			t.Fatalf("a row holds %d bytes", len(row))
		}
	}
	if len(rows) < 2 {
		t.Fatalf("%d rows", len(rows))
	}
}
