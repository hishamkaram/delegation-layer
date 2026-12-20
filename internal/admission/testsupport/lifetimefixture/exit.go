package lifetimefixture

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func RecordManagedInspectionLifetimeExit(t *testing.T, operation *inspectionop.Operation, result lifetimerecord.LifetimeWorkerWaitResult, observedAt time.Time) {
	RecordManagedInspectionLifetimeExitWithCause(t, operation, result, observedAt, lifetimerecord.LifetimeTerminationCompleted)
}

func RecordManagedInspectionLifetimeExitWithCause(t *testing.T, operation *inspectionop.Operation, result lifetimerecord.LifetimeWorkerWaitResult, observedAt time.Time, cause string) {
	t.Helper()
	deadline := operation.Deadline()
	_, err := operation.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "pg:test-managed-inspection",
		BootID:    "test-boot",
		Deadline:  deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = operation.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "pg:test-managed-inspection",
		BootID:    "test-boot",
		Deadline:  deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := operation.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{
		PID: 303, ProcessStart: "worker-start", BootID: "test-boot",
	})
	if err != nil {
		t.Fatal(err)
	}
	workerBytes, err := controlrecord.MarshalCanonical(worker)
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 0
	if result != lifetimerecord.LifetimeWorkerWaitSuccess {
		exitCode = 1
	}
	_, err = operation.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: taskdigest.ComputeSHA256(workerBytes),
		ChildPID:     worker.PID,
		Result:       result,
		ExitCode:     &exitCode,
		ObservedAt:   observedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = operation.RecordLifetimeTermination(cause); err != nil {
		t.Fatal(err)
	}
}

func RecordManagedInspectionNotStarted(t *testing.T, operation *inspectionop.Operation, cause string, observedAt time.Time) {
	t.Helper()
	deadline := operation.Deadline()
	_, err := operation.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "pg:test-managed-inspection-not-started",
		BootID:    "test-boot",
		Deadline:  deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = operation.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "pg:test-managed-inspection-not-started",
		BootID:    "test-boot",
		Deadline:  deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = operation.RecordLifetimeTermination(cause); err != nil {
		t.Fatal(err)
	}
	if _, err = operation.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		Result: lifetimerecord.LifetimeWorkerWaitNotStarted, ObservedAt: observedAt,
	}); err != nil {
		t.Fatal(err)
	}
}

func RecordManagedExactInspectionUnqualifiedExit(t *testing.T, operation *inspectionop.Operation, result lifetimerecord.LifetimeWorkerWaitResult, cause string, observedAt time.Time) {
	t.Helper()
	deadline := operation.Deadline()
	_, err := operation.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeCgroupV2,
		Assurance: lifetimerecord.LifetimeAssuranceExact,
		ScopePlan: "cgroup:test-managed-inspection-unqualified",
		BootID:    "test-boot",
		Deadline:  deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = operation.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeCgroupV2,
		Assurance: lifetimerecord.LifetimeAssuranceExact,
		ScopeID:   "cgroup:test-managed-inspection-unqualified",
		BootID:    "test-boot",
		Deadline:  deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 1
	if result == lifetimerecord.LifetimeWorkerWaitSuccess {
		exitCode = 0
	}
	if _, err = operation.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		ChildPID: 303, Result: result, ExitCode: &exitCode, ObservedAt: observedAt,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = operation.RecordLifetimeTermination(cause); err != nil {
		t.Fatal(err)
	}
}
