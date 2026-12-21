package attachment

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	taskdispatchrequest "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"

	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func InitialWorkspaceAttachRetainsAdmissionDigest(t *testing.T, requestFor func(commandinput.Values) taskdispatchrequest.DispatchRequest) {
	_, resource := resourcefixture.NewResource(t)
	request := resource.Request()
	arguments := commandinput.Values{Provider: "codex:exec", WorkspaceOptions: commandinput.WorkspaceOptions{Isolation: "git-worktree", Base: request.BaseRef}}
	brief := []byte("bounded task")
	initial, err := workspacedispatch.DispatchDigest(taskdispatchrequest.WorkspaceDispatchRequest(requestFor(arguments)), request.TaskID, request.SourceCwd, brief, time.Minute, nil)
	if err != nil {
		t.Fatal(err)
	}
	arguments.Isolation, arguments.WorkspaceID = "", request.WorkspaceID
	attached, err := workspacedispatch.DispatchDigest(taskdispatchrequest.WorkspaceDispatchRequest(requestFor(arguments)), request.TaskID, "/irrelevant/checkout", brief, time.Minute, resource)
	if err != nil || initial != attached {
		t.Fatalf("known not-created attachment changed admission identity: initial=%s attached=%s err=%v", initial, attached, err)
	}
	changed, err := workspacedispatch.DispatchDigest(taskdispatchrequest.WorkspaceDispatchRequest(requestFor(arguments)), request.TaskID, "/irrelevant/checkout", []byte("changed task"), time.Minute, resource)
	if err != nil || changed == initial {
		t.Fatalf("changed provider input reused immutable admission identity: %s, %v", changed, err)
	}
}
