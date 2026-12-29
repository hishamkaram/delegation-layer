package author_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
)

func TestLabelAcceptsShortVisibleTextOnly(t *testing.T) {
	for _, label := range []string{"", "cli", "Lead agent", "هشام", strings.Repeat("x", author.MaxBytes)} {
		if err := author.Validate(label); err != nil {
			t.Errorf("Validate(%q) = %v", label, err)
		}
	}
	for _, label := range []string{" ", " lead", "lead\n", "le\x00ad", "le\x1b[31mad", "\xff", strings.Repeat("x", author.MaxBytes+1)} {
		if err := author.Validate(label); err == nil {
			t.Errorf("Validate(%q) accepted an unsafe label", label)
		}
	}
}

func TestMissingLabelIsShownAsUnknown(t *testing.T) {
	if author.Display("") != "unknown author" || author.Display("lead") != "lead" {
		t.Fatalf("shown authors: %q, %q", author.Display(""), author.Display("lead"))
	}
}
