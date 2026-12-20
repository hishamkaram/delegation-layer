package historysummary

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/history"
)

func TestTaskCoverageKeepsIncompleteDiscoveryAndDatedOrderExplicit(t *testing.T) {
	strip, detail := Describe(history.Progress{Incomplete: true, Indexed: 12, Observed: 8, Unobserved: 3, Faults: 1}, history.OrderObserved)
	if strings.Contains(strip, "\n") || !strings.HasPrefix(strip, "Dated • discovery incomplete") || !strings.Contains(strip, "12 indexed • 8 observed • 3 unobserved • 1 faults") || !strings.Contains(strip, "order:observed") {
		t.Fatalf("compact coverage lost qualification or counts: %q", strip)
	}
	for _, want := range []string{"last observed", "dated evidence, not creation time", "recent among indexed records", "not current global status"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("coverage omitted %q: %s", want, detail)
		}
	}
}
