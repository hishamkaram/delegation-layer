package taskdir

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// AlertSettingName is the only record in the root's alert directory.
const AlertSettingName = "setting.json"

// OpenAlertSettingContext opens the person's alert choice for this state root.
// Without create, an absent error means that no choice was ever saved.
func (s *Store) OpenAlertSettingContext(ctx context.Context, create bool) (*ControlDir, error) {
	path := filepath.Join(s.Root, alertsDirectory)
	directory, err := s.openControlDirContext(ctx, path, create)
	if create || !task.RecordAbsent(err) {
		return directory, err
	}
	saved, existsErr := s.entryExists(filepath.Join(path, AlertSettingName))
	if !saved {
		return nil, errors.Join(err, existsErr)
	}
	// The lock is created before the first choice, so it exists by now unless
	// it was lost. A lost lock must not read as "nothing was chosen".
	directory, err = s.openControlDirContext(ctx, path, false)
	if task.RecordAbsent(err) {
		err = prooferr.Classify(task.ErrEvidenceFault, err)
	}
	return directory, err
}

// ReplaceAlertSetting commits a changed choice.
func (tx *ControlTransaction) ReplaceAlertSetting(record any) error {
	return tx.rewrite(alertsDirectory, AlertSettingName, record)
}
