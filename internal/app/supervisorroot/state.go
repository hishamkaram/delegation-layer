package supervisorroot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Taskdir owns root validity. Missing required metadata cannot make an
// existing root namespace an uninitialized supervisor installation.
func Absent(root string, operationErr error) bool {
	if !task.RecordAbsent(operationErr) {
		return false
	}
	_, namespaceErr := os.Lstat(root)
	return task.RecordAbsent(namespaceErr)
}

// The command and fixed host share this observational preflight. Root and
// inspection journals remain authoritative; no lock or preparation crosses RPC.
func MigrationInitialized(ctx context.Context, store *taskdir.Store) (bool, error) {
	present, err := privateSupervisorStatePresent(store.Root)
	if err != nil {
		return false, fmt.Errorf("private supervisor state could not be inspected: %w", err)
	}
	if !present {
		_, _, groupErr := inspectiongroup.ReadGroupHead(ctx, store)
		if task.RecordAbsent(groupErr) {
			return false, nil
		}
		if groupErr != nil {
			return false, fmt.Errorf("inspection supervisor journal could not be inspected: %w", groupErr)
		}
	}
	return true, nil
}

func privateSupervisorStatePresent(root string) (bool, error) {
	configPath := supervisorroot.ConfigPath(root)
	if _, err := os.Stat(configPath); err == nil {
		return true, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if _, err := os.Stat(filepath.Dir(configPath)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	_, err := os.Stat(filepath.Dir(configPath))
	return err == nil, nil
}
