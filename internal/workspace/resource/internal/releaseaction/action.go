package releaseaction

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/operationproof"
)

func Name(id string) string { return "release-" + id + ".json" }

func Validate(action releasecontract.ReleaseAction, workspaceID, id string) error {
	if !operationproof.Bound(action.SchemaVersion, action.WorkspaceID, workspaceID) || action.ID != id || action.BudgetNanos <= 0 {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func Encode(action releasecontract.ReleaseAction, workspaceID string) ([]byte, error) {
	if err := Validate(action, workspaceID, action.ID); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(action.ID); err != nil {
		return nil, err
	}
	return controlrecord.MarshalCanonical(action)
}

func Subject(id string, data []byte) usecontract.Subject {
	return usecontract.Subject{Kind: usecontract.SubjectOperation, ID: id, SHA256: taskdigest.ComputeSHA256(data)}
}

// Matches checks the persisted operation commitment. The journal reader owns
// any additional schema and budget requirements of its particular read.
func Matches(action releasecontract.ReleaseAction, workspaceID string, subject usecontract.Subject, data []byte) bool {
	return action.WorkspaceID == workspaceID && action.ID == subject.ID && taskdigest.ComputeSHA256(data) == subject.SHA256
}

func AuthorizesCapture(obligation usecontract.CaptureObligation) bool {
	return obligation.Predecessor == nil && obligation.Subject.Kind == usecontract.SubjectOperation
}
