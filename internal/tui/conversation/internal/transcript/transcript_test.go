package transcript

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
)

func says(read *conversation.Conversation, item, text string) {
	read.Apply(record.Record{Output: &display.Output{Text: &display.Text{Item: item, Mode: display.Append, Part: 1, Text: text}}})
}

// reading holds twenty entries of two rows each: a line and its heading, and a
// blank row before them.
func reading() (*conversation.Conversation, *Transcript) {
	read := conversation.New()
	for index := range 20 {
		says(read, fmt.Sprint(index), fmt.Sprintf("line %d", index))
	}
	shown := New()
	shown.Resize(20, 6)
	shown.Show(read.Entries(), false)
	return read, shown
}

func visible(shown *Transcript) string { return ansi.Strip(shown.View()) }

func TestTheEndStaysInViewUntilThePersonScrollsAway(t *testing.T) {
	read, shown := reading()
	if !shown.Following() || !strings.HasSuffix(visible(shown), "line 19") {
		t.Fatalf("%q", visible(shown))
	}
	shown.Scroll(PageUp)
	held := visible(shown)
	says(read, "new", "more\nand more")
	shown.Show(read.Entries(), false)
	if shown.Following() || visible(shown) != held {
		t.Fatalf("new text moved the page: %q, was %q", visible(shown), held)
	}
	shown.Scroll(Bottom)
	if !shown.Following() || !strings.HasSuffix(visible(shown), "and more") {
		t.Fatalf("%q", visible(shown))
	}
}

func TestScrollingStopsAtBothEnds(t *testing.T) {
	_, shown := reading()
	shown.Scroll(Top)
	first := visible(shown)
	shown.Scroll(Up)
	shown.Scroll(PageUp)
	if visible(shown) != first || !strings.Contains(first, "line 0") {
		t.Fatalf("%q", visible(shown))
	}
	for range 100 {
		shown.Scroll(Down)
	}
	if !shown.Following() || !strings.HasSuffix(visible(shown), "line 19") {
		t.Fatalf("%q", visible(shown))
	}
}

func TestLosingOldEntriesKeepsThePlace(t *testing.T) {
	read, shown := reading()
	shown.Scroll(Top)
	for range 30 {
		shown.Scroll(Down)
	}
	held := visible(shown)
	shown.Show(read.Entries()[5:], true)
	if visible(shown) != held {
		t.Fatalf("%q, was %q", visible(shown), held)
	}
	shown.Show(read.Entries()[14:], true)
	if !strings.Contains(visible(shown), "line 14") {
		t.Fatalf("the page did not move to the oldest entry left: %q", visible(shown))
	}
	shown.Scroll(Top)
	if !strings.HasPrefix(visible(shown), trimmedNotice[:19]) {
		t.Fatalf("nothing says that entries are missing: %q", visible(shown))
	}
}

func TestANewWidthKeepsTheEntryAtTheTop(t *testing.T) {
	read := conversation.New()
	for index := range 10 {
		says(read, fmt.Sprint(index), fmt.Sprintf("start-%d %s", index, strings.Repeat("word ", 40)))
	}
	shown := New()
	shown.Resize(40, 4)
	shown.Show(read.Entries(), false)
	shown.Scroll(Top)
	for !strings.Contains(visible(shown), "start-5") {
		shown.Scroll(Down)
	}
	shown.Scroll(Down)
	shown.Scroll(Down)
	shown.Scroll(Down)
	anchor := shown.anchor
	shown.Resize(17, 4)
	if shown.anchor != anchor || shown.Following() {
		t.Fatalf("entry %d is at the top, was %d", shown.anchor, anchor)
	}
	shown.Resize(17, 1000)
	if !shown.Following() || strings.Count(shown.View(), "\n") != 999 {
		t.Fatal("a screen with room for everything does not show it")
	}
}
