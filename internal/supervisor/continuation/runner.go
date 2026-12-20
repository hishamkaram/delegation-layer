package continuation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func ContinuationRunner(root, savedRunner, ownership string) (string, error) {
	if ownership == taskmeta.RunnerOwnershipCustom {
		if savedRunner == "" {
			return "", task.ErrEvidenceFault
		}
		if _, err := os.Stat(savedRunner); err != nil {
			return "", fmt.Errorf("predecessor custom runner %q is unavailable: %w", savedRunner, err)
		}
		return savedRunner, nil
	}
	if savedRunner == "" || legacyref.IsLegacyStateRunnerPath(root, filepath.Clean(savedRunner)) {
		return "", nil
	}
	if _, err := os.Stat(savedRunner); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return savedRunner, nil
}
