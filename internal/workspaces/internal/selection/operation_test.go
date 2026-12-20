package selection

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func TestWorkspaceActionSelectionFollowsUnfinishedHelperRatherThanDeadline(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: strings.Repeat("a", 32), SHA256: taskdigest.ComputeSHA256([]byte("release"))}
	old := recoveryfixture.OpenRecoveryOperation(t, fixture, strings.Repeat("b", 32), workspace.OperationRemove, subject)
	t.Cleanup(func() {
		if err := old.Close(); err != nil {
			t.Error(err)
		}
	})
	operationlife.SeedRealOperationClosure(t, fixture.Store, old, wsclosure.OperationClosed)
	if err := old.RecordResult(t.Context(), workspace.OperationResult{SchemaVersion: task.SchemaVersion, OperationID: old.Request().OperationID, RequestSHA256: old.Digest(), Status: "failed", ReasonCode: "fixture_failed"}); err != nil {
		t.Fatal(err)
	}
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, strings.Repeat("c", 32), workspace.OperationRemove, subject)
	request.Deadline = time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)
	current := recoveryfixture.OpenSelectionOperation(t, fixture, request)
	selected, err := Latest(t.Context(), fixture.Store, fixture.Resource, workspace.OperationRemove, subject)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := selected.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if selected.Request().OperationID != current.Request().OperationID {
		t.Fatalf("closed longer-budget attempt hid the unfinished retry: selected=%s current=%s", selected.Request().OperationID, current.Request().OperationID)
	}
}

func TestWorkspaceActionSelectionRejectsMultipleUnfinishedHelpers(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: strings.Repeat("a", 32), SHA256: taskdigest.ComputeSHA256([]byte("release"))}
	for _, id := range []string{strings.Repeat("b", 32), strings.Repeat("c", 32)} {
		recoveryfixture.OpenSelectionOperation(t, fixture, recoveryfixture.RecoveryOperationRequest(t, fixture, id, workspace.OperationRemove, subject))
	}
	selected, err := Latest(t.Context(), fixture.Store, fixture.Resource, workspace.OperationRemove, subject)
	if selected != nil || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting active helpers were silently selected: operation=%v error=%v", selected, err)
	}
}
