package settlement

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
)

func TestStartupSettlementDeadlineAndUnknownBoot(t *testing.T) {
	intent := startupfixture.StartupIntentFixture(t)
	deadline, err := infraprotocol.CanonicalStartupTime(intent.Deadline)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		when time.Time
		want bool
	}{{"before", deadline.Add(-time.Nanosecond), false}, {"at", deadline, true}} {
		t.Run(test.name, func(t *testing.T) {
			reason, observeErr := Observe(intent, nil, intent.Inputs.BootID, test.when, processwatch.ProcessPresent)
			if (observeErr == nil) != test.want || (test.want && reason != UnassumedExpired) {
				t.Fatalf("deadline boundary reason=%s err=%v", reason, observeErr)
			}
		})
	}
	if _, err = Observe(intent, nil, "unknown", deadline, processwatch.ProcessPresent); err == nil {
		t.Fatal("unknown observing boot accepted")
	}
}
