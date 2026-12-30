package lifetimefixture

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// saveContext carries its own limit into every write. Without one, each write
// falls back to a short limit that a slow disk can exceed.
func saveContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(t.Context(), hanglimit.Duration)
}

func RecordRecoverableLifetime(t *testing.T, td *taskdir.TaskDir, bootID string) {
	t.Helper()
	ctx, cancel := saveContext(t)
	defer cancel()
	owner, err := ownerlease.Acquire(ctx, t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	deadline := time.Now().Add(time.Minute)
	_, err = td.RecordLifetimeIntentContext(ctx, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "pg:" + strings.Repeat("a", 32),
		BootID:    bootID,
		Deadline:  deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeRegistrationContext(ctx, lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "pg:" + strings.Repeat("a", 32),
		BootID:    bootID,
		Deadline:  deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeWorkerContext(ctx, lifetimefacts.LifetimeWorkerFacts{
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
	CloseRunnerLifetimeAs(t, td, lifetimerecord.LifetimeTerminationCompleted)
}

// CloseRunnerLifetimeAs records the closure with the cause that ended the run.
func CloseRunnerLifetimeAs(t *testing.T, td *taskdir.TaskDir, cause string) {
	t.Helper()
	ctx, cancel := saveContext(t)
	defer cancel()
	owner, err := ownerlease.Acquire(ctx, t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	worker, err := td.ReadLifetimeWorkerContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(worker)
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 0
	if _, err = td.RecordLifetimeWorkerWaitContext(ctx, lifetimefacts.LifetimeWorkerWaitFacts{WorkerSHA256: taskdigest.ComputeSHA256(data), ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: &exitCode}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeTerminationContext(ctx, cause); err != nil {
		t.Fatal(err)
	}
}
