package closure

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/internal/launchfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
)

func TestLifetimeEvidenceRefusesLaunchesBeyondCapacity(t *testing.T) {
	launches := make([]lifetimerecord.LifetimeLaunchRecord, 0, launchset.MaxLifetimeLaunches+1)
	for sequence := uint64(1); sequence <= launchset.MaxLifetimeLaunches+1; sequence++ {
		launches = append(launches, launchfixture.Launch(sequence, "start"))
	}
	if err := validateLifetimeEvidenceRecords(LifetimeEvidence{Launches: launches}); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("evidence beyond capacity = %v, want evidence fault", err)
	}
}
