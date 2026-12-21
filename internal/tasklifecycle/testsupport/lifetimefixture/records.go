package lifetimefixture

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func RecordRecoverableLifetime(t *testing.T, td *taskdir.TaskDir, bootID string) {
	t.Helper()
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	deadline := time.Now().Add(time.Minute)
	_, err = td.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "pg:" + strings.Repeat("a", 32),
		BootID:    bootID,
		Deadline:  deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "pg:" + strings.Repeat("a", 32),
		BootID:    bootID,
		Deadline:  deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{
		PID:          1 << 30,
		ProcessStart: "test-worker-start",
		BootID:       bootID,
	})
	if err != nil {
		t.Fatal(err)
	}
}

const ClosureOrderBoot = "closure-order-test-boot"

// CloseRunnerLifetime records the guardian's normal completion closure for
// the open lifetime RecordRecoverableLifetime registered before the start.
func CloseRunnerLifetime(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	worker, err := td.ReadLifetimeWorkerContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(worker)
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 0
	if _, err = td.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{WorkerSHA256: taskdigest.ComputeSHA256(data), ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: &exitCode}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationCompleted); err != nil {
		t.Fatal(err)
	}
}
