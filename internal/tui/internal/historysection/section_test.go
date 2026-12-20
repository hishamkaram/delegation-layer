package historysection

import (
	"errors"
	"strings"
	"testing"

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
