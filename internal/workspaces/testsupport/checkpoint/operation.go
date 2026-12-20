package checkpoint

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

// CheckpointOperationRequest is a fixture request for one checkpoint creation
// or removal; the caller supplies its canonical subject and selection.
func CheckpointOperationRequest(store *taskdir.Store, operationID, kind, workspaceID string, subject usecontract.Subject, selection *workspace.CheckpointSelection, deadline time.Time) workspace.OperationRequest {
	historicalSupervisorDigest := strings.Repeat("a", 64)
	return workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: operationID,
		WorkspaceID: workspaceID, Kind: kind, Subject: subject, Checkpoint: selection,
		Deadline:         deadline.UTC().Format(time.RFC3339Nano),
		WorkerExecutable: "/fixture/delegate-run", ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
		Supervisor: supervisorfixturegeneration.ContinuationSupervisorRef(store.Root, historicalSupervisorDigest, "unix:/fixture/pueue.sock"),
	}
}

// OpenCheckpointOperation opens a fixture request through the production
// journal and closes it with the test.
func OpenCheckpointOperation(t *testing.T, store *taskdir.Store, request workspace.OperationRequest) *workspaceoperation.Operation {
	t.Helper()
	operation, err := workspaceoperation.OpenOperation(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return operation
}

// OrdinaryCheckpointFixtureSource is a pinned ordinary source whose selected
// directory is Root/sub.
func OrdinaryCheckpointFixtureSource(root string) gitrepocontract.Source {
	source := gitrepocontract.Source{
		Root: root, CommonDir: filepath.Join(root, ".git"), GitDir: filepath.Join(root, ".git"), RelativeCwd: "sub",
		BaseOID: strings.Repeat("a", 40), ObjectFormat: "sha1",
	}
	return source.WithCommonDirIdentity(locationcontract.DirectoryIdentity{Device: 1, Inode: 2})
}

// ManagedCheckpointFixture records a pinned source and its checkout
// descriptor on resource, as provisioning would, and returns both.
func ManagedCheckpointFixture(t *testing.T, resource *workspaceresource.Resource) (gitrepocontract.Source, gitrepocontract.Checkout) {
	t.Helper()
	root := filepath.Join(filepath.Dir(resource.StateRoot()), "checkpoint-source")
	source := OrdinaryCheckpointFixtureSource(root)
	source.RelativeCwd = "."
	checkoutPath := filepath.Join(filepath.Dir(resource.StateRoot()), "checkpoint-checkout")
	admin := filepath.Join(root, ".git", "worktrees", "checkout")
	checkout := gitrepocontract.Checkout{Source: source, CheckoutPath: checkoutPath, Workdir: checkoutPath, AdminDir: admin, AdminBacklink: admin}
	if err := resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	if err := resource.RecordCheckout(t.Context(), checkout); err != nil {
		t.Fatal(err)
	}
	return source, checkout
}

// CheckpointFixtureCandidate is a structurally valid candidate of operation
// for target. Its object IDs are fixture values; native Git is not involved.
func CheckpointFixtureCandidate(t *testing.T, operation *workspaceoperation.Operation, target checkpointcontract.CheckpointTarget) checkpointcontract.CheckpointCandidate {
	t.Helper()
	request := operation.Request()
	ref := "refs/delegate/" + request.RootID + "/checkpoints/" + request.OperationID
	head, tree := strings.Repeat("b", 40), strings.Repeat("c", 40)
	payload := "tree " + tree + "\nparent " + head +
		"\nauthor Delegate <delegate@localhost> 1761048000 +0000\ncommitter Delegate <delegate@localhost> 1761048000 +0000\n\n" +
		"Delegate checkpoint\n\n" + checkpointcontract.CheckpointTrailer + request.OperationID + "\n" + checkpointcontract.CheckpointRequestTrailer + operation.Digest() + "\n"
	return checkpointcontract.CheckpointCandidate{
		SchemaVersion: task.SchemaVersion, OperationID: request.OperationID, RequestSHA256: operation.Digest(), Target: target,
		ObservedHEAD: head, IndexSHA256: taskdigest.ComputeSHA256([]byte("index")), TreeOID: tree, CommitOID: strings.Repeat("d", 40),
		SnapshotRef: ref, CommitPayload: payload,
	}
}
