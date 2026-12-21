package workspacepublication_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/workspacepublication"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspacecapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	workspaceresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	workspacesupervisor "github.com/hishamkaram/delegation-layer/internal/workspaces/supervisor"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func TestWorkspaceFailureDiagnosticSurvivesClosureAndReopen(t *testing.T) {
	store, operation := operationfixture.NewOperation(t)
	cause := errors.New("git worktree add: exit status 128: distinctive native diagnostic")
	if err := workspacepublication.Failure(t.Context(), store, operation, cause); !errors.Is(err, cause) {
		t.Fatalf("failure lost its original cause: %v", err)
	}
	operationlife.SeedRealOperationClosure(t, store, operation, workspaceclosure.OperationClosed)
	if err := workspacesupervisor.ReconcileEndedWorkspaceOperation(t.Context(), operation, queuestatus.Job{}); err != nil {
		t.Fatalf("closed helper was not eligible for queue cleanup: %v", err)
	}
	reopened, err := workspaceoperation.LoadOperation(t.Context(), store, operation.Request().OperationID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := reopened.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	result, proof, resultErr := workspaceresult.AcceptedOperation(t.Context(), store, reopened)
	var failure *workspaceresult.OperationError
	if !errors.As(resultErr, &failure) || result.Status != "failed" || len(result.Artifacts) != 1 || proof.WorkerWaitSHA256() == "" {
		t.Fatalf("reopened failure lost its qualified evidence: %+v %+v %v", result, proof, resultErr)
	}
	artifact := result.Artifacts[0]
	if artifact.Name != workspace.FailureDiagnosticName || artifact.Truncated {
		t.Fatalf("failure artifact changed: %+v", artifact)
	}
	content, err := os.ReadFile(filepath.Join(workspaceoperation.ScratchPath(store.Root, operation.Request().OperationID), artifact.Name))
	if err != nil || string(content) != cause.Error()+"\n" {
		t.Fatalf("durable diagnostic=%q error=%v", content, err)
	}
}

func TestUnavailableCaptureDoesNotClaimFailureDiagnosticAsGitContent(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: strings.Repeat("c", 32), SHA256: taskdigest.ComputeSHA256([]byte("task"))}
	operation := recoveryfixture.OpenRecoveryOperation(t, fixture, strings.Repeat("d", 32), workspace.OperationCapture, subject)
	defer func() {
		if err := operation.Close(); err != nil {
			t.Error(err)
		}
	}()
	cause := errors.New("capture command failed with a durable diagnostic")
	if err := workspacepublication.Failure(t.Context(), fixture.Store, operation, cause); !errors.Is(err, cause) {
		t.Fatal(err)
	}
	proof := operationlife.SeedRealOperationClosure(t, fixture.Store, operation, workspaceclosure.OperationClosed)
	result, _, resultErr := workspaceresult.AcceptedOperation(t.Context(), fixture.Store, operation)
	if len(result.Artifacts) != 1 || resultErr == nil {
		t.Fatalf("failed capture lacks its independent diagnostic: %+v %v", result, resultErr)
	}
	receipt, err := workspacecapture.BuildCaptureReceipt(t.Context(), fixture.Resource, operation.Request(), result, proof, resultErr)
	if err != nil || receipt.Status != "unavailable" || len(receipt.Artifacts) != 0 {
		t.Fatalf("failure bytes became captured Git content: %+v %v", receipt, err)
	}
	if err = fixture.Resource.RecordCaptureReceipt(t.Context(), receipt); err != nil {
		t.Fatalf("unavailable receipt was not a valid durable verdict: %v", err)
	}
}
