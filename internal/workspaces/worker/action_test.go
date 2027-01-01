package worker

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	workspacegit "github.com/hishamkaram/delegation-layer/internal/workspace/git"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	capturefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/capture"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/worker/failure"
)

func TestSeededWorkspaceForgetFailureDoesNotPublishTerminalTombstone(t *testing.T) {
	store, resource, _ := seedWorkspaceForgetArtifacts(t, []byte("actual"), taskdigest.ComputeSHA256([]byte("expected")), "stdout")
	if err := forgetManagedWorkspace(t.Context(), store, resource, workspacegit.Git{}); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("forget failure=%v, want evidence fault", err)
	}
	if _, err := resource.Forgotten(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("partial forget terminal record=%v, want absent", err)
	}
}

type forgetArtifactBarrierFault struct {
	faultfixture.BaseFaultInjector
	directory string
	cause     error
	proofs    int
}

func (f *forgetArtifactBarrierFault) OnDirBarrier(path string) error {
	if path == f.directory {
		f.proofs++
		return f.cause
	}
	return nil
}

func TestWorkspaceForgetRetriesUnprovenArtifactRemoval(t *testing.T) {
	data := []byte("output")
	store, resource, directory := seedWorkspaceForgetArtifacts(t, data, taskdigest.ComputeSHA256(data), "stdout", "stderr")
	fault := &forgetArtifactBarrierFault{directory: directory, cause: syscall.EIO}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	// A retry must not advance one file per failure and then declare
	// success as soon as the entire inventory looks absent.
	for attempt := 1; attempt <= 3; attempt++ {
		err := forgetManagedWorkspace(t.Context(), store, resource, workspacegit.Git{})
		if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, syscall.EIO) || fault.proofs != attempt {
			t.Errorf("attempt %d after %d directory proofs: %v", attempt, fault.proofs, err)
		}
		if _, err = os.Lstat(filepath.Join(directory, "stdout")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("attempt %d did not reach the unlink: %v", attempt, err)
		}
		if got, readErr := os.ReadFile(filepath.Join(directory, "stderr")); readErr != nil || string(got) != string(data) {
			t.Errorf("attempt %d advanced beyond the disputed unlink: %q, %v", attempt, got, readErr)
		}
		if _, err = resource.Forgotten(t.Context()); !task.RecordAbsent(err) {
			t.Fatalf("partial forget terminal record: %v", err)
		}
	}
	fault.cause = nil
	if err := forgetManagedWorkspace(t.Context(), store, resource, workspacegit.Git{}); err != nil {
		t.Fatalf("forget retry after barrier recovery: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(directory, "stderr")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retry left the second listed artifact: %v", err)
	}
}

func seedWorkspaceForgetArtifacts(t *testing.T, data []byte, digest string, names ...string) (*taskdir.Store, *workspaceresource.Resource, string) {
	t.Helper()
	store, resource := resourcefixture.NewFinalizeFixture(t)
	workspaceRoot := filepath.Join(t.TempDir(), "source")
	if err := capturefixture.EnsureSourceDirs(workspaceRoot); err != nil {
		t.Fatal(err)
	}
	seedRemovedWorkspace(t, resource, gitrepocontract.Source{Root: workspaceRoot, CommonDir: filepath.Join(workspaceRoot, ".git"), GitDir: filepath.Join(workspaceRoot, ".git"), RelativeCwd: ".", BaseOID: strings.Repeat("a", 40), ObjectFormat: "sha1"})
	operationID := strings.Repeat("a", 32)
	directory := workspaceoperation.ScratchPath(store.Root, operationID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	intent := forgetcontract.ForgetIntent{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: strings.Repeat("b", 32),
		BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(directory, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
		intent.Artifacts = append(intent.Artifacts, forgetcontract.ForgetArtifact{OperationID: operationID, Name: name, Length: int64(len(data)), SHA256: digest})
	}
	if err := resource.RecordForgetIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	return store, resource, directory
}

// seedRemovedWorkspace records source, release and removal, so a forget
// intent is the only remaining step.
func seedRemovedWorkspace(t *testing.T, resource *workspaceresource.Resource, source gitrepocontract.Source) {
	t.Helper()
	if err := resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	if err := resource.RecordRelease(t.Context(), releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: strings.Repeat("9", 32)}); err != nil {
		t.Fatal(err)
	}
	if err := resource.RecordRemoved(t.Context(), strings.Repeat("9", 32)); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceCommandExitSeparatesOwnershipErrors(t *testing.T) {
	commandErr := exec.Command("sh", "-c", "exit 7").Run()
	if commandErr == nil {
		t.Fatal("command unexpectedly succeeded")
	}
	exitErr, resultErr := workspaceCommandExit(commandErr)
	if exitErr == nil || resultErr != nil || exitErr.ExitCode() != 7 {
		t.Fatalf("normal exit classification exit=%v err=%v", exitErr, resultErr)
	}
	combined := errors.Join(commandErr, errors.New("capture ownership failed"))
	if exitErr, resultErr = workspaceCommandExit(combined); exitErr != nil || resultErr == nil {
		t.Fatalf("combined ownership error was classified as exit: exit=%v err=%v", exitErr, resultErr)
	}
}

// Git needs to search the source directory, not to list it.
func TestProvisionNeedsOnlyToSearchTheSourceDirectory(t *testing.T) {
	resource, err := provisionWithSourceMode(t, 0o311)
	if err != nil {
		t.Fatal(err)
	}
	checkout := filepath.Join(resource.Request().Container, resource.Request().WorkspaceID, "checkout", "file")
	if data, readErr := os.ReadFile(checkout); readErr != nil || string(data) != "committed" {
		t.Fatalf("checkout holds %q, %v", data, readErr)
	}
}

// A source that closed after admission checked it is named as the directory.
func TestProvisionNamesAClosedSourceDirectory(t *testing.T) {
	_, err := provisionWithSourceMode(t, 0)
	if got := failure.Reason(workspace.OperationProvision, err); got != "source_cwd_unavailable" {
		t.Fatalf("reason %q for %v", got, err)
	}
	if got := failure.Reason(workspace.OperationProvision, errors.Join(err, syscall.EIO)); got != "workspace_provision_failed" {
		t.Fatalf("the directory hides another fault: %q", got)
	}
}

func provisionWithSourceMode(t *testing.T, mode os.FileMode) (*workspaceresource.Resource, error) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind the root user")
	}
	store, resource := resourcefixture.NewResource(t)
	source := resource.Request().SourceCwd
	commitSource(t, source)
	if err := os.Chmod(source, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(source, 0o700); err != nil {
			t.Error(err)
		}
	})
	return resource, provisionManagedCheckout(t.Context(), store, resource, workspacegit.Git{Runner: hostRunner{}, Environment: os.Environ()})
}

func commitSource(t *testing.T, directory string) {
	t.Helper()
	if err := errors.Join(os.Mkdir(directory, 0o700), os.WriteFile(filepath.Join(directory, "file"), []byte("committed"), 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{{"init", "-q"}, {"add", "file"}, {"-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "source"}} {
		command := exec.Command("git", argv...)
		command.Dir = directory
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", argv, err, output)
		}
	}
}

// hostRunner runs Git without the worker's supervised scope.
type hostRunner struct{}

func (hostRunner) Run(_ context.Context, command *exec.Cmd) error { return command.Run() }
