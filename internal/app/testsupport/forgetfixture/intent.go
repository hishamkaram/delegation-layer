package forgetfixture

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/workspacepublication"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspacebinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"

	"github.com/hishamkaram/delegation-layer/internal/task"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// Fixture is a removed workspace with a committed forget
// intent, whose failed forget operations are read through the real
// workspace status command.
type Fixture struct {
	*recoveryfixture.RecoveryFixture
	intent forgetcontract.ForgetIntent
}

// New commits a forget intent whose inventory lists
// artifacts.
func New(t *testing.T, artifacts []forgetcontract.ForgetArtifact) *Fixture {
	t.Helper()
	fixture := &Fixture{RecoveryFixture: recoveryfixture.NewRecoveryFixture(t)}
	releaseID := strings.Repeat("e", 32)
	if err := fixture.Resource.RecordRelease(t.Context(), releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: releaseID}); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Resource.RecordRemoved(t.Context(), releaseID); err != nil {
		t.Fatal(err)
	}
	fixture.intent = forgetcontract.ForgetIntent{
		SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: strings.Repeat("f", 32),
		Artifacts: artifacts, BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
	}
	if err := fixture.Resource.RecordForgetIntent(t.Context(), fixture.intent); err != nil {
		t.Fatal(err)
	}
	return fixture
}

// Open opens the intent's first forget operation as the forget command
// associates it; the operation closes when the test ends.
func (f *Fixture) Open(t *testing.T, operationID string) *workspaceoperation.Operation {
	t.Helper()
	subject, err := workspacebinding.ForgetSubject(f.intent)
	if err != nil {
		t.Fatal(err)
	}
	request := recoveryfixture.RecoveryOperationRequest(t, f.RecoveryFixture, operationID, workspace.OperationForget, subject)
	request.Deadline = f.intent.Deadline
	operation, err := workspaceoperation.OpenOperation(t.Context(), f.Store, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = f.Resource.RecordOperation(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if _, err = f.Resource.AssociateOperation(t.Context(), workspacebinding.ForgetPurpose(f.intent), request); err != nil {
		t.Fatal(err)
	}
	return operation
}

// RecordFailure records cause as the forget worker records its failure, then
// closes the operation's native lifetime.
func (f *Fixture) RecordFailure(t *testing.T, operationID string, cause error) {
	t.Helper()
	operation := f.Open(t, operationID)
	if err := workspacepublication.Failure(t.Context(), f.Store, operation, cause); !errors.Is(err, cause) {
		t.Fatalf("worker failure record lost its cause: %v", err)
	}
	operationlife.SeedRealOperationClosure(t, f.Store, operation, workspaceclosure.OperationClosed)
}
