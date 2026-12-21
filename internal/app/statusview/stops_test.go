package statusview_test

import (
	"testing"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/proofcounter"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/timeoutproof"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stopupdate"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// Status reports a stop observation that is already recorded: repeating the
// command proves nothing again and writes nothing.
func TestStatusReportsARecordedStopObservationWithoutProvingItAgain(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	timeoutproof.Seed(t, td)
	// A complete closed lifetime: status must not re-enter recovery for it.
	custodyfixture.RecordLifetime(t, td, nil, lifetimerecord.LifetimeTerminationBudget)

	counter := &proofcounter.Counter{}
	store.SetFaultInjector(counter)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	var observed projected.Observation
	ended := queueobservation.Observation{Matched: true, State: queueprotocol.StateEnded, NumericTaskID: 7}
	if err := stopupdate.UpdateStatusStops(t.Context(), td, &observed, ended); err != nil {
		t.Fatal(err)
	}
	if len(counter.Paths()) != 0 || len(observed.Stops) != 1 || observed.Stops[0].Observation == nil {
		t.Fatalf("repeated status issued proofs %v over stops %+v; want the recorded observation and no proof", counter.Paths(), observed.Stops)
	}
}
