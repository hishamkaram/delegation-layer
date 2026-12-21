package dispatchfailure_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/deferral"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"

	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
	generationfixture "github.com/hishamkaram/delegation-layer/internal/app/migrationtarget/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestPreparedSubmissionGateRetainsBindingFailureContract(t *testing.T) {
	root, binding := preparedSubmissionGateFixture(t)
	var refusal error
	if err := pueue.WithBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		_, refusal = submission.SubmissionGate(root)(ctx, binding)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(refusal, queueprotocol.ErrBinding) || errors.Is(refusal, queueprotocol.ErrPrivateSupervisorMigrationRequired) || !deferral.TaskMaintenanceCompletionRefused(refusal) {
		t.Fatalf("submission refusal changed its binding-only contract: %v", refusal)
	}
	if refusal.Error() != queueprotocol.ErrBinding.Error() || exitcode.Classify(refusal, 2) != 1 {
		t.Errorf("submission refusal changed its message or exit code: %v", refusal)
	}
	failure := dispatchfailure.Classify(failure.WithStage("enqueue-task", refusal), "created")
	if failure.Code != "task_operation_failed" || failure.Stage != "enqueue-task" {
		t.Errorf("submission refusal changed existing task recovery guidance: %+v", failure)
	}
}

// The gate consumes prepared journal DATA; no queue command, migration Start
// or provider work is needed to establish its refusal and public error contract.
func preparedSubmissionGateFixture(t *testing.T) (string, supervisorref.SupervisorRef) {
	t.Helper()
	store := inspectionfixture.NewInspectionStore(t)
	binding := generationfixture.Binding(store.Root, "published", true)
	generationrecord.WritePrivate(t, store, binding)
	successor := generationfixture.Binding(store.Root, "successor", true)
	record := generationrecord.MigrationRecord{
		SchemaVersion: task.SchemaVersion,
		Legacy:        generationrecord.IdentityFor(binding),
		Successor:     generationrecord.IdentityFor(successor),
	}
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = pueue.WithBootstrapLockContext(t.Context(), store.Root, func(context.Context) error {
		return os.WriteFile(filepath.Join(store.Root, ".supervisor", "migration.json"), data, 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	if pending, readErr := generationhistory.Pending(store.Root); readErr != nil || !pending {
		t.Fatalf("prepared journal was not readable canonical evidence: pending=%t error=%v", pending, readErr)
	}
	if complete, readErr := generationhistory.Complete(store.Root, binding); readErr != nil || complete {
		t.Fatalf("prepared generation became submission-ready: complete=%t error=%v", complete, readErr)
	}
	return store.Root, binding
}
