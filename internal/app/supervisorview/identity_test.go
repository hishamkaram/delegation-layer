package supervisorview_test

import (
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	taskqueueview "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
)

func TestSupervisorResponseDoesNotInventUnmatchedNumericID(t *testing.T) {
	unknown := taskqueueview.DescribeSupervisor(queueobservation.Observation{Matched: false, State: queueprotocol.StateUnknown, NumericTaskID: 99})
	if unknown.NumericTaskID != nil {
		t.Fatalf("unmatched observation fabricated numeric ID: %+v", unknown)
	}
	id := int64(17)
	bound := taskqueueview.DescribeSupervisor(queueobservation.Observation{Matched: false, State: queueprotocol.StateUnknown, NumericTaskID: 99, Identity: queueprotocol.Identity{NumericTaskID: &id}})
	if bound.NumericTaskID == nil || *bound.NumericTaskID != id {
		t.Fatalf("explicit bound ID was not retained: %+v", bound)
	}
}
