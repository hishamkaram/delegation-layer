package result_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspaceresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
)

func TestSeededValidateWorkspaceArtifactUsesForgetIntentForExactMissingBytes(t *testing.T) {
	store, _, operationID, artifact := newWorkspaceArtifactFixture(t)
	artifactPath := writeWorkspaceArtifactTestFile(t, store, operationID, artifact.Name, []byte("captured bytes"))
	if err := workspaceresult.ValidateArtifact(t.Context(), store, operationID, artifact); err != nil {
		t.Fatalf("present artifact validation failed: %v", err)
	}
	if err := os.Remove(artifactPath); err != nil {
		t.Fatal(err)
	}
	if err := workspaceresult.ValidateArtifact(t.Context(), store, operationID, artifact); err != nil {
		t.Fatalf("exact intentional absence was not accepted: %v", err)
	}
	unlisted := artifact
	unlisted.Name = "stderr"
	if err := workspaceresult.ValidateArtifact(t.Context(), store, operationID, unlisted); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unlisted missing artifact error=%v, want not-exist evidence", err)
	}
}

func newWorkspaceArtifactFixture(t *testing.T) (*taskdir.Store, *workspaceresource.Resource, string, artifactcontract.Artifact) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "workspace-artifact-state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeErr := store.Close()
		if closeErr != nil {
			t.Error(closeErr)
		}
	})
	workspaceID := strings.Repeat("1", 32)
	taskID := strings.Repeat("2", 32)
	request := registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, WorkspaceID: workspaceID, TaskID: taskID,
		RequestSHA256: taskdigest.ComputeSHA256([]byte("workspace request")), SourceCwd: filepath.Join(t.TempDir(), "source"),
		Container: filepath.Join(t.TempDir(), "container"), BudgetNanos: int64(time.Minute),
	}
	resource, err := workspaceresource.EstablishResource(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeErr := resource.Close()
		if closeErr != nil {
			t.Error(closeErr)
		}
	})
	operationID := strings.Repeat("3", 32)
	digest := taskdigest.ComputeSHA256([]byte("captured bytes"))
	workerDigest := taskdigest.ComputeSHA256([]byte("worker"))
	operationRequest := workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: operationID, WorkspaceID: workspaceID,
		Kind: workspace.OperationCapture, Subject: usecontract.Subject{Kind: usecontract.SubjectTask, ID: taskID, SHA256: request.RequestSHA256},
		Deadline: time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano), WorkerExecutable: "/fixture/worker", WorkerSHA256: workerDigest,
		Supervisor: admissioncleanupfixture.ContinuationSupervisorRef(store.Root, workerDigest, "unix:/fixture/pueue.sock"),
	}
	operation, err := workspaceoperation.OpenOperation(t.Context(), store, operationRequest)
	if err != nil {
		t.Fatal(err)
	}
	if err := resource.RecordOperation(t.Context(), operationRequest); err != nil {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal(err)
	}
	if err := operation.Close(); err != nil {
		t.Fatal(err)
	}
	artifact := artifactcontract.Artifact{Name: "stdout", Length: int64(len("captured bytes")), SHA256: digest}
	if err := resource.RecordForgetIntent(t.Context(), forgetcontract.ForgetIntent{
		BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
		SchemaVersion: task.SchemaVersion, WorkspaceID: workspaceID, OperationID: strings.Repeat("4", 32),
		Artifacts: []forgetcontract.ForgetArtifact{{OperationID: operationID, Name: artifact.Name, Length: artifact.Length, SHA256: artifact.SHA256}},
	}); err != nil {
		t.Fatal(err)
	}
	return store, resource, operationID, artifact
}

func writeWorkspaceArtifactTestFile(t *testing.T, store *taskdir.Store, operationID, name string, content []byte) string {
	t.Helper()
	directory := filepath.Join(store.Root, "workspace-operations", operationID, "artifacts")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
