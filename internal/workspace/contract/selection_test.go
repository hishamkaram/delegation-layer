package contract_test

import (
	"errors"
	"testing"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/internal/operationfixture"
	workspacepath "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	workspaceuse "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

// operationScopeCase expects success unless want names the refusal identity
// or refused marks a validator error without a sentinel identity.
type operationScopeCase struct {
	name    string
	request func() contract.OperationRequest
	want    error
	refused bool
}

func checkpointCreationScopeCases() []operationScopeCase {
	ordinary := func(mutate func(*contract.OperationRequest)) func() contract.OperationRequest {
		return func() contract.OperationRequest {
			request := operationfixture.CheckpointRequest(operationfixture.OrdinarySelection())
			mutate(&request)
			return request
		}
	}
	managed := func(mutate func(*contract.OperationRequest)) func() contract.OperationRequest {
		return func() contract.OperationRequest {
			request := operationfixture.CheckpointRequest(&contract.CheckpointSelection{Kind: contract.CheckpointManaged})
			mutate(&request)
			return request
		}
	}
	keep := func(*contract.OperationRequest) {}
	return []operationScopeCase{
		{name: "ordinary", request: ordinary(keep)},
		{name: "managed", request: managed(keep)},
		{name: "absent selector has no default", request: ordinary(func(request *contract.OperationRequest) { request.Checkpoint = nil }), want: taskfault.ErrIdentityMismatch},
		{name: "absent selector with workspace has no default", request: managed(func(request *contract.OperationRequest) { request.Checkpoint = nil }), want: taskfault.ErrIdentityMismatch},
		{name: "empty selection kind", request: ordinary(func(request *contract.OperationRequest) { request.Checkpoint.Kind = "" }), want: taskfault.ErrIdentityMismatch},
		{name: "unknown selection kind", request: ordinary(func(request *contract.OperationRequest) { request.Checkpoint.Kind = "Ordinary" }), want: taskfault.ErrIdentityMismatch},
		{name: "ordinary with workspace", request: ordinary(func(request *contract.OperationRequest) { request.WorkspaceID = operationfixture.RepeatHex('3', 32) }), want: taskfault.ErrIdentityMismatch},
		{name: "ordinary relative cwd", request: ordinary(func(request *contract.OperationRequest) { request.Checkpoint.Cwd = "repo/sub" }), want: taskfault.ErrIdentityMismatch},
		{name: "ordinary unclean cwd", request: ordinary(func(request *contract.OperationRequest) { request.Checkpoint.Cwd = "/repo/../repo/sub" }), want: taskfault.ErrIdentityMismatch},
		{name: "ordinary empty cwd", request: ordinary(func(request *contract.OperationRequest) { request.Checkpoint.Cwd = "" }), want: taskfault.ErrIdentityMismatch},
		{name: "ordinary without identity", request: ordinary(func(request *contract.OperationRequest) { request.Checkpoint.CwdIdentity = nil }), want: taskfault.ErrIdentityMismatch},
		{name: "ordinary without inode", request: ordinary(func(request *contract.OperationRequest) { request.Checkpoint.CwdIdentity.Inode = 0 }), want: taskfault.ErrIdentityMismatch},
		{name: "managed without workspace", request: managed(func(request *contract.OperationRequest) { request.WorkspaceID = "" }), want: recordid.ErrInvalidTaskID},
		{name: "managed with malformed workspace", request: managed(func(request *contract.OperationRequest) { request.WorkspaceID = "ws" }), want: recordid.ErrInvalidTaskID},
		{name: "managed duplicates cwd", request: managed(func(request *contract.OperationRequest) { request.Checkpoint.Cwd = "/repo" }), want: taskfault.ErrIdentityMismatch},
		{name: "managed duplicates identity", request: managed(func(request *contract.OperationRequest) {
			request.Checkpoint.CwdIdentity = &workspacepath.DirectoryIdentity{Device: 1, Inode: 3}
		}), want: taskfault.ErrIdentityMismatch},
		{name: "creation has arguments", request: ordinary(func(request *contract.OperationRequest) { request.Arguments = []string{"x"} }), want: taskfault.ErrIdentityMismatch},
		{name: "creation discards", request: managed(func(request *contract.OperationRequest) { request.Discard = true }), want: taskfault.ErrIdentityMismatch},
	}
}

func checkpointRemovalScopeCases() []operationScopeCase {
	removal := func(mutate func(*contract.OperationRequest)) func() contract.OperationRequest {
		return func() contract.OperationRequest {
			request := operationfixture.RemovalRequest()
			mutate(&request)
			return request
		}
	}
	return []operationScopeCase{
		{name: "removal", request: removal(func(*contract.OperationRequest) {})},
		{name: "removal with workspace", request: removal(func(request *contract.OperationRequest) { request.WorkspaceID = operationfixture.RepeatHex('3', 32) }), want: taskfault.ErrIdentityMismatch},
		{name: "removal with selection", request: removal(func(request *contract.OperationRequest) {
			request.Checkpoint = &contract.CheckpointSelection{Kind: contract.CheckpointManaged}
		}), want: taskfault.ErrIdentityMismatch},
		{name: "removal subject is a task", request: removal(func(request *contract.OperationRequest) { request.Subject.Kind = workspaceuse.SubjectTask }), want: taskfault.ErrIdentityMismatch},
		{name: "removal subject digest malformed", request: removal(func(request *contract.OperationRequest) { request.Subject.SHA256 = "abc" }), refused: true},
		{name: "removal discards", request: removal(func(request *contract.OperationRequest) { request.Discard = true }), want: taskfault.ErrIdentityMismatch},
		{name: "removal has arguments", request: removal(func(request *contract.OperationRequest) { request.Arguments = []string{"x"} }), want: taskfault.ErrIdentityMismatch},
	}
}

func TestValidateOperationCheckpointSelectionAndWorkspaceCombinations(t *testing.T) {
	cases := append(checkpointCreationScopeCases(), checkpointRemovalScopeCases()...)
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			request := testCase.request()
			_, err := contract.ValidateOperation(request, request.RootID)
			switch {
			case testCase.want != nil:
				if !errors.Is(err, testCase.want) {
					t.Fatalf("error=%v, want %v", err, testCase.want)
				}
			case testCase.refused:
				if err == nil {
					t.Fatal("invalid request accepted")
				}
			case err != nil:
				t.Fatalf("valid request rejected: %v", err)
			}
		})
	}
}
