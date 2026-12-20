package artifact_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/artifact"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/workspacepath"
)

func TestSeededWorkspaceArtifactVerificationStreamsAndRemovesExactFile(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})

	operationID := strings.Repeat("a", 32)
	content := []byte(strings.Repeat("workspace artifact evidence\n", 4096))
	digest := taskdigest.ComputeSHA256(content)
	artifactPath := createWorkspaceArtifactTestFile(t, store, operationID, "stdout", content)
	if err := store.VerifyWorkspaceArtifact(t.Context(), operationID, "stdout", int64(len(content)), digest); err != nil {
		t.Fatalf("streamed verification failed: %v", err)
	}
	if err := store.VerifyWorkspaceArtifact(t.Context(), operationID, "stdout", int64(len(content)), taskdigest.ComputeSHA256([]byte("wrong"))); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("digest mismatch error=%v, want evidence fault", err)
	}
	if err := store.RemoveWorkspaceArtifact(t.Context(), operationID, "stdout", int64(len(content)), digest); err != nil {
		t.Fatalf("exact removal failed: %v", err)
	}
	if _, err := os.Stat(artifactPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("artifact after removal stat=%v, want not exist", err)
	}
	if err := store.RemoveWorkspaceArtifact(t.Context(), operationID, "stdout", int64(len(content)), digest); err != nil {
		t.Fatalf("idempotent absent removal failed: %v", err)
	}
}

// Move the test directory after the unlink, letting the real barrier fail
// at open. That ENOENT is a proof failure, not a clean absent artifact.
type moveArtifactDirectoryAtBarrier struct {
	faultfixture.BaseFaultInjector
	directory string
	moved     bool
}

func (f *moveArtifactDirectoryAtBarrier) OnDirBarrier(path string) error {
	if path != f.directory {
		return nil
	}
	if err := os.Rename(path, path+".held"); err != nil {
		return err
	}
	f.moved = true
	return nil
}

func TestWorkspaceArtifactRemovalRetainsNativeBarrierFailure(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	id := strings.Repeat("c", 32)
	data := []byte("artifact")
	path := createWorkspaceArtifactTestFile(t, store, id, "stdout", data)
	remove := func() error {
		return store.RemoveWorkspaceArtifact(t.Context(), id, "stdout", int64(len(data)), taskdigest.ComputeSHA256(data))
	}
	fault := &moveArtifactDirectoryAtBarrier{directory: filepath.Dir(path)}
	store.SetFaultInjector(fault)
	err := remove()
	store.SetFaultInjector(nil)
	if !fault.moved || !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, os.ErrNotExist) || artifact.Absent(err) {
		t.Fatalf("missing directory during unlink barrier: moved=%t err=%v", fault.moved, err)
	}
	testassert.Must(t, os.Rename(fault.directory+".held", fault.directory))
	if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("artifact not unlinked before proof: %v", statErr)
	}
	testassert.Must(t, remove())
}

func TestWorkspaceArtifactRemovalDoesNotCreateMissingDirectory(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	id := strings.Repeat("d", 32)
	directory := workspacepath.WorkspaceArtifactDirectory(store.Root, id)
	fault := prooffixture.FailDirectory(directory)
	store.SetFaultInjector(fault)
	err := store.RemoveWorkspaceArtifact(t.Context(), id, "stdout", 0, taskdigest.ComputeSHA256(nil))
	store.SetFaultInjector(nil)
	if err != nil || len(fault.Barriers()) != 0 {
		t.Fatalf("optional directory missing: barriers=%v err=%v", fault.Barriers(), err)
	}
	if _, err = os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing directory was created: %v", err)
	}
}

func TestSeededWorkspaceArtifactVerificationRejectsUntrustedNamesAndTypes(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})

	operationID := strings.Repeat("b", 32)
	digest := taskdigest.ComputeSHA256([]byte("artifact"))
	for _, name := range []string{"../stdout", "..", "subdir/stdout", "\\stdout", ""} {
		if err := store.VerifyWorkspaceArtifact(t.Context(), operationID, name, 8, digest); !errors.Is(err, task.ErrEvidenceFault) {
			t.Errorf("name %q error=%v, want evidence fault", name, err)
		}
	}

	directory := filepath.Join(store.Root, "workspace-operations", operationID, "artifacts", "directory")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyWorkspaceArtifact(t.Context(), operationID, "directory", 0, taskdigest.ComputeSHA256(nil)); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("directory artifact error=%v, want evidence fault", err)
	}
}

func createWorkspaceArtifactTestFile(t *testing.T, store *taskdir.Store, operationID, name string, content []byte) string {
	t.Helper()
	artifacts := filepath.Join(store.Root, "workspace-operations", operationID, "artifacts")
	if err := os.MkdirAll(artifacts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(artifacts, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(artifacts, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
