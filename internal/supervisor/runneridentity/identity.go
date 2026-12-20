package runneridentity

import (
	"context"
	"path/filepath"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ManagedRunnerExecutable(root, path, ownership string) bool {
	switch ownership {
	case taskmeta.RunnerOwnershipManaged:
		return true
	case taskmeta.RunnerOwnershipCustom:
		return false
	}
	return legacyref.IsLegacyStateRunnerPath(root, filepath.Clean(path))
}

// ManagedInspectionBinding classifies the saved worker using explicit ownership
// or the legacy state runner path. The inspection journal owns upgrade authority.
func ManagedInspectionBinding(root string, binding inspectioncontract.Binding) bool {
	return ManagedRunnerExecutable(root, binding.WorkerExecutable, binding.RunnerOwnership)
}

// ManagedInspectionWorkerExecutable reads persisted ownership, not image bytes.
// The canonical operation and its upgrade journal retain worker authority.
func ManagedInspectionWorkerExecutable(binding inspectioncontract.Binding) bool {
	return binding.RunnerOwnership == taskmeta.RunnerOwnershipManaged &&
		filepath.IsAbs(binding.WorkerExecutable) && filepath.Clean(binding.WorkerExecutable) == binding.WorkerExecutable
}

func PersistedRunnerOwnership(root string, meta *taskmeta.MetaRecord) string {
	if meta == nil {
		return ""
	}
	if meta.RunnerOwnership == taskmeta.RunnerOwnershipManaged || meta.RunnerOwnership == taskmeta.RunnerOwnershipCustom {
		return meta.RunnerOwnership
	}
	if ManagedRunnerExecutable(root, meta.RunnerExecutable, "") {
		return taskmeta.RunnerOwnershipManaged
	}
	return taskmeta.RunnerOwnershipCustom
}

func RunnerOwnershipForTask(root string, td *taskdir.TaskDir, meta *taskmeta.MetaRecord) (string, error) {
	return RunnerOwnershipForTaskContext(context.Background(), root, td, meta)
}

func RunnerOwnershipForTaskContext(ctx context.Context, root string, td *taskdir.TaskDir, meta *taskmeta.MetaRecord) (string, error) {
	if meta == nil || meta.RunnerOwnership != "" || td == nil {
		return PersistedRunnerOwnership(root, meta), nil
	}
	migrated, err := td.HasManagedRunnerMigrationContext(ctx)
	if err != nil {
		return "", err
	}
	if migrated {
		return taskmeta.RunnerOwnershipManaged, nil
	}
	return PersistedRunnerOwnership(root, meta), nil
}
