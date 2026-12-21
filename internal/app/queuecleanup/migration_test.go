package queuecleanup_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionlifetimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/migrationlease"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func TestPrivateSuccessfulCleanupRejectsUnsafeInspectionObservation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		running bool
	}{
		{name: "saved failure conflicts with observed success"},
		{name: "running row cannot establish worker exit", running: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertUnsafeInspectionCleanupRejected(t, tc.running)
		})
	}
}

func TestPrivateMigrationRejectsDuplicateInspectionLabelsBeforeObservation(t *testing.T) {
	for _, tc := range []struct {
		name          string
		matchingFirst bool
	}{
		{name: "matching receipt first", matchingFirst: true},
		{name: "duplicate first"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertDuplicateInspectionMigrationRejected(t, tc.matchingFirst)
		})
	}
}

func TestFailedManagedInspectionWithoutCompletionAuthorizesCleanupAndMigration(t *testing.T) {
	for _, migrate := range []bool{false, true} {
		name := "cleanup"
		if migrate {
			name = "migration"
		}
		t.Run(name, func(t *testing.T) {
			assertFailedManagedInspectionWithoutCompletionAuthorized(t, migrate)
		})
	}
}

func assertFailedManagedInspectionWithoutCompletionAuthorized(t *testing.T, migrate bool) {
	t.Helper()
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(
		t, inspectioncontract.ResultUnavailable, false, false, metarecord.RunnerOwnershipManaged,
	)
	completeInspectionMaintenanceFixture(t, store, operation, migrate)
	operationDirectory := filepath.Join(store.Root, "inspections", operation.Request().TaskID)
	for _, record := range []string{"completion.json", "result.json"} {
		if err := os.Remove(filepath.Join(operationDirectory, record)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := operation.ReadCompletedContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture retained local completion: %v", err)
	}

	binding := operation.Request().Binding.Supervisor
	if err := queuecleanup.PrepareTerminal(t.Context(), store.Root, binding, []queuestatus.Job{job}); err != nil {
		t.Fatal(err)
	}
	if migrate {
		if err := migrationqueue.Authorize(t.Context(), store.Root, binding, []queuestatus.Job{job}); err != nil {
			t.Fatalf("proven failed inspection blocked migration: %v", err)
		}
	} else {
		plan, err := queuecleanup.AuthorizeSuccessful(t.Context(), store.Root, binding, []queuestatus.Job{job})
		if err != nil || len(plan.RemoveIDs) != 1 || plan.RemoveIDs[0] != job.ID || plan.Settling {
			t.Fatalf("proven failed inspection cleanup plan=%+v err=%v", plan, err)
		}
	}
	result, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if err != nil || succeeded || result != nil {
		t.Fatalf("failed inspection result=%+v succeeded=%t err=%v", result, succeeded, err)
	}
}

func TestManagedInspectionCleanupUsesGuardianEvidenceOverQueueResult(t *testing.T) {
	for _, migrate := range []bool{false, true} {
		name := "cleanup"
		if migrate {
			name = "migration"
		}
		t.Run(name, func(t *testing.T) {
			store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(
				t, inspectioncontract.ResultEligible, false, false, metarecord.RunnerOwnershipManaged,
			)
			completeInspectionMaintenanceFixture(t, store, operation, migrate)
			binding := operation.Request().Binding.Supervisor
			if migrate {
				if err := migrationqueue.Authorize(t.Context(), store.Root, binding, []queuestatus.Job{job}); err != nil {
					t.Fatalf("guardian queue failure blocked child-proven migration: %v", err)
				}
			} else {
				plan, err := queuecleanup.AuthorizeSuccessful(t.Context(), store.Root, binding, []queuestatus.Job{job})
				if err != nil || len(plan.RemoveIDs) != 1 || plan.RemoveIDs[0] != job.ID || plan.Settling {
					t.Fatalf("guardian queue failure cleanup plan=%+v err=%v", plan, err)
				}
			}
			result, succeeded, err := operation.ReadWorkerResultContext(t.Context())
			if err != nil || !succeeded || result == nil || result.Reason != inspectioncontract.ResultEligible {
				t.Fatalf("guardian result=%+v succeeded=%t err=%v", result, succeeded, err)
			}
		})
	}
}

func assertUnsafeInspectionCleanupRejected(t *testing.T, running bool) {
	t.Helper()
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, true)
	if running {
		job.State = queueprotocol.StateRunning
		job.Succeeded = false
	} else if recordErr := operation.RecordWorkerExitContext(t.Context(), job.ID, false); recordErr != nil {
		t.Fatalf("seed independently observed worker failure: %v", recordErr)
	}
	plan, cleanupErr := queuecleanup.AuthorizeSuccessful(t.Context(), store.Root, operation.Request().Binding.Supervisor, []queuestatus.Job{job})
	if cleanupErr != nil || len(plan.RemoveIDs) != 0 || plan.Settling {
		t.Fatalf("unsafe inspection row was authorized for cleanup: plan=%+v err=%v", plan, cleanupErr)
	}
	result, succeeded, resultErr := operation.ReadWorkerResultContext(t.Context())
	if running {
		if !errors.Is(resultErr, os.ErrNotExist) {
			t.Fatalf("running row published worker-exit authority: result=%+v succeeded=%t err=%v", result, succeeded, resultErr)
		}
		return
	}
	if resultErr != nil || result.Reason != inspectioncontract.ResultEligible || succeeded {
		t.Fatalf("conflicting queue success replaced saved worker failure: result=%+v succeeded=%t err=%v", result, succeeded, resultErr)
	}
	admissioncleanupfixture.AssertCleanupInspectionTestProof(t, operation, false)
}

func assertDuplicateInspectionMigrationRejected(t *testing.T, matchingFirst bool) {
	t.Helper()
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, true)
	binding := operation.Request().Binding.Supervisor
	group, groupErr := inspectiongroup.OpenGroupContext(t.Context(), store, binding)
	if groupErr != nil {
		t.Fatal(groupErr)
	}
	if closeErr := group.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	duplicate := job
	duplicate.ID = 8
	jobs := []queuestatus.Job{job, duplicate}
	if !matchingFirst {
		jobs[0], jobs[1] = jobs[1], jobs[0]
	}
	migrationErr := migrationqueue.Authorize(t.Context(), store.Root, binding, jobs)
	if !errors.Is(migrationErr, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("migration accepted duplicate inspection labels: err=%v", migrationErr)
	}
	result, succeeded, resultErr := operation.ReadWorkerResultContext(t.Context())
	if !errors.Is(resultErr, os.ErrNotExist) {
		t.Fatalf("ambiguous migration published worker observation before rejecting the queue: result=%+v succeeded=%t err=%v", result, succeeded, resultErr)
	}
}

func completeInspectionMaintenanceFixture(t *testing.T, store *taskdir.Store, operation *inspectionop.Operation, migrate bool) {
	t.Helper()
	if migrate {
		completePrivateMigrationInspectionData(t, operation)
		migrationlease.Initialize(t, store.Root)
		return
	}
	pollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
}

// completePrivateMigrationInspectionData retains the auxiliary owner inode and
// qualified completed journal DATA required by root-wide maintenance. It makes
// no native process or scope observation and preserves legacy worker bindings.
func completePrivateMigrationInspectionData(t *testing.T, operation *inspectionop.Operation) {
	t.Helper()
	owner, err := ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	result, _, err := operation.ReadCompletedContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	waitResult := lifetimerecord.LifetimeWorkerWaitSuccess
	if result.Reason != inspectioncontract.ResultEligible {
		waitResult = lifetimerecord.LifetimeWorkerWaitExitError
	}
	admissionlifetimefixture.RecordManagedInspectionLifetimeExitWithCause(t, operation, waitResult, time.Time{}, lifetimerecord.LifetimeTerminationCompleted)
	if _, err = guardianclosure.ReadAuxiliaryClosureProof(t.Context(), operation); err != nil {
		t.Fatalf("migration fixture lifetime DATA is not closed: %v", err)
	}
}

func TestPrivateDefaultQueueInspectionCleanupAndMigrationNeedNoLegacyGroup(t *testing.T) {
	for _, migrate := range []bool{false, true} {
		name := "cleanup"
		if migrate {
			name = "migration"
		}
		t.Run(name, func(t *testing.T) {
			assertDefaultQueueCleanupAndMigration(t, migrate)
		})
	}
}

func TestPrivateCleanupReportsGuardianTerminalRunningRowAsSettling(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	supervisor, _, _ := terminalfixture.NewCleanupSupervisor(t, store)
	operation, job := admissioncleanupfixture.NewTerminalInspectionCleanupOperation(t, store, supervisor, inspectioncontract.ResultEligible, true)
	pollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	if err := operation.RecordWorkerSuccessContext(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	job.State = queueprotocol.StateRunning
	job.Succeeded = false

	plan, err := queuecleanup.AuthorizeSuccessful(t.Context(), store.Root, operation.Request().Binding.Supervisor, []queuestatus.Job{job})
	if err != nil || len(plan.RemoveIDs) != 0 || !plan.Settling {
		t.Fatalf("guardian-terminal running row cleanup plan=%+v err=%v", plan, err)
	}
}

func assertDefaultQueueCleanupAndMigration(t *testing.T, migrate bool) {
	t.Helper()
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(t, inspectioncontract.ResultEligible, true, true, "")
	completeInspectionMaintenanceFixture(t, store, operation, migrate)
	if job.Group != "default" {
		t.Fatalf("fixture used group %q", job.Group)
	}
	if _, _, err := inspectiongroup.ReadGroupHead(t.Context(), store); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture unexpectedly has a legacy group journal: %v", err)
	}
	binding := operation.Request().Binding.Supervisor
	if err := queuecleanup.PrepareTerminal(t.Context(), store.Root, binding, []queuestatus.Job{job}); err != nil {
		t.Fatal(err)
	}
	if migrate {
		if err := migrationqueue.Authorize(t.Context(), store.Root, binding, []queuestatus.Job{job}); err != nil {
			t.Fatalf("default-only inspection blocked migration: %v", err)
		}
	} else {
		plan, err := queuecleanup.AuthorizeSuccessful(t.Context(), store.Root, binding, []queuestatus.Job{job})
		if err != nil || len(plan.RemoveIDs) != 1 || plan.RemoveIDs[0] != job.ID || plan.Settling {
			t.Fatalf("default inspection was not selected: plan=%+v err=%v", plan, err)
		}
	}
	admissioncleanupfixture.AssertCleanupInspectionTestProof(t, operation, true)
	facts, _, err := inspectionrun.RunInspection(operation, nil, operation.Request().Binding.WorkerExecutable, store.Root, stagefixture.DiscardStageCleanup)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("admission lost removed default worker evidence: facts=%s err=%v", facts, err)
	}
}
