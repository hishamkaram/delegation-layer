package historicallifetime

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

// Record builds synthetic completed journal
// DATA before the fixture outcome fences new lifetime intent. It proves record
// composition only: no worker, native scope or OS absence is observed or claimed.
func Record(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	plan, err := lifetimeplan.NewPlan(lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, "pg:"+td.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := lifetime.NewRef(plan.Kind(), plan.Assurance(), plan.Identifier())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	const (
		fixturePID   = 1 << 30
		fixtureBoot  = "synthetic-historical-callback-boot"
		fixtureStart = "synthetic-historical-callback-worker"
	)
	deadline := time.Now().UTC().Add(time.Minute)
	if _, err = td.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: string(plan.Kind()), Assurance: string(plan.Assurance()), ScopePlan: plan.Identifier(), BootID: fixtureBoot, Deadline: deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: string(ref.Kind()), Assurance: string(ref.Assurance()), ScopeID: ref.Identifier(), BootID: fixtureBoot, Deadline: deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{
		PID: fixturePID, ProcessStart: fixtureStart, BootID: fixtureBoot,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationCompleted); err != nil {
		t.Fatal(err)
	}
	workerDigest, err := td.LifetimeWorkerDigestContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 0
	if _, err = td.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest, ChildPID: fixturePID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: &exitCode,
	}); err != nil {
		t.Fatal(err)
	}
}
