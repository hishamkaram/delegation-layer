package settlement

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestStartupSettlementShapeIsDataOnly(t *testing.T) {
	intent := startupfixture.StartupIntentFixture(t)
	record := Record{Protocol: infraprotocol.RecordProtocolVersion, Startup: startupfixture.SettlementReference(t, intent), ObservedBootID: intent.Inputs.BootID, SettledAt: intent.Deadline, Reason: UnassumedExpired}
	if err := record.Validate(intent); err != nil {
		t.Fatal(err)
	}
	for _, fault := range []string{"protocol", "reference", "unknown boot", "reason", "publication without assumption", "premature", "hash"} {
		t.Run(fault, func(t *testing.T) {
			changed := record
			switch fault {
			case "protocol":
				changed.Protocol++
			case "reference":
				changed.Startup.Sequence++
			case "unknown boot":
				changed.ObservedBootID = "unknown"
			case "reason":
				changed.Reason = "caller-selected"
			case "publication without assumption":
				changed.PublicationSHA256 = taskdigest.ComputeSHA256([]byte("publication"))
			case "premature":
				changed.SettledAt = intent.AcceptedAt
			case "hash":
				changed.AssumptionSHA256 = "bad"
			}
			if err := changed.Validate(intent); err == nil {
				t.Fatal("malformed settlement accepted")
			}
		})
	}
}
