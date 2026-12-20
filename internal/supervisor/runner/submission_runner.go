package runner

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	installrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ValidateManagedRetryRunnerContext(ctx context.Context, td *taskdir.TaskDir, meta *taskmeta.MetaRecord, runner string, target runnerrepair.RunnerRepairTarget) error {
	if td == nil || meta == nil {
		return task.ErrEvidenceFault
	}
	root := filepath.Clean(filepath.Dir(filepath.Dir(td.Dir)))
	ownership, err := runneridentity.RunnerOwnershipForTaskContext(ctx, root, td, meta)
	if err != nil {
		return err
	}
	if ownership != taskmeta.RunnerOwnershipManaged {
		return taskfault.ErrIdentityMismatch
	}
	if runner == meta.RunnerExecutable && !legacyref.IsLegacyStateRunnerPath(root, runner) {
		_, err = installrunner.ResolveRunner(runner, "")
		return err
	}
	if err = target.ValidateExecutable(runner); err != nil {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	return nil
}
