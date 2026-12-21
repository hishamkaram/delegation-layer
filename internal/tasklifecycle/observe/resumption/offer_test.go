package resumption

import (
	"testing"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
)

func TestSilenceStopIsTimeoutWithDistinctContinuationCause(t *testing.T) {
	req := &taskspec.TaskRecord{Provider: "claude:print", TaskID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	records := []taskfacts.StopRecord{{Request: &stoprecord.StopRequestRecord{Cause: silencepolicy.StopCauseOutputSilence}, Observation: &stoprecord.StopObservedRecord{Terminated: true}}}
	offer := TimeoutContinuation(req, records, commonprovider.Catalog{}, sessionref.ContinuationSessionObserved, "/installed/delegate-run", "", nil, true, true)
	if offer == nil || offer.Cause != ContinuationIdleTimedOut {
		t.Fatalf("offer=%+v", offer)
	}
	records[0].Observation.Terminated = false
	if offer = TimeoutContinuation(req, records, commonprovider.Catalog{}, sessionref.ContinuationSessionObserved, "/installed/delegate-run", "", nil, true, true); offer != nil {
		t.Fatalf("unfinished stop authorized offer: %+v", offer)
	}
}
