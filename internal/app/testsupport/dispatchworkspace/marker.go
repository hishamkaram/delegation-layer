package dispatchworkspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskdispatchrequest "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func OrdinaryNonGitDispatchIgnoresPlainWorkspaceMarker(t *testing.T, requestFor func(commandinput.Values) taskdispatchrequest.DispatchRequest, runtimeOptions func() submission.OperationOptions) {
	for _, directory := range []bool{false, true} {
		t.Run(map[bool]string{false: "file", true: "directory"}[directory], func(t *testing.T) {
			store, resource := resourcefixture.NewResource(t)
			source := resource.Request().SourceCwd
			cwd := filepath.Join(source, "nested")
			if err := os.MkdirAll(cwd, 0o700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(source, ".delegate-workspace")
			var err error
			if directory {
				err = os.Mkdir(marker, 0o700)
			} else {
				err = os.WriteFile(marker, []byte("ordinary project data"), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", supervisorfixturepaths.CanonicalTempDir(t))
			managed, actualCwd, err := workspaceadmission.PrepareDispatch(taskdispatchrequest.WorkspaceDispatchRequest(requestFor(commandinput.Values{})), runtimeOptions(), store, resource.Request().TaskID, cwd, []byte("ordinary task"))
			if err != nil || managed != nil || actualCwd != cwd {
				t.Fatalf("optional workspace support rejected ordinary non-Git dispatch: cwd=%q err=%v", actualCwd, err)
			}
		})
	}
}
