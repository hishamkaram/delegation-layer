package supervisormigration_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	supervisorgen "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"

	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	generationfixture "github.com/hishamkaram/delegation-layer/internal/app/migrationtarget/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestResolvePrivateSupervisorGenerationRejectsExternalHeadWithoutPublishedBinding(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	saved := generationfixture.Binding(store.Root, "saved", true)
	external := generationfixture.Binding(t.TempDir(), "external", false)
	generationrecord.WriteGroup(t, store, external)

	err := resolveSupervisorGenerationTestWithLock(t, store, saved)
	assertExternalSupervisorGenerationError(t, err)
}

func TestResolvePrivateSupervisorGenerationRejectsExternalHeadWithPublishedBinding(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	current := generationfixture.Binding(store.Root, "current", true)
	generationrecord.WritePrivate(t, store, current)
	external := generationfixture.Binding(t.TempDir(), "external", false)
	generationrecord.WriteGroup(t, store, external)

	err := resolveSupervisorGenerationTestWithLock(t, store, current)
	assertExternalSupervisorGenerationError(t, err)
}

func TestResolvePrivateSupervisorGenerationPreservesCompletedPrivateGroupChain(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	legacy := generationfixture.Binding(store.Root, "legacy", true)
	successor := generationfixture.Binding(store.Root, "successor", true)
	generationrecord.WritePrivate(t, store, successor)
	generationrecord.WriteHistory(t, store, legacy, successor)
	generationrecord.WriteGroup(t, store, legacy)

	resolution, err := generationrecord.Resolve(t, store, legacy)
	if err != nil {
		t.Fatalf("completed private group chain failed: %v", err)
	}
	if !resolution.PrivateAuthority || resolution.Active != successor || !resolution.GroupPresent || !resolution.GroupCleanupDue {
		t.Fatalf("completed private group chain was not preserved: %+v", resolution)
	}
}

func assertExternalSupervisorGenerationError(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("external inspection head error=%v, want ErrGroupMigrationRequired", err)
	}
	if !errors.Is(err, supervisorgen.ErrExternalInspectionHandoffRequired) {
		t.Fatalf("external inspection head error=%v, want errExternalInspectionHandoffRequired", err)
	}
	failure := dispatchfailure.Classify(failure.WithStage("start-supervisor", err), "not_created")
	if failure.Code != "supervisor_upgrade_required" || failure.Stage != "start-supervisor" || failure.NextAction != "run_supervisor_migrate" {
		t.Fatalf("external inspection error was not actionable: %+v", failure)
	}
	if failure.RecoveryCommand != "delegate supervisor migrate --root <same-state-root> --json" {
		t.Fatalf("external inspection error omitted managed recovery command: %+v", failure)
	}
	if failureview.Message(failure.Code) == failureview.GenericMessage {
		t.Fatalf("external inspection failure has no user-facing message: %+v", failure)
	}
}

func resolveSupervisorGenerationTestWithLock(t *testing.T, store *taskdir.Store, saved supervisorref.SupervisorRef) error {
	t.Helper()
	_, err := generationrecord.Resolve(t, store, saved)
	return err
}
