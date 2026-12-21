package projectdir_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/scenario"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"

	"golang.org/x/sys/unix"
)

func guardedProjectStart(t *testing.T) (*taskdir.TaskDir, *taskdir.StartPermit, taskdirectory.DirectoryIdentity) {
	t.Helper()
	store := storefixture.Open(t, taskdir.InitStore)
	root := connectorfixture.Enable(t, store)
	_, err := store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
	testassert.Must(t, err)
	inventory, err := store.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
	testassert.Must(t, err)
	_, err = store.OriginReopenContext(t.Context(), "gateway", "recovery", "generation", inventory.CompletenessReceipt, root)
	testassert.Must(t, err)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	project, err := projectdir.Observe(t.Context(), req.CanonicalCwd)
	testassert.Must(t, err)
	req.ConnectorContext = &taskconnector.ConnectorContext{RootToken: root, Project: project}
	req.Origin = &taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: "operation", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64)}
	td, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	permit, err := td.PrepareStart(0)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, permit.Release()) })
	testassert.Must(t, permit.Consume())
	testassert.Must(t, td.RecordStarted(1))
	return td, permit, project
}

func TestProjectCustodyUnchangedAndCancelledValidationSeals(t *testing.T) {
	td, permit, expected := guardedProjectStart(t)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := permit.RunnerLease().ValidateProject(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled guard check returned %v", err)
	}
	testassert.Must(t, permit.RunnerLease().ValidateProject(context.WithoutCancel(cancelled)))
	testassert.Must(t, permit.WithProjectDirectory(t.Context(), func(file *os.File, launch taskconnector.ProjectLaunchContext) error {
		identity := launch.Observed
		if launch.Binding.Project != expected {
			t.Error("launch binding changed")
		}
		if identity != expected {
			t.Errorf("borrowed identity = %+v, want %+v", identity, expected)
		}
		var held unix.Stat_t
		if err := unix.Fstat(int(file.Fd()), &held); err != nil {
			return err
		}
		if uint64(held.Dev) != expected.Device || uint64(held.Ino) != expected.Inode {
			t.Error("borrowed file does not name the original directory")
		}
		return nil
	}))
	_, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	if err = permit.RunnerLease().ValidateProject(t.Context()); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("sealed runner granted new validation authority: %v", err)
	}
	called := false
	err = permit.WithProjectDirectory(t.Context(), func(*os.File, taskconnector.ProjectLaunchContext) error { called = true; return nil })
	if !errors.Is(err, task.ErrInvalidPermit) || called {
		t.Fatalf("sealed runner granted new project borrow: called=%v err=%v", called, err)
	}
}

func TestProjectCustodyObservedMismatchRemainsPoisonedAfterRestore(t *testing.T) {
	td, permit, expected := guardedProjectStart(t)
	held := expected.Path + "-retained"
	testassert.Must(t, os.Rename(expected.Path, held))
	testassert.Must(t, os.Mkdir(expected.Path, 0o700))
	if err := permit.RunnerLease().ValidateProject(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("replacement directory was accepted: %v", err)
	}
	testassert.Must(t, os.Remove(expected.Path))
	testassert.Must(t, os.Rename(held, expected.Path))
	if err := permit.RunnerLease().ValidateProject(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("restoring the path erased observed mismatch: %v", err)
	}
	if _, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("poisoned directory custody allowed sealing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(td.Dir, "provider.exit")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("poisoned runner published provider exit: %v", err)
	}
}

func TestProjectCustodyBorrowExcludesReleaseAndSeal(t *testing.T) {
	td, permit, _ := guardedProjectStart(t)
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	joined := false
	t.Cleanup(func() {
		unblock()
		if !joined {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	})
	go func() {
		done <- permit.WithProjectDirectory(t.Context(), func(file *os.File, _ taskconnector.ProjectLaunchContext) error {
			close(entered)
			<-release
			_, err := file.Stat()
			return err
		})
	}()
	ctx, cancel := context.WithTimeout(t.Context(), scenario.InitializationTimeout)
	defer cancel()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("project borrow did not start:", ctx.Err())
	}
	copy := *permit.RunnerLease()
	if err := copy.Release(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("active borrow did not exclude release: %v", err)
	}
	if _, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("in-flight guard check did not exclude seal: %v", err)
	}
	if _, err := permit.Record(); err != nil {
		t.Fatalf("rejected release still invalidated permit: %v", err)
	}
	unblock()
	err := <-done
	joined = true
	testassert.Must(t, err)
	_, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, copy.Release())
}

func TestProjectCustodyUnguardedValidationDoesNotGrantBorrow(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	permit := executionfixture.Consume(t, td.PrepareStart)
	t.Cleanup(func() { testassert.Must(t, permit.Release()) })
	testassert.Must(t, permit.RunnerLease().ValidateProject(t.Context()))
	called := false
	err := permit.WithProjectDirectory(t.Context(), func(*os.File, taskconnector.ProjectLaunchContext) error { called = true; return nil })
	if !errors.Is(err, task.ErrInvalidPermit) || called {
		t.Fatalf("unguarded runner granted project borrow: called=%v err=%v", called, err)
	}
}
