package details

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/internal/framefixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestDetailsShareStructuredSourceAndBoundPreview(t *testing.T) {
	fullID := "remote:" + strings.Repeat("f", 32)
	entry := ui.Entry{Detail: "obsolete duplicate", Details: []ui.DetailGroup{
		{Title: "Identity", Fields: []ui.DetailField{{Label: "Task", Value: fullID}}},
		{Title: "Evidence", Fields: []ui.DetailField{{Label: "Liveness", Value: "undetermined"}, {Label: "Fault", Value: "previous evidence retained"}}},
	}}
	full := ansi.Strip(DetailText(entry))
	if !strings.Contains(full, "Task: "+fullID) || !strings.Contains(full, "Evidence ──\nLiveness: undetermined") || strings.Contains(full, "obsolete duplicate") {
		t.Fatalf("detail source lost structured evidence: %q", full)
	}
	preview := Details(entry, 18, 4)
	framefixture.AssertFits(t, preview, 18, 4)
	if !strings.Contains(preview, "Enter: full detai") {
		t.Fatalf("clipped detail has no full-view hint: %q", preview)
	}
	if got := DetailText(ui.Entry{Detail: "legacy\x1b[2J\nsection"}); got != "legacy\nsection" {
		t.Fatalf("legacy fallback was not sanitized: %q", got)
	}
}
