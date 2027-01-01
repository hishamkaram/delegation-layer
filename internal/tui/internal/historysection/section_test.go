package historysection

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/history"
	"github.com/hishamkaram/delegation-layer/internal/tui/browse"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestHistoryNoticesPreserveUnavailableSummary(t *testing.T) {
	page := ui.Page{Summary: "Exact-ID actions remain available."}
	Notices(&page, errors.New("cache unavailable"), "Disposable cache unavailable")
	for _, want := range []string{"Exact-ID actions remain available.", "History unavailable: cache unavailable", "Disposable cache unavailable"} {
		if !strings.Contains(page.Summary, want) {
			t.Fatalf("non-table history lost %q: %+v", want, page)
		}
	}
	if page.Strip != "" || page.Coverage != "" {
		t.Fatalf("unavailable history gained a table presentation: %+v", page)
	}
}

// Before the first open ends, nothing is wrong with the history.
func TestAHistoryThatIsStillOpeningIsNotUnavailable(t *testing.T) {
	section := New(nil, app.Arguments{}, t.TempDir(), browse.New(history.Options{}))
	page, err := section.Load(t.Context(), ui.PageRequest{})
	if err != nil || !strings.Contains(page.Summary, "Opening the task history") || strings.Contains(page.Summary, "navailable") {
		t.Fatalf("%q, %v", page.Summary, err)
	}
}
