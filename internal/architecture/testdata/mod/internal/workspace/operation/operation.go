// Package operation is the fixture's workspace journal.
package operation

import (
	"context"

	"example.test/fixture/internal/taskdir"
)

// Operation is one workspace operation.
type Operation struct{ control *taskdir.ControlDir }

// Claim records a create-once guard.
func (o *Operation) Claim(ctx context.Context, name string) (bool, error) {
	err := o.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(name, struct{}{})
		return putErr
	})
	return err == nil, err
}

// SubmissionPermit claims the dedicated submission guard.
func (o *Operation) SubmissionPermit(ctx context.Context) (bool, error) {
	return o.Claim(ctx, "submission.json")
}

// MethodReference retains write authority even without a call.
var MethodReference = (*taskdir.ControlTransaction).RemoveCacheRecord // want "ownership/journal taskdir.ControlTransaction).RemoveCacheRecord referenced outside its owners: control writes belong to the journal owner"

var RetentionWrite = (*taskdir.ControlTransaction).ReplaceSchedulerRetention // want "ownership/journal taskdir.ControlTransaction).ReplaceSchedulerRetention referenced outside its owners: control writes belong to the journal owner"

var AlertSettingWrite = (*taskdir.ControlTransaction).ReplaceAlertSetting // want "ownership/journal taskdir.ControlTransaction).ReplaceAlertSetting referenced outside its owners: control writes belong to the journal owner"
