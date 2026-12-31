// Package displaytest writes display output as short lines that a converter's
// test can compare.
package displaytest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// Lines converts every line and writes each output as one short line.
func Lines(t *testing.T, converter display.Converter, output string) []string {
	t.Helper()
	var shown []string
	semantic, read := providerjson.Records(strings.NewReader(output), strings.NewReader(output), func(line providerjson.Value, _ uint64) error {
		return converter.Line(line, func(sent display.Output) error {
			shown = append(shown, brief(sent))
			return nil
		})
	})
	if err := errors.Join(semantic, read); err != nil {
		t.Fatal(err)
	}
	return shown
}

func brief(sent display.Output) string {
	switch sent.Kind {
	case display.KindText:
		return fmt.Sprintf("%s %s %d %s", sent.Text.Mode, sent.Text.Item, sent.Text.Part, sent.Text.Text)
	case display.KindTool:
		tool := sent.Tool
		line := fmt.Sprintf("%s %s %s [%s]", tool.Status, tool.Item, tool.Name, tool.Summary)
		if tool.ExitCode != nil {
			line += fmt.Sprintf(" exit %d", *tool.ExitCode)
		}
		if tool.Output != nil {
			line += " printed " + tool.Output.Tail
		}
		return line
	case display.KindNotice:
		return fmt.Sprintf("%s: %s", sent.Notice.Level, sent.Notice.Text)
	case display.KindUnknown:
		return "unknown " + sent.Unknown.Name
	case display.KindUnreadable:
		return fmt.Sprintf("unreadable %d+%d %s", sent.Unreadable.Offset, sent.Unreadable.Length, sent.Unreadable.Reason)
	}
	return "no kind"
}

// Require compares two lists of short lines.
func Require(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("shown:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
