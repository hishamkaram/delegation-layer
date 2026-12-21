package selection

import (
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func RequestedRunnerOwnership(selection supervisorconfig.AdmissionSelection) string {
	if selection.RunnerOwnership != "" {
		return selection.RunnerOwnership
	}
	if selection.Runner != "" {
		return taskmeta.RunnerOwnershipCustom
	}
	return taskmeta.RunnerOwnershipManaged
}
