package taskrunner

import (
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	installrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func ResolveTaskRunner(raw string, runnerExecutable string, meta *taskmeta.MetaRecord) (string, error) {
	if raw != "" || meta == nil || meta.RunnerExecutable == "" {
		return installrunner.ResolveRunner(raw, runnerExecutable)
	}
	recorded := meta.RunnerExecutable
	root := filepath.Dir(filepath.Dir(recorded))
	if meta.RunnerOwnership != taskmeta.RunnerOwnershipCustom && legacyref.IsLegacyStateRunnerPath(root, recorded) {
		return installrunner.ResolveRunner("", runnerExecutable)
	}
	selected, err := installrunner.ResolveRunner(recorded, "")
	if err == nil || !prooferr.DecisionIs(err, os.ErrNotExist) || meta.RunnerOwnership != taskmeta.RunnerOwnershipManaged {
		return selected, err
	}
	return installrunner.ResolveRunner("", runnerExecutable)
}
