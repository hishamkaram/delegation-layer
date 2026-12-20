package container

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
)

const AnchorName = "anchor.json"

func ValidateAnchor(request registrationcontract.ResourceRequest, record registrationcontract.AnchorRecord) error {
	if record.SchemaVersion != task.SchemaVersion || record.WorkspaceID != request.WorkspaceID || record.Path != filepath.Join(request.Container, request.WorkspaceID) || record.Identity.Inode == 0 {
		return errors.Join(contract.ErrIdentity, taskfault.ErrIdentityMismatch)
	}
	return nil
}
