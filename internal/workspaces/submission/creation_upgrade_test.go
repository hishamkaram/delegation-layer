package submission

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

func TestWorkspaceCreationGatesActualRuntimePreservingLogicalBinding(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	logical, runtime := supervisorfixturegeneration.WriteUpgradeGeneration(t, store)
	request := upgradeWorkspaceRequest(store, logical, time.Now().Add(time.Minute))
	operation, err := openWorkspaceOperationWithRuntime(t.Context(), store, request, runtime)
	if err != nil {
		t.Fatal(err)
	}
	if operation.Request().Supervisor != logical || operation.Request().Supervisor == runtime {
		t.Fatal("creation rewrote immutable logical supervisor")
	}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	supervisorfixturegeneration.WriteUpgradeDrain(t, store, logical)
	before := supervisorfixturestore.SnapshotStore(t, store.Root)
	request.OperationID = strings.Repeat("8", 32)
	operation, err = openWorkspaceOperationWithRuntime(t.Context(), store, request, runtime)
	if operation != nil {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if err == nil || operation != nil {
		t.Fatal("workspace creation crossed Drain")
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, store.Root)) {
		t.Fatal("Drain denial created workspace fragments")
	}
}

func TestExpiredWorkspaceCreationHasNoRuntimeAndHonorsDrain(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	logical, _ := supervisorfixturegeneration.WriteUpgradeGeneration(t, store)
	request := upgradeWorkspaceRequest(store, logical, time.Now().Add(-time.Minute))
	operation, err := openWorkspaceOperationWithRuntime(t.Context(), store, request, supervisorref.SupervisorRef{})
	if err != nil {
		t.Fatal(err)
	}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	supervisorfixturegeneration.WriteUpgradeDrain(t, store, logical)
	before := supervisorfixturestore.SnapshotStore(t, store.Root)
	request.OperationID = strings.Repeat("8", 32)
	operation, err = openWorkspaceOperationWithRuntime(t.Context(), store, request, supervisorref.SupervisorRef{})
	if operation != nil {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if err == nil || operation != nil {
		t.Fatal("expired metadata crossed Drain")
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, store.Root)) {
		t.Fatal("expired denial changed root")
	}
}

func upgradeWorkspaceRequest(store *taskdir.Store, logical supervisorref.SupervisorRef, deadline time.Time) workspace.OperationRequest {
	return workspace.OperationRequest{SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: strings.Repeat("7", 32), Kind: workspace.OperationCheckpoint, Subject: usecontract.Subject{Kind: usecontract.SubjectTask, ID: strings.Repeat("6", 32), SHA256: strings.Repeat("c", 64)}, Deadline: deadline.UTC().Format(time.RFC3339Nano), WorkerExecutable: "/installed/delegate-run", ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, Supervisor: logical, Checkpoint: &workspace.CheckpointSelection{Kind: workspace.CheckpointOrdinary, Cwd: filepath.Join(store.Root, "project"), CwdIdentity: &locationcontract.DirectoryIdentity{Device: 1, Inode: 2}}}
}

// Expired metadata is journaled on the private generation records alone, so
// those records are proven before the journal is written. A failed proof is
// uncertain durability and writes nothing; the retry that proves them creates
// the operation.
func TestExpiredWorkspaceCreationProvesThePrivateGenerationFirst(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a superuser opens an unreadable directory, so its barrier cannot be failed natively")
	}
	store := supervisorfixtureinspection.NewInspectionStore(t)
	logical, _ := supervisorfixturegeneration.WriteUpgradeGeneration(t, store)
	request := upgradeWorkspaceRequest(store, logical, time.Now().Add(-time.Minute))
	// The barrier opens the private directory for reading; record reads need
	// only search permission, so they still succeed.
	private := filepath.Dir(logical.ConfigPath)
	info, err := os.Stat(private)
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {
		if chmodErr := os.Chmod(private, info.Mode().Perm()); chmodErr != nil {
			t.Errorf("restore private supervisor directory permissions: %v", chmodErr)
		}
	}
	t.Cleanup(restore)
	if err = os.Chmod(private, 0o300); err != nil {
		t.Fatal(err)
	}
	operation, err := openWorkspaceOperationWithRuntime(t.Context(), store, request, supervisorref.SupervisorRef{})
	if !errors.Is(err, prooferr.ErrUncertainDurability) || operation != nil {
		t.Fatalf("expired creation over unproven generation records = %v, %v; want uncertain durability and no operation", operation, err)
	}
	if _, loadErr := workspaceoperation.LoadOperationReport(t.Context(), store, request.OperationID); !task.RecordAbsent(loadErr) {
		t.Fatalf("operation journal after the refused creation = %v; want none", loadErr)
	}
	restore()
	operation, err = openWorkspaceOperationWithRuntime(t.Context(), store, request, supervisorref.SupervisorRef{})
	if err != nil {
		t.Fatalf("expired creation after the proof succeeds = %v", err)
	}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
}
