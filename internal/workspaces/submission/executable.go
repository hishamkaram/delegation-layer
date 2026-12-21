package submission

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// An accepted operation keeps its selected worker. Missing installations and
// historical state copies refuse a new command; neither retargets that request.
func validateWorkspaceOperationExecutable(root, recorded string) error {
	if legacyref.IsLegacyStateRunnerPath(root, recorded) {
		return taskfault.ErrIdentityMismatch
	}
	selected, err := installedrunner.ResolveRunner(recorded, "")
	if err != nil {
		return err
	}
	if selected != recorded || legacyref.IsLegacyStateRunnerPath(root, selected) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
