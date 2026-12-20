package workspacebinding

import (
	"errors"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// MaxWorkspaceArtifactSize bounds each Git capture or verification artifact.
// It is independent of provider brief and result limits.
const MaxWorkspaceArtifactSize int64 = 8 * 1024 * 1024

// WorkspaceBinding identifies the resource usage owned by this request. The
// workspace journal owns checkout and capture state; task.json only pins use.
type WorkspaceBinding struct {
	ID            string `json:"id"`
	Reservation   uint64 `json:"reservation"`
	RequestSHA256 string `json:"request_sha256"`
	BudgetNanos   int64  `json:"budget_nanos"`
}

// Clone prevents request snapshots from sharing the optional binding pointer.
func (binding *WorkspaceBinding) Clone() *WorkspaceBinding {
	if binding == nil {
		return nil
	}
	copy := *binding
	return &copy
}

func Same(first, second *WorkspaceBinding) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}
	return *first == *second
}

func Validate(binding *WorkspaceBinding) error {
	if binding == nil {
		return nil
	}
	if binding.Reservation == 0 || binding.BudgetNanos <= 0 {
		return recordfault.ErrIdentityMismatch
	}
	return errors.Join(recordid.ValidateTaskID(binding.ID), taskdigest.ValidateSHA256(binding.RequestSHA256))
}
