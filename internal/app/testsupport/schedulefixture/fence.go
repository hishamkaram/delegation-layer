package schedulefixture

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
)

func AssertFenced(t *testing.T, execution *scheduleview.ExecutionResponse, releaseRef string) {
	t.Helper()
	evidence := execution.LocalEvidence
	if len(evidence.Stops) != 1 || evidence.Stops[0].Cause != stoprecord.StopCauseAutomaticAbandonment || evidence.Stops[0].RequestedAt == "" {
		t.Fatalf("durable automatic refusal was lost: %+v", evidence.Stops)
	}
	AssertWithoutResult(t, evidence)
	if evidence.ProviderStartedAt != "" || evidence.Closure.Closed || evidence.SupervisorReceipt {
		t.Fatalf("fenced task gained fabricated publication, admission or native closure: %+v", evidence)
	}
	if execution.Occurrence.Reservation != "released" || execution.Occurrence.Release == nil || execution.Occurrence.Release.Ref != releaseRef {
		t.Fatalf("runtime release reference was not preserved: %+v", execution.Occurrence)
	}
}
