package terminationready_test

import (
	"testing"
	"time"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func TestStopTerminationReadyBlocksIntentWithoutRegistration(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	deadline := time.Now().Add(time.Minute).UTC()
	lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "process-group-plan-pending",
		BootID:    "boot-token",
		Deadline:  deadline,
	})

	ready, err := td.StopTerminationReady()
	testassert.Must(t, err)
	if ready {
		t.Fatal("intent-only lifetime was treated as historical termination")
	}
}

func TestStopTerminationReadyAcceptsDurableNotStartedDisposition(t *testing.T) {
	workerStore := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, workerStore.RootID, workerStore.CreateTask)
	worker, workerDigest := lifetimefixture.AwaitingWait(t, td, lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative, false)
	if worker != nil || workerDigest != "" {
		t.Fatal("not-started fixture unexpectedly persisted a worker")
	}
	_, err := td.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationRecovery)
	testassert.Must(t, err)
	ready, err := td.StopTerminationReady()
	testassert.Must(t, err)
	if ready {
		t.Fatal("termination became ready before worker completion disposition")
	}
	_, err = td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{Result: lifetimerecord.LifetimeWorkerWaitNotStarted})
	testassert.Must(t, err)
	ready, err = td.StopTerminationReady()
	testassert.Must(t, err)
	if !ready {
		t.Fatal("termination stayed pending after durable not-started disposition")
	}
}
