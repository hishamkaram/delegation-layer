package taskdir

import (
	"context"
	"path/filepath"
)

// AlertSettingName is the only record in the root's alert directory.
const AlertSettingName = "setting.json"

// OpenAlertSettingContext opens the person's alert choice for this state root.
func (s *Store) OpenAlertSettingContext(ctx context.Context, create bool) (*ControlDir, error) {
	return s.openControlDirContext(ctx, filepath.Join(s.Root, alertsDirectory), create)
}

// ReplaceAlertSetting commits a changed choice.
func (tx *ControlTransaction) ReplaceAlertSetting(record any) error {
	return tx.rewrite(alertsDirectory, AlertSettingName, record)
}
