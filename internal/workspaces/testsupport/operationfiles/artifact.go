package operationfiles

import (
	"os"
	"path/filepath"
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

// WriteOperationArtifact publishes complete artifact bytes where a worker
// would before naming them in its result, and returns their descriptor.
func WriteOperationArtifact(t *testing.T, store *taskdir.Store, operationID, name, content string) artifactcontract.Artifact {
	t.Helper()
	directory := workspaceoperation.ScratchPath(store.Root, operationID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return artifactcontract.Artifact{Name: name, Length: int64(len(content)), SHA256: taskdigest.ComputeSHA256([]byte(content))}
}
