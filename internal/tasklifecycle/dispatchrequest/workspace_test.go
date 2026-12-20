package dispatchrequest_test

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
)

func TestTeamWorkspaceDigestIgnoresRevisionAndDefaultChanges(t *testing.T) {
	fixture := teamfixture.New(t)
	request := fixture.Replay()
	request.TeamContext = fixture.Request.Team.Clone()
	request.Provider, request.Config = fixture.Request.Provider, fixture.Request.RequestedConfig
	first, err := workspacedispatch.DispatchDigest(dispatchrequest.WorkspaceDispatchRequest(request), request.TaskID, request.Cwd, fixture.Brief, time.Minute, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.TeamContext.TeamRevision++
	request.TeamContext.MemberName = "Renamed member"
	request.Provider, request.Config.Model, request.Config.Effort = "future-agent:exec", "new-default", "new-effort"
	second, err := workspacedispatch.DispatchDigest(dispatchrequest.WorkspaceDispatchRequest(request), request.TaskID, request.Cwd, fixture.Brief, time.Minute, nil)
	if err != nil || second != first {
		t.Fatalf("mutable resolved values changed workspace intent identity: %s != %s, %v", first, second, err)
	}
}
