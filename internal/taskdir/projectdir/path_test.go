package projectdir_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/projectfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func newPathCustodyFixture(t *testing.T) (*taskdir.Store, *taskdir.PathProjectCustody, taskconnector.ConnectorContext) {
	t.Helper()
	store := storefixture.Open(t, taskdir.InitStore)
	constraint, project := projectfixture.Path(t, store)
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	binding := taskconnector.ConnectorContext{RootToken: root, Project: project, WorkspaceConstraint: constraint}
	custody, err := store.NewPathProjectCustody(t.Context(), binding)
	testassert.Must(t, err)
	return store, custody, binding
}

func TestPathCustodyBorrowsCurrentReplacementWithoutMutatingStore(t *testing.T) {
	store, custody, binding := newPathCustodyFixture(t)
	before := testfiles.Snapshot(t, store.Root)
	projectfixture.Replace(t, binding.Project.Path)
	current, err := projectdir.Observe(t.Context(), binding.Project.Path)
	testassert.Must(t, err)
	approved := binding.Clone()
	binding.WorkspaceConstraint.RelativeProject = "caller mutation"
	var borrowed *os.File
	testassert.Must(t, custody.WithProjectDirectory(t.Context(), func(file *os.File, launch taskconnector.ProjectLaunchContext) error {
		borrowed = file
		if launch.Observed != current || !reflect.DeepEqual(launch.Binding, *approved) {
			t.Errorf("borrow did not select current canonical path: %+v", launch)
		}
		// A nested validation proves the callback holds no custody mutex.
		return custody.ValidateProject(t.Context())
	}))
	if _, err = borrowed.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("selection file survived its callback: %v", err)
	}
	testassert.Must(t, os.Rename(current.Path, current.Path+"-after-start"))
	testassert.Must(t, custody.ValidateProject(t.Context()))
	if !reflect.DeepEqual(before, testfiles.Snapshot(t, store.Root)) {
		t.Fatal("path custody mutated Native state")
	}
}

func TestPathCustodyRefusesEscapedSelectionAndKeepsFaultAfterRestore(t *testing.T) {
	_, custody, binding := newPathCustodyFixture(t)
	project := binding.Project.Path
	testassert.Must(t, os.Rename(project, project+"-saved"))
	outside := t.TempDir()
	testassert.Must(t, os.Symlink(outside, project))
	starts := 0
	use := func(*os.File, taskconnector.ProjectLaunchContext) error { starts++; return nil }
	if err := custody.WithProjectDirectory(t.Context(), use); err == nil || starts != 0 {
		t.Fatalf("escaped project granted a start borrow: starts=%d error=%v", starts, err)
	}
	testassert.Must(t, os.Remove(project))
	testassert.Must(t, os.Rename(project+"-saved", project))
	if err := custody.WithProjectDirectory(t.Context(), use); err == nil || starts != 0 {
		t.Fatalf("restoring the pathname erased custody failure: starts=%d error=%v", starts, err)
	}
}

func TestPathCustodyPreservesCancellationAndRootIdentity(t *testing.T) {
	store, custody, _ := newPathCustodyFixture(t)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := custody.ValidateProject(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost caller cancellation: %v", err)
	}
	testassert.Must(t, custody.ValidateProject(t.Context()))
	oldRoot := store.Root + "-held"
	testassert.Must(t, os.Rename(store.Root, oldRoot))
	testassert.Must(t, os.MkdirAll(store.Root, 0o700))
	if err := custody.ValidateProject(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("replaced Native root was accepted: %v", err)
	}
	testassert.Must(t, os.Remove(store.Root))
	testassert.Must(t, os.Rename(oldRoot, store.Root))
	if err := custody.ValidateProject(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("restoring Native root erased observed replacement: %v", err)
	}
	physical, err := projectdir.Observe(t.Context(), filepath.Dir(store.Root))
	testassert.Must(t, err)
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	if _, err = store.NewPathProjectCustody(t.Context(), taskconnector.ConnectorContext{RootToken: root, Project: physical}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("physical approval entered path-only custody: %v", err)
	}
}

func TestPathCustodyClosesFailedAndCanceledBorrows(t *testing.T) {
	_, custody, _ := newPathCustodyFixture(t)
	callbackFault := errors.New("native start refusal")
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		var borrowed *os.File
		want := callbackFault
		if canceled {
			want = context.Canceled
		}
		err := custody.WithProjectDirectory(ctx, func(file *os.File, _ taskconnector.ProjectLaunchContext) error {
			borrowed = file
			cancel()
			return want
		})
		cancel()
		if !errors.Is(err, want) {
			t.Fatalf("borrow lost its failure: %v", err)
		}
		if _, err = borrowed.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("failed borrow retained its selection: %v", err)
		}
		testassert.Must(t, custody.ValidateProject(t.Context()))
	}
}
