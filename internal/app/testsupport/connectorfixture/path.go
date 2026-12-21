package connectorfixture

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func Path(t *testing.T, configure func(*metarecord.MetaRecord)) *State {
	t.Helper()
	f := Open(t)
	if err := f.Store.EnableWorkspaceConnectorContext(t.Context(), true, true); err != nil {
		t.Fatal(err)
	}
	project, err := projectdir.ObservePath(t.Context(), f.Request.CanonicalCwd)
	if err != nil {
		t.Fatal(err)
	}
	token, err := projecttoken.Encode(project)
	if err != nil {
		t.Fatal(err)
	}
	_, meta, err := f.Task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request := *f.Request
	request.TaskID, meta.TaskID = strings.Repeat("e", 32), strings.Repeat("e", 32)
	request.ConnectorContext = &taskconnector.ConnectorContext{
		RootToken: f.RootToken, Project: project,
		WorkspaceConstraint: &taskconnector.WorkspaceConstraint{Token: token, RelativeProject: "."},
	}
	if configure != nil {
		configure(meta)
	}
	td, err := f.Store.CreateTask(request.TaskID, &request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	f.Task, f.Request, f.ProjectToken = td, &request, token
	return f
}
