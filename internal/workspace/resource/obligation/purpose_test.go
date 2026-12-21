package obligation_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
)

func TestAssociatedOperationClassifiesCorruptPurposeWithoutReplacingIt(t *testing.T) {
	store, resource, request := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	purpose := obligationrecord.CapturePurpose(1)
	purposePath := filepath.Join(store.Root, "workspaces", request.WorkspaceID, purpose)
	original := []byte("{not-json}\n")
	if err := os.WriteFile(purposePath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	proposed := contract.OperationRequest{SchemaVersion: task.SchemaVersion, OperationID: journaltest.ID('a'), WorkspaceID: request.WorkspaceID, Kind: contract.OperationCapture}
	if _, err := resource.AssociatedOperation(t.Context(), purpose); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("corrupt purpose read error=%v, want evidence fault", err)
	}
	if _, err := resource.AssociateOperation(t.Context(), purpose, proposed); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("corrupt purpose association error=%v, want evidence fault", err)
	}
	stored, err := os.ReadFile(purposePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, original) {
		t.Fatalf("corrupt purpose was replaced: %q", stored)
	}
}
