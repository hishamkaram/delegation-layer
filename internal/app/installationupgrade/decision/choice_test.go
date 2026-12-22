package decision_test

import (
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/decision"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/work"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
)

func TestConsentDoesNotCoverDifferentWork(t *testing.T) {
	old := work.Inventory{Running: []string{"old"}, Queued: []string{"ready"}}
	changed := work.Inventory{Running: []string{"ready", "different"}}
	if decision.Covers(old, changed) || !decision.Covers(old, work.Inventory{Running: []string{"ready"}}) {
		t.Fatal("approval did not follow task identity")
	}
	p := decision.Prompt{Input: strings.NewReader("cancel\nwait\n"), Output: io.Discard}
	for _, want := range []policy.Tasks{policy.Cancel, policy.Wait, ""} {
		if choice, err := p.Ask(changed); err != nil || choice != want {
			t.Fatalf("next choice %q, want %q: %v", choice, want, err)
		}
	}
}
