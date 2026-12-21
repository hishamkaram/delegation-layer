package stagedreplay

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspaceretry"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspacebinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	workspaceforget "github.com/hishamkaram/delegation-layer/internal/workspaces/forget"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	workspacesettlement "github.com/hishamkaram/delegation-layer/internal/workspaces/release/settlement"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func CleanupResumesExistingStagedHelper(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	for _, kind := range []string{workspace.OperationRemove, workspace.OperationForget} {
		t.Run(kind, func(t *testing.T) { verifyWorkspaceCleanupSubmissionRecovery(t, bind, kind) })
	}
}

func verifyWorkspaceCleanupSubmissionRecovery(t *testing.T, bind workspacecase.Bind, kind string) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	supervisor, _ := terminalfixture.NewSupervisor(t, fixture.Store)
	var adds, enqueues atomic.Int32
	options := pueue.Options{Environment: os.Environ(), Observer: workspaceretry.Observer(&adds, &enqueues)}
	statusPath := filepath.Join(filepath.Dir(supervisor.Binding().ConfigPath), "terminal-event-status.json")
	request := workspaceretry.Request(t, fixture, kind)
	request.Supervisor = supervisor.Binding()
	operation := recoveryfixture.OpenSelectionOperation(t, fixture, request)
	if kind == workspace.OperationForget {
		intent, err := fixture.Resource.ForgetIntent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = fixture.Resource.AssociateOperation(t.Context(), workspacebinding.ForgetPurpose(intent), request); err != nil {
			t.Fatal(err)
		}
	}
	prepareWorkspaceStagedRecovery(t, operation)
	for _, stashed := range []bool{true, false} {
		writeWorkspaceRecoveryQueue(t, statusPath, operation, stashed)
		err := observeWorkspaceCleanupRecovery(t, bind, fixture, kind, workspacecase.Inputs{InitialSupervisorExecutable: supervisor.Binding().ClientExecutable, SupervisorOptions: options})
		if !workspacepending.PendingError(err) {
			t.Fatalf("existing helper recovery failed: %v", err)
		}
	}
	if adds.Load() != 0 || enqueues.Load() != 1 {
		t.Fatalf("recovery added %d new jobs and enqueued %d times", adds.Load(), enqueues.Load())
	}
	ids, err := fixture.Resource.OperationIDs(t.Context())
	if err != nil || len(ids) != 1 || ids[0] != request.OperationID || operation.Request().Deadline != request.Deadline {
		t.Fatalf("recovery replaced the authorized helper: ids=%v error=%v", ids, err)
	}
}

func prepareWorkspaceStagedRecovery(t *testing.T, operation *workspaceoperation.Operation) {
	t.Helper()
	permit, err := operation.SubmissionPermit(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
}

func writeWorkspaceRecoveryQueue(t *testing.T, path string, operation *workspaceoperation.Operation, stashed bool) {
	t.Helper()
	request := operation.Request()
	if stashed {
		runnerqueue.Stashed(t, path, request.RootID, request.OperationID, 7)
	} else {
		runnerqueue.Running(t, path, request.RootID, request.OperationID, 7)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	identity := queueprotocol.InspectionIdentity{RootID: request.RootID, TaskID: request.OperationID, QueueGroup: "default"}
	ordinaryLabel := "delegate:" + request.RootID + ":" + request.OperationID
	status := strings.ReplaceAll(string(data), ordinaryLabel, identity.Label())
	status = strings.Replace(status, `"groups":{}`, `"groups":{"default":{"status":"Running","parallel_tasks":0}}`, 1)
	testfile.Write(t, path, []byte(status))
}

func observeWorkspaceCleanupRecovery(t *testing.T, bind workspacecase.Bind, fixture *recoveryfixture.RecoveryFixture, kind string, deps workspacecase.Inputs) error {
	t.Helper()
	if kind == workspace.OperationRemove {
		return workspacesettlement.ReconcileRemoval(t.Context(), fixture.Store, fixture.Resource, bind(deps), false)
	}
	_, handled, err := workspaceforget.ReconcileForgetOperation(t.Context(), fixture.Store, fixture.Resource, bind(deps), false, 0)
	if !handled {
		return errors.New("forget recovery ignored its existing intent")
	}
	return err
}
