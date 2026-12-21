package projectfixture

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

type WorkspaceRoot interface {
	EnableWorkspaceConnectorContext(context.Context, bool, bool, ...bool) error
}

type Creator[D io.Closer] interface {
	WorkspaceRoot
	RootTokenContext(context.Context) (string, error)
	CreateTaskContext(context.Context, string, *taskspec.TaskRecord, []byte, *taskmeta.MetaRecord) (D, error)
}

func Workspace(t *testing.T, store WorkspaceRoot) (*taskconnector.WorkspaceConstraint, string) {
	t.Helper()
	testassert.Must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, true))
	workspace := filepath.Join(t.TempDir(), "workspace")
	testassert.Must(t, os.MkdirAll(filepath.Join(workspace, "team", "project"), 0o700))
	identity, err := projectdir.Observe(t.Context(), workspace)
	testassert.Must(t, err)
	token, err := projecttoken.Encode(identity)
	testassert.Must(t, err)
	return &taskconnector.WorkspaceConstraint{Token: token, RelativeProject: "team/project"}, identity.Path
}

func ReplaceAncestor(t *testing.T, workspace string) {
	t.Helper()
	retained := workspace + "-old"
	testassert.Must(t, os.Rename(workspace, retained))
	testassert.Must(t, os.MkdirAll(filepath.Join(workspace, "team"), 0o700))
	testassert.Must(t, os.Rename(filepath.Join(retained, "team", "project"), filepath.Join(workspace, "team", "project")))
}

func Path(t *testing.T, store WorkspaceRoot) (*taskconnector.WorkspaceConstraint, taskdirectory.DirectoryIdentity) {
	t.Helper()
	constraint, workspace := Workspace(t, store)
	ancestor, err := projectdir.ObservePath(t.Context(), workspace)
	testassert.Must(t, err)
	constraint.Token, err = projecttoken.Encode(ancestor)
	testassert.Must(t, err)
	leaf, err := projectdir.ObservePath(t.Context(), filepath.Join(workspace, "team", "project"))
	testassert.Must(t, err)
	return constraint, leaf
}

func Replace(t *testing.T, path string) {
	t.Helper()
	// Keep replacements inside the original test-owned parent so its cleanup
	// follows closure of the Store and all retained directory leases.
	retained, err := os.MkdirTemp(filepath.Dir(path), ".retained-project-")
	testassert.Must(t, err)
	testassert.Must(t, os.Rename(path, filepath.Join(retained, "directory")))
	testassert.Must(t, os.MkdirAll(path, 0o700))
}

func PreparePath[D io.Closer](t *testing.T, store Creator[D], rootID string) (D, *taskconnector.ConnectorContext) {
	t.Helper()
	constraint, leaf := Path(t, store)
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	request, meta, brief := taskfixture.Input(t, rootID)
	request.CanonicalCwd = leaf.Path
	request.ConnectorContext = &taskconnector.ConnectorContext{RootToken: root, Project: leaf, WorkspaceConstraint: constraint}
	directory, err := store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, directory.Close()) })
	return directory, request.ConnectorContext.Clone()
}
