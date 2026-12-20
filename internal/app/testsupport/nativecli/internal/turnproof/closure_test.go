package turnproof

import (
	"testing"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

func TestRuntimeRestartLiveCodexCountsCapabilityAndSingleTurn(t *testing.T) {
	for _, variant := range []string{"capability and one turn", "missing capability", "extra turn", "missing provider receipt", "incomplete termination", "nonempty scope"} {
		t.Run(variant, func(t *testing.T) {
			// Independently pin this scenario's two required native commands;
			// canonical identity/digest validation is owned by readClosure.
			evidence := taskfacts.TaskEvidence{Started: &startedrecord.ProviderStartedRecord{}, Lifetime: lifetimeclosure.LifetimeEvidence{
				Launches:    make([]lifetimerecord.LifetimeLaunchRecord, 2),
				Termination: &lifetimerecord.LifetimeTerminationRecord{LaunchCount: 2, ScopeEmpty: true},
			}}
			switch variant {
			case "capability and one turn":
			case "missing capability":
				evidence.Lifetime.Launches = evidence.Lifetime.Launches[:1]
				evidence.Lifetime.Termination.LaunchCount = 1
			case "extra turn":
				evidence.Lifetime.Launches = append(evidence.Lifetime.Launches, lifetimerecord.LifetimeLaunchRecord{})
				evidence.Lifetime.Termination.LaunchCount = 3
			case "missing provider receipt":
				evidence.Started = nil
			case "incomplete termination":
				evidence.Lifetime.Termination.LaunchCount = 1
			case "nonempty scope":
				evidence.Lifetime.Termination.ScopeEmpty = false
			default:
				t.Fatal("unknown launch fixture")
			}
			err := validateRuntimeRestartLiveCodexLaunches(evidence)
			if (err == nil) != (variant == "capability and one turn") {
				t.Fatalf("scenario launch acceptance=%t: %v", err == nil, err)
			}
		})
	}
}
