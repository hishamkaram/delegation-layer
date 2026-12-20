// Package controlwrite preserves a caller's lifetime across inspection
// journal writes. The journal supplies the control directory and callback.
package controlwrite

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Bind returns the transaction runner used by taskdir.ControlValue.
func Bind(ctx context.Context, control *taskdir.ControlDir) func(func(*taskdir.ControlTransaction) error) error {
	return func(fn func(*taskdir.ControlTransaction) error) error {
		return Run(ctx, control, fn)
	}
}

// Run checks cancellation before entering the transaction. A free or
// refcounted lock might otherwise be acquired for a canceled caller.
// Without a deadline, taskdir supplies its finite fallback.
func Run(ctx context.Context, control *taskdir.ControlDir, fn func(*taskdir.ControlTransaction) error) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return control.WithLock(ctx, fn)
}
