package maintenance

import "example.test/fixture/internal/taskdir"

func Checkpoint(tx *taskdir.ControlTransaction) error {
	return tx.ReplaceSchedulerRetention(struct{}{})
}
