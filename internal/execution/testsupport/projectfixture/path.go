package projectfixture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func Path(t *testing.T) (*taskdir.PathProjectCustody, string, string) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "native"))
	runfixture.Require(t, err)
	t.Cleanup(func() { runfixture.Require(t, store.Close()) })
	runfixture.Require(t, store.EnableWorkspaceConnectorContext(t.Context(), true, true))
	root, err := store.RootTokenContext(t.Context())
	runfixture.Require(t, err)
	parent, err := filepath.EvalSymlinks(t.TempDir())
	runfixture.Require(t, err)
	path := filepath.Join(parent, "project")
	runfixture.Require(t, os.Mkdir(path, 0o700))
	project, err := projectdir.ObservePath(t.Context(), path)
	runfixture.Require(t, err)
	workspace, err := projecttoken.Encode(project)
	runfixture.Require(t, err)
	custody, err := store.NewPathProjectCustody(t.Context(), taskconnector.ConnectorContext{
		RootToken: root, Project: project, WorkspaceConstraint: &taskconnector.WorkspaceConstraint{Token: workspace, RelativeProject: "."},
	})
	runfixture.Require(t, err)
	return custody, path, store.Root
}
