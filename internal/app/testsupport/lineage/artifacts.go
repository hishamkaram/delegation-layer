package lineage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
)

func (l Repository) ArtifactBytes(t *testing.T, capture Capture, name string) []byte {
	t.Helper()
	for _, artifact := range capture.artifacts {
		if artifact.Name != name {
			continue
		}
		if artifact.Omitted != "" {
			t.Fatalf("artifact %s was omitted: %+v", name, artifact)
		}
		data, err := os.ReadFile(filepath.Join(workspaceoperation.ScratchPath(l.Store.Root, capture.OperationID), name))
		if err != nil || int64(len(data)) != artifact.Length || taskdigest.ComputeSHA256(data) != artifact.SHA256 {
			t.Fatalf("artifact %s bytes do not match %+v: %v", name, artifact, err)
		}
		return data
	}
	t.Fatalf("capture lacks artifact %s: %+v", name, capture.artifacts)
	return nil
}

func AssertArtifactBytes(t *testing.T, lineage Repository, capture Capture, name, want string) {
	t.Helper()
	if got := lineage.ArtifactBytes(t, capture, name); string(got) != want {
		t.Fatalf("%s = %q, want %q", name, got, want)
	}
}

func (l Repository) PublishCaptureResult(t *testing.T, resource *workspaceresource.Resource, capture Capture) {
	t.Helper()
	operation := capture.operation
	if err := resource.RecordOperation(l.Scope.Context, operation.Request()); err != nil {
		t.Fatal(err)
	}
	operationlife.SeedRealOperationClosure(t, l.Store, operation, workspaceclosure.OperationClosed)
	result := workspace.OperationResult{
		SchemaVersion: task.SchemaVersion, OperationID: operation.Request().OperationID, RequestSHA256: operation.Digest(),
		Status: "succeeded", Artifacts: capture.artifacts,
	}
	if err := operation.RecordResult(t.Context(), result); err != nil {
		t.Fatal(err)
	}
}
