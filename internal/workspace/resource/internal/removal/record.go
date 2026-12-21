package removal

import (
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/operationproof"
)

const (
	ReleaseName = "release.json"
	ReceiptName = "removed.json"
)

func ValidateRelease(record releasecontract.ReleaseRecord, workspaceID string) error {
	if !operationproof.Bound(record.SchemaVersion, record.WorkspaceID, workspaceID) {
		return taskfault.ErrIdentityMismatch
	}
	return operationproof.ValidateIDs(record.WorkspaceID, record.OperationID)
}
