package startupfixture

import (
	"testing"

	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestOwnerJournalNegativeIncarnationFixtureRemainsValid(t *testing.T) {
	for _, token := range []string{"darwin-v2:10:20:7", "darwin:10:20", "linux:123", "opaque-historical"} {
		changed := DifferentProcess(t, infrastartup.ProcessIdentity{PID: 7, StartToken: token})
		if _, err := changed.Reference(); err != nil {
			t.Fatalf("negative incarnation fixture became malformed: %v", err)
		}
	}
}
