package taskdir

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// Observing a task's execution closure is a report. It decides the closure
// from the same records and reaches no barrier of any kind: the locks it
// opens already exist, and reopening one issues none.
func TestClosureObservationIssuesNoVerificationBarrier(t *testing.T) {
	store, td := memoTask(t, lifetimeclosure.LifetimeClosureRegisteredNative)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	wait, err := td.ReadLifetimeWorkerWaitContext(t.Context())
	testassert.Must(t, err)
	data, err := controlrecord.MarshalCanonical(wait)
	testassert.Must(t, err)
	reference := taskdigest.ComputeSHA256(data)

	observers := map[string]struct {
		store   *Store
		observe func() (executionclosure.ConnectorExecutionClosureObservation, error)
	}{
		"read-only store": {reader.store, func() (executionclosure.ConnectorExecutionClosureObservation, error) {
			return reader.ReadConnectorExecutionClosureContext(t.Context(), td.TaskID)
		}},
		"store": {store, func() (executionclosure.ConnectorExecutionClosureObservation, error) {
			return store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
		}},
	}
	for name, observer := range observers {
		t.Run(name, func(t *testing.T) {
			probe := prooffixture.FailAll()
			observer.store.SetFaultInjector(probe)
			observed, observeErr := observer.observe()
			observer.store.SetFaultInjector(nil)
			if observeErr != nil || observed.Proof == nil || observed.Proof.Kind != executionclosure.ConnectorClosureRegisteredNative || observed.Proof.ReferenceSHA256 != reference {
				t.Fatalf("closure observation = %+v, %v; want the canonical closure", observed, observeErr)
			}
			if len(probe.Events()) != 0 {
				t.Fatalf("a closure report reached a barrier: %v", probe.Events())
			}
			requireMemoAbsent(t, td)
		})
	}
}
