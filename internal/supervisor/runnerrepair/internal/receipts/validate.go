package receipts

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func validate(root string, receipt Record) error {
	if receipt.SchemaVersion != task.SchemaVersion || receipt.Revision != Revision ||
		supervisorref.ValidateFreshSupervisorRef(receipt.Supervisor) != nil ||
		!supervisorroot.IsPrivateConfig(root, receipt.Supervisor.ConfigPath) ||
		!filepath.IsAbs(receipt.RunnerExecutable) || filepath.Clean(receipt.RunnerExecutable) != receipt.RunnerExecutable ||
		receipt.ExecutableIdentity.Validate() != nil {
		return task.ErrEvidenceFault
	}
	if receipt.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 {
		if receipt.RunnerSHA256 != "" || legacyref.IsLegacyStateRunnerPath(root, receipt.RunnerExecutable) {
			return task.ErrEvidenceFault
		}
	} else if !legacyref.IsLegacyStateRunnerPath(root, receipt.RunnerExecutable) || taskdigest.ValidateSHA256(receipt.RunnerSHA256) != nil {
		return task.ErrEvidenceFault
	}
	return nil
}
