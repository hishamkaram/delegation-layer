package projectdir_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/projectfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"

	"golang.org/x/sys/unix"
)

func TestWorkspaceConnectorRejectsAncestorReplacementWithSameLeaf(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	constraint, workspace := projectfixture.Workspace(t, store)
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	leaf, err := projectdir.Observe(t.Context(), filepath.Join(workspace, "team", "project"))
	testassert.Must(t, err)
	token, err := projecttoken.Encode(leaf)
	testassert.Must(t, err)
	lease, err := store.RetainWorkspaceConnectorContext(t.Context(), root, token, constraint)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, lease.Close()) })
	projectfixture.ReplaceAncestor(t, workspace)
	unchanged, err := projectdir.Observe(t.Context(), leaf.Path)
	testassert.Must(t, err)
	if unchanged != leaf {
		t.Fatal("fixture did not preserve leaf identity and canonical path")
	}
	if err = lease.Validate(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("retained ancestor check=%v", err)
	}
	if _, err = store.RequireWorkspaceConnectorContext(t.Context(), root, token, leaf.Path, constraint); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("admission ancestor check=%v", err)
	}
}

func TestWorkspaceConnectorGuardRequiresExplicitFeature(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	root := connectorfixture.Enable(t, store)
	workspace := t.TempDir()
	identity, err := projectdir.Observe(t.Context(), workspace)
	testassert.Must(t, err)
	token, err := projecttoken.Encode(identity)
	testassert.Must(t, err)
	constraint := &taskconnector.WorkspaceConstraint{Token: token, RelativeProject: "."}
	if _, err = store.RequireWorkspaceConnectorContext(t.Context(), root, token, identity.Path, constraint); !errors.Is(err, taskdir.ErrConnectorDisabled) {
		t.Fatalf("missing feature accepted: %v", err)
	}
	if err = store.EnableWorkspaceConnectorContext(t.Context(), false, true); err == nil {
		t.Fatal("upgrade without attestation")
	}
	testassert.Must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, true))
	_, err = store.RequireWorkspaceConnectorContext(t.Context(), root, token, identity.Path, constraint)
	testassert.Must(t, err)
}

func TestPathWorkspaceApprovalSurvivesAncestorAndLeafReplacement(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	constraint, leaf := projectfixture.Path(t, store)
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	token, err := projecttoken.Encode(leaf)
	testassert.Must(t, err)
	lease, err := store.RetainWorkspaceConnectorContext(t.Context(), root, token, constraint)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, lease.Close()) })
	ancestor, err := projecttoken.Parse(constraint.Token)
	testassert.Must(t, err)
	projectfixture.Replace(t, ancestor.Path)
	// Missing paths do not invalidate an operation that already owns its FDs.
	testassert.Must(t, lease.Validate(t.Context()))
	testassert.Must(t, os.MkdirAll(leaf.Path, 0o700))
	for _, path := range []string{ancestor.Path, leaf.Path} {
		if path == leaf.Path {
			projectfixture.Replace(t, leaf.Path)
		}
		binding, requireErr := store.RequireWorkspaceConnectorContext(t.Context(), root, token, leaf.Path, constraint)
		testassert.Must(t, requireErr)
		if binding.Project != leaf || !reflect.DeepEqual(binding.WorkspaceConstraint, constraint) {
			t.Fatal("replacement changed logical approval")
		}
		resolved, resolveErr := projectdir.ResolveToken(t.Context(), token)
		testassert.Must(t, resolveErr)
		if resolved != leaf {
			t.Fatal("replacement changed the saved token binding")
		}
		testassert.Must(t, lease.Validate(t.Context()))
	}
}

func TestPathPreparedStartReacquiresCurrentSelectionAndResultSurvivesRemoval(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	directory, binding := projectfixture.PreparePath(t, store, store.RootID)
	before, err := os.ReadFile(filepath.Join(directory.Dir, "task.json"))
	testassert.Must(t, err)
	ancestor, err := projecttoken.Parse(binding.WorkspaceConstraint.Token)
	testassert.Must(t, err)
	projectfixture.Replace(t, ancestor.Path)
	testassert.Must(t, os.MkdirAll(binding.Project.Path, 0o700))
	permit, err := directory.PrepareStart(0)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, permit.Release()) })
	testassert.Must(t, permit.Consume())
	testassert.Must(t, directory.RecordStarted(1))
	preparedObservation, err := projectdir.Observe(t.Context(), binding.Project.Path)
	testassert.Must(t, err)
	projectfixture.Replace(t, binding.Project.Path)
	current, err := projectdir.Observe(t.Context(), binding.Project.Path)
	testassert.Must(t, err)
	if current == preparedObservation {
		t.Fatal("fixture did not replace the prepared physical directory")
	}
	testassert.Must(t, permit.WithProjectDirectory(t.Context(), func(file *os.File, launch taskconnector.ProjectLaunchContext) error {
		if !reflect.DeepEqual(launch.Binding, *binding) || launch.Observed != current {
			t.Errorf("launch context=%+v; saved=%+v current=%+v", launch, binding, current)
		}
		var held unix.Stat_t
		observeErr := unix.Fstat(int(file.Fd()), &held)
		if observeErr != nil {
			return observeErr
		}
		if held.Mode&unix.S_IFMT != unix.S_IFDIR || held.Ino == 0 || (taskdirectory.DirectoryIdentity{Path: current.Path, Device: uint64(held.Dev), Inode: uint64(held.Ino)}) != current {
			t.Error("launch borrowed a historical directory")
		}
		launch.Binding.WorkspaceConstraint.RelativeProject = "changed"
		return nil
	}))
	testassert.Must(t, os.RemoveAll(ancestor.Path))
	testassert.Must(t, permit.RunnerLease().ValidateProject(t.Context()))
	_, err = directory.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	after, err := os.ReadFile(filepath.Join(directory.Dir, "task.json"))
	testassert.Must(t, err)
	if string(after) != string(before) {
		t.Fatal("replacement or launch callback rewrote the immutable task")
	}
}

func TestPathPreparedStartMissingSelectionCreatesNoStartEvidence(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	directory, binding := projectfixture.PreparePath(t, store, store.RootID)
	before, err := os.ReadFile(filepath.Join(directory.Dir, "task.json"))
	testassert.Must(t, err)
	testassert.Must(t, os.Remove(binding.Project.Path))
	permit, err := directory.PrepareStart(0)
	if permit != nil {
		testassert.Must(t, permit.Release())
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing path did not refuse preparation: %v", err)
	}
	for _, name := range []string{"provider.start", "provider.started.json", "provider.exit", "outcome.json", "raw"} {
		if _, statErr := os.Stat(filepath.Join(directory.Dir, name)); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("failed selection created %s: %v", name, statErr)
		}
	}
	after, err := os.ReadFile(filepath.Join(directory.Dir, "task.json"))
	testassert.Must(t, err)
	if string(after) != string(before) {
		t.Fatal("failed selection rewrote the immutable task")
	}
}

func TestPathProjectDirectoryRefusesMissingMixedAndEscapingSelections(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	constraint, leaf := projectfixture.Path(t, store)
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	binding := taskconnector.ConnectorContext{RootToken: root, Project: leaf, WorkspaceConstraint: constraint}
	ancestor, err := projecttoken.Parse(constraint.Token)
	testassert.Must(t, err)
	physical, err := projectdir.Observe(t.Context(), ancestor.Path)
	testassert.Must(t, err)
	legacyToken, err := projecttoken.Encode(physical)
	testassert.Must(t, err)
	mixed := *binding.Clone()
	mixed.WorkspaceConstraint.Token = legacyToken
	if selection, openErr := projectdir.OpenPath(t.Context(), mixed); openErr == nil {
		testassert.Must(t, selection.Close())
		t.Fatal("path leaf accepted a legacy physical ancestor")
	}
	for _, relative := range []string{"../outside", "/absolute", "team/../project", "team\\project", ""} {
		changed := *binding.Clone()
		changed.WorkspaceConstraint.RelativeProject = relative
		if selection, openErr := projectdir.OpenPath(t.Context(), changed); openErr == nil {
			testassert.Must(t, selection.Close())
			t.Fatalf("accepted relative selection %q", relative)
		}
	}
	testassert.Must(t, os.Remove(leaf.Path))
	if selection, openErr := projectdir.OpenPath(t.Context(), binding); openErr == nil {
		testassert.Must(t, selection.Close())
		t.Fatal("accepted missing project")
	}
	testassert.Must(t, os.Symlink(t.TempDir(), leaf.Path))
	if selection, openErr := projectdir.OpenPath(t.Context(), binding); openErr == nil {
		testassert.Must(t, selection.Close())
		t.Fatal("accepted escaping project symlink")
	}
	testassert.Must(t, os.Remove(leaf.Path))
	testassert.Must(t, os.Mkdir(leaf.Path, 0o700))
	alias := filepath.Join(ancestor.Path, "selected")
	testassert.Must(t, os.Symlink(filepath.Join("team", "project"), alias))
	aliased := *binding.Clone()
	aliased.WorkspaceConstraint.RelativeProject = "selected"
	selection, err := projectdir.OpenPath(t.Context(), aliased)
	testassert.Must(t, err)
	testassert.Must(t, selection.Close())
	testassert.Must(t, os.Mkdir(filepath.Join(ancestor.Path, "other"), 0o700))
	testassert.Must(t, os.Remove(alias))
	testassert.Must(t, os.Symlink("other", alias))
	if selection, openErr := projectdir.OpenPath(t.Context(), aliased); openErr == nil {
		testassert.Must(t, selection.Close())
		t.Fatal("inside alias retargeting changed the frozen canonical leaf")
	}
	replacement := filepath.Join(t.TempDir(), "workspace")
	testassert.Must(t, os.Rename(ancestor.Path, replacement))
	testassert.Must(t, os.Symlink(replacement, ancestor.Path))
	if selection, openErr := projectdir.OpenPath(t.Context(), binding); openErr == nil {
		testassert.Must(t, selection.Close())
		t.Fatal("accepted an ancestor whose approved path is now an alias")
	}
}

func TestPathProjectRequiresExplicitOfflineFeatureAndPreservesLegacy(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	root := connectorfixture.Enable(t, store)
	path, err := projectdir.ObservePath(t.Context(), t.TempDir())
	testassert.Must(t, err)
	token, err := projecttoken.Encode(path)
	testassert.Must(t, err)
	before := testfiles.Snapshot(t, store.Root)
	if _, err = store.RequireConnectorContext(t.Context(), root, token, path.Path); !errors.Is(err, taskdir.ErrConnectorDisabled) {
		t.Fatalf("path request on old root=%v", err)
	}
	if !reflect.DeepEqual(before, testfiles.Snapshot(t, store.Root)) {
		t.Fatal("path request silently upgraded the root")
	}
	testassert.Must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, true))
	features, err := store.ConnectorFeaturesContext(t.Context())
	testassert.Must(t, err)
	if !slices.Contains(features, rootfeature.PathProjectConnectorFeature) {
		t.Fatal("offline cutover omitted path feature")
	}
	_, err = store.RequireConnectorContext(t.Context(), root, token, path.Path)
	testassert.Must(t, err)
	physical, err := projectdir.Observe(t.Context(), path.Path)
	testassert.Must(t, err)
	legacy, err := projecttoken.Encode(physical)
	testassert.Must(t, err)
	projectfixture.Replace(t, path.Path)
	if _, err = projectdir.ResolveToken(t.Context(), legacy); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("new root weakened a v1 token: %v", err)
	}
	_, err = projectdir.ResolveToken(t.Context(), token)
	testassert.Must(t, err)
}

func TestPathProjectLeaseStillRefusesNativeRootReplacement(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	constraint, leaf := projectfixture.Path(t, store)
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	token, err := projecttoken.Encode(leaf)
	testassert.Must(t, err)
	lease, err := store.RetainWorkspaceConnectorContext(t.Context(), root, token, constraint)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, lease.Close()) })
	projectfixture.Replace(t, store.Root)
	if err = lease.Validate(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("path approval relaxed native root custody: %v", err)
	}
}
