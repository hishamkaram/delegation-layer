package connectorfixture

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func Workspace(t *testing.T) (*State, *taskconnector.WorkspaceConstraint) {
	t.Helper()
	f := Open(t)
	if err := f.Store.EnableWorkspaceConnectorContext(t.Context(), true, true); err != nil {
		t.Fatal(err)
	}
	workspace, err := projectdir.Observe(t.Context(), f.Request.CanonicalCwd)
	if err != nil {
		t.Fatal(err)
	}
	token, err := projecttoken.Encode(workspace)
	if err != nil {
		t.Fatal(err)
	}
	constraint := &taskconnector.WorkspaceConstraint{Token: token, RelativeProject: "."}
	_, meta, err := f.Task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request := *f.Request
	request.TaskID = strings.Repeat("e", 32)
	request.ConnectorContext = request.ConnectorContext.Clone()
	request.ConnectorContext.WorkspaceConstraint = constraint.Clone()
	metadata := *meta
	metadata.TaskID = request.TaskID
	td, err := f.Store.CreateTaskContext(t.Context(), request.TaskID, &request, []byte("brief"), &metadata)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := td.Close(); err != nil {
			t.Error(err)
		}
	})
	f.Task, f.Request = td, &request
	return f, constraint
}
