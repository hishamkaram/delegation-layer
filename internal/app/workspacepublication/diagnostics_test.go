package workspacepublication

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
)

func TestWorkspaceFailureDiagnosticIsBoundedAndExplicitlyTruncated(t *testing.T) {
	store, operation := operationfixture.NewOperation(t)
	cause := errors.New(strings.Repeat("x", int(artifactcontract.ArtifactLimit)+32))
	if err := Failure(t.Context(), store, operation, cause); !errors.Is(err, cause) {
		t.Fatalf("truncated diagnostic lost failure authority: %v", err)
	}
	result, err := operation.Result(t.Context())
	if err != nil || len(result.Artifacts) != 1 {
		t.Fatalf("bounded diagnostic result=%+v error=%v", result, err)
	}
	artifact := result.Artifacts[0]
	if !artifact.Truncated || artifact.Length != artifactcontract.ArtifactLimit {
		t.Fatalf("overflow did not retain an explicit bounded prefix: %+v", artifact)
	}
	if err = workspaceresult.ValidateArtifact(t.Context(), store, operation.Request().OperationID, artifact); err != nil {
		t.Fatalf("bounded prefix is not digest-qualified: %v", err)
	}
}

func TestWorkspaceDiagnosticWriteFaultStillRecordsKnownFailure(t *testing.T) {
	store, operation := operationfixture.NewOperation(t)
	path := workspaceoperation.ScratchPath(store.Root, operation.Request().OperationID)
	if err := os.WriteFile(path, []byte("existing non-directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	cause := errors.New("known command failure")
	err := Failure(t.Context(), store, operation, cause)
	var pathErr *os.PathError
	if !errors.Is(err, cause) || !errors.As(err, &pathErr) {
		t.Fatalf("diagnostic IO fault was not reported with original failure: %v", err)
	}
	result, err := operation.Result(t.Context())
	if err != nil || result.Status != "failed" || len(result.Artifacts) != 0 {
		t.Fatalf("diagnostic IO fault suppressed failure or invented an artifact: %+v %v", result, err)
	}
}

func TestWorkspaceArtifactDirectoryBarrierPrecedesResultPublication(t *testing.T) {
	for _, status := range []string{"succeeded", "failed"} {
		t.Run(status, func(t *testing.T) {
			store, operation := operationfixture.NewOperation(t)
			artifact := artifactcontract.Artifact{Name: "diff.patch", SHA256: taskdigest.ComputeSHA256(nil)}
			result := workspace.OperationResult{SchemaVersion: task.SchemaVersion, OperationID: operation.Request().OperationID, RequestSHA256: operation.Digest(), Status: status}
			if status == "failed" {
				result.ReasonCode, artifact.Name = "injected_failure", workspace.FailureDiagnosticName
				result.Artifacts = []artifactcontract.Artifact{artifact}
			} else {
				result.Artifacts = []artifactcontract.Artifact{artifact, {Name: "name-status.z", SHA256: taskdigest.ComputeSHA256(nil)}}
			}
			// Simulate loss of the artifact directory after file closure and
			// before the durable result commit. No result may name those bytes.
			if err := Result(t.Context(), store, operation, result); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("missing artifact entry did not fail the barrier: %v", err)
			}
			stored, err := operation.Result(t.Context())
			if status == "failed" {
				if err != nil || stored.Status != "failed" || len(stored.Artifacts) != 0 {
					t.Fatalf("known failure was lost on barrier failure: %+v %v", stored, err)
				}
			} else if !task.RecordAbsent(err) {
				t.Fatalf("success named artifacts before their directory was durable: %+v %v", stored, err)
			}
		})
	}
}
