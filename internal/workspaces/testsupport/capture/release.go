package capture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

func EnsureSourceDirs(root string) error {
	return os.MkdirAll(filepath.Join(root, ".git"), 0o700)
}

func SeedCanonicalReleaseCapture(t *testing.T, resource *workspaceresource.Resource) usecontract.Reservation {
	t.Helper()
	workspaceRoot := filepath.Join(t.TempDir(), "source")
	if err := EnsureSourceDirs(workspaceRoot); err != nil {
		t.Fatal(err)
	}
	source := gitrepocontract.Source{Root: workspaceRoot, CommonDir: filepath.Join(workspaceRoot, ".git"), GitDir: filepath.Join(workspaceRoot, ".git"), RelativeCwd: ".", BaseOID: strings.Repeat("a", 40), ObjectFormat: "sha1"}
	if err := resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	actionID := strings.Repeat("f", 32)
	subject, err := resource.RecordReleaseAction(t.Context(), releasecontract.ReleaseAction{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, ID: actionID, BudgetNanos: int64(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	reservation, err := resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	if err := resource.RecordReleaseCapture(t.Context(), reservation, subject); err != nil {
		t.Fatal(err)
	}
	captureID := strings.Repeat("a", 32)
	candidate := capturecontract.CaptureCandidate{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: captureID, Subject: subject,
		BaseOID: source.BaseOID, ObservedHEAD: strings.Repeat("b", 40), TreeOID: strings.Repeat("c", 40),
		SnapshotRef: "refs/delegate/capture-" + captureID, ObjectFormat: source.ObjectFormat,
	}
	if err := resource.RecordCaptureCandidate(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	if err := resource.RecordCaptureReceipt(t.Context(), capturecontract.CaptureReceipt{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: captureID, Subject: subject,
		Status: "captured", Candidate: &candidate, TerminationSHA256: taskdigest.ComputeSHA256([]byte("termination")), WorkerWaitSHA256: taskdigest.ComputeSHA256([]byte("wait")),
	}); err != nil {
		t.Fatal(err)
	}
	if err := resource.CloseReservation(t.Context(), reservation, "captured", captureID); err != nil {
		t.Fatal(err)
	}
	return reservation
}
