// Package operation holds the registered proof result exceptions.
package operation

import (
	"context"

	"example.test/fixture/internal/taskdir"
)

// Operation is one inspection operation.
type Operation struct{ dir *taskdir.ControlDir }

// confirmMaintenanceOwned returns a proven winner beside its conflict.
func (o *Operation) confirmMaintenanceOwned(ctx context.Context) (string, error) {
	var winner string
	err := o.dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		winner = "existing"
		return tx.Prove()
	})
	return winner, err
}

// completePreparedContext no longer assigns a caller-owned value, so its
// registered exception is stale.
func (o *Operation) completePreparedContext(ctx context.Context) error {
	return o.dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error { return tx.Prove() })
}

// Confirm keeps the fixtures referenced.
func (o *Operation) Confirm(ctx context.Context) (string, error) {
	if err := o.completePreparedContext(ctx); err != nil {
		return "", err
	}
	return o.confirmMaintenanceOwned(ctx)
}

// ClaimSubmissionContext claims the inspection submission guard.
func (o *Operation) ClaimSubmissionContext(ctx context.Context) error {
	return o.dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		_, err := tx.Put("submission.json", struct{}{})
		return err
	})
}

// ClaimSubmission is the registered eager wrapper: fixture-only.
func (o *Operation) ClaimSubmission() error {
	return o.ClaimSubmissionContext(context.Background())
}
