package setting

import "example.test/fixture/internal/taskdir"

func Change(tx *taskdir.ControlTransaction) error {
	return tx.ReplaceAlertSetting(struct{}{})
}
