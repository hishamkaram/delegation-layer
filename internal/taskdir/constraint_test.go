package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/projectfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func TestWorkspaceConnectorInspectionAndEscapes(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	constraint, workspace := projectfixture.Workspace(t, store)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	observed, err := reader.InspectWorkspaceConnectorContext(t.Context(), constraint)
	testassert.Must(t, err)
	actual, err := projectdir.Observe(t.Context(), filepath.Join(workspace, "team", "project"))
	testassert.Must(t, err)
	expected, err := projecttoken.Encode(actual)
	testassert.Must(t, err)
	if observed.ProjectToken != expected || !reflect.DeepEqual(observed.WorkspaceConstraint, constraint) {
		t.Fatalf("wrong selection: %+v", observed)
	}
	for _, path := range []string{"../outside", "/absolute", "team/../project", "team/./project", "team\\project", ""} {
		changed := *constraint
		changed.RelativeProject = path
		if _, err = reader.InspectWorkspaceConnectorContext(t.Context(), &changed); err == nil {
			t.Fatalf("accepted path %q", path)
		}
	}
	testassert.Must(t, os.Symlink(t.TempDir(), filepath.Join(workspace, "escape")))
	changed := *constraint
	changed.RelativeProject = "escape"
	if _, err = reader.InspectWorkspaceConnectorContext(t.Context(), &changed); err == nil {
		t.Fatal("outside symlink accepted")
	}
	testassert.Must(t, os.Symlink("team/project", filepath.Join(workspace, "inside")))
	changed.RelativeProject = "inside"
	inside, err := reader.InspectWorkspaceConnectorContext(t.Context(), &changed)
	testassert.Must(t, err)
	if inside.ProjectToken != expected {
		t.Fatal("inside alias changed physical identity")
	}
}

func workspacePreparedTask(t *testing.T) (*Store, *TaskDir, *taskconnector.WorkspaceConstraint, string) {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	constraint, workspace := projectfixture.Workspace(t, store)
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	_, err = store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
	testassert.Must(t, err)
	inventory, err := store.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
	testassert.Must(t, err)
	_, err = store.OriginReopenContext(t.Context(), "gateway", "recovery", "generation", inventory.CompletenessReceipt, root)
	testassert.Must(t, err)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	req.CanonicalCwd = filepath.Join(workspace, "team", "project")
	project, err := projectdir.Observe(t.Context(), req.CanonicalCwd)
	testassert.Must(t, err)
	req.CanonicalCwd = project.Path
	req.ConnectorContext = &taskconnector.ConnectorContext{RootToken: root, Project: project, WorkspaceConstraint: constraint.Clone()}
	req.Origin = &taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: "operation", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64)}
	td, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	return store, td, constraint, workspace
}

func TestWorkspaceConnectorCanonicalReceiptSurvivesRemoval(t *testing.T) {
	store, td, constraint, workspace := workspacePreparedTask(t)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	before, err := reader.ReadConnectorReceiptContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if !reflect.DeepEqual(before.WorkspaceConstraint, constraint) {
		t.Fatal("canonical receipt lost workspace constraint")
	}
	testassert.Must(t, os.RemoveAll(workspace))
	after, err := reader.ReadConnectorReceiptContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("workspace removal changed receipt")
	}
	guard, err := reader.BorrowConnectorControlContext(t.Context(), before.RootToken, before.ProjectToken)
	testassert.Must(t, err)
	testassert.Must(t, guard.Validate(t.Context()))
	if _, err = td.PrepareStart(0); err == nil {
		t.Fatal("removed workspace admitted")
	}
}

func TestWorkspaceConnectorLaunchGateRejectsAncestorReplacement(t *testing.T) {
	_, td, _, workspace := workspacePreparedTask(t)
	permit, err := td.PrepareStart(0)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, permit.Release()) })
	testassert.Must(t, permit.Consume())
	testassert.Must(t, td.RecordStarted(1))
	projectfixture.ReplaceAncestor(t, workspace)
	called := false
	err = permit.WithProjectDirectory(t.Context(), func(*os.File, taskconnector.ProjectLaunchContext) error { called = true; return nil })
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || called {
		t.Fatalf("launch gate escaped: called=%v err=%v", called, err)
	}
}

func TestPathImmutableRequestRefusesEquivalentSelectionRewrite(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	directory, binding := projectfixture.PreparePath(t, store, store.RootID)
	ancestor, err := projecttoken.Parse(binding.WorkspaceConstraint.Token)
	testassert.Must(t, err)
	testassert.Must(t, os.Symlink(filepath.Join("team", "project"), filepath.Join(ancestor.Path, "alias")))
	request, meta, err := directory.PreparedRecords()
	testassert.Must(t, err)
	brief, err := directory.loadAndValidatePreparedBrief()
	testassert.Must(t, err)
	request.ConnectorContext.WorkspaceConstraint.RelativeProject = "alias"
	token, err := projecttoken.Encode(binding.Project)
	testassert.Must(t, err)
	// Both selections resolve to the same approved canonical leaf, but the saved
	// immutable request is compared exactly rather than by path observation.
	_, err = store.RequireWorkspaceConnectorContext(t.Context(), binding.RootToken, token, binding.Project.Path, request.ConnectorContext.WorkspaceConstraint)
	testassert.Must(t, err)
	changed, err := store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta)
	if changed != nil {
		testassert.Must(t, changed.Close())
	}
	if !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("equivalent path selection rewrote immutable request: %v", err)
	}
}
