package dispatchworkspace

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskdispatchrequest "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ManagedWorkspaceRejectsCustomRunnerBeforeResourceCreation(t *testing.T, requestFor func(commandinput.Values) taskdispatchrequest.DispatchRequest, runtimeOptions func() submission.OperationOptions) {
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	arguments := commandinput.Values{WorkspaceOptions: commandinput.WorkspaceOptions{Isolation: "git-worktree"}, Runner: "/unused/custom-runner"}
	managed, _, err := workspaceadmission.PrepareDispatch(taskdispatchrequest.WorkspaceDispatchRequest(requestFor(arguments)), runtimeOptions(), store, strings.Repeat("a", 32), supervisorfixturepaths.CanonicalTempDir(t), []byte("bounded task"))
	if managed != nil || !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("custom runner provisioned managed state: managed=%+v err=%v", managed, err)
	}
	ids, err := workspaceresource.ResourceIDs(t.Context(), store)
	if err != nil || len(ids) != 0 {
		t.Fatalf("rejected custom runner created workspace identities: ids=%v err=%v", ids, err)
	}
	arguments.Isolation = ""
	cwd := supervisorfixturepaths.CanonicalTempDir(t)
	managed, effective, err := workspaceadmission.PrepareDispatch(taskdispatchrequest.WorkspaceDispatchRequest(requestFor(arguments)), runtimeOptions(), store, strings.Repeat("a", 32), cwd, []byte("ordinary task"))
	if err != nil || managed != nil || effective != cwd {
		t.Fatalf("ordinary custom runner behavior changed: managed=%+v cwd=%q err=%v", managed, effective, err)
	}
}
