package waitlifetime

import (
	"testing"
	"time"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func Close(t *testing.T, td *taskdir.TaskDir, cause string) {
	t.Helper()
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().UTC().Add(time.Hour)
	_, err = td.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "wait-plan", BootID: "wait-boot", Deadline: deadline})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "wait-scope", BootID: "wait-boot", Deadline: deadline})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 1234, ProcessStart: "wait-start", BootID: "wait-boot"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeTerminationContext(t.Context(), cause)
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceExactWorker, "wait-boot")
	if err != nil {
		t.Fatal(err)
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
}
