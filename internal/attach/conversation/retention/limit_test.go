package retention_test

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/retention"
)

func TestACutKeepsTheNewestWholeLines(t *testing.T) {
	for name, text := range map[string]string{
		"lines":         strings.Repeat(strings.Repeat("x", 99)+"\n", 40_000),
		"empty lines":   strings.Repeat("\n", 1<<20),
		"one long line": strings.Repeat("é", 2<<20),
		"no new line":   strings.Repeat("y", 3<<20) + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			cut := retention.Cut([]byte(text))
			kept := []byte(text[cut:])
			if cost := retention.TextCost(kept); cost > retention.MaxCost || cost < retention.MaxCost/4 || !utf8.Valid(kept) {
				t.Fatalf("kept %d bytes that cost %d", len(kept), cost)
			}
			if name == "lines" && (text[cut-1] != '\n' || !bytes.HasSuffix(kept, []byte("x\n"))) {
				t.Fatal("the cut split a line")
			}
		})
	}
}
