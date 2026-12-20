// Package nativeproof binds independent native observations to one journal transaction.
package nativeproof

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Observations borrows the current transaction only for the duration of the
// callback. No caller-supplied error or journal mutation crosses this seam.
type Observations struct{ tx *taskdir.ControlTransaction }

func Borrow(tx *taskdir.ControlTransaction) Observations { return Observations{tx: tx} }

// ContextFault marks only the cancellation, before a caller joins any pending verdicts.
func (o Observations) ContextFault(ctx context.Context) error {
	return o.tx.Independent(ctx.Err())
}

func (o Observations) CurrentBoot() (string, error) {
	id, err := bootid.Current()
	return id, o.tx.Independent(err)
}

func (o Observations) ProcessPresent(ref processidentity.ProcessRef) (bool, error) {
	present, err := processwatch.ProcessPresent(ref)
	return present, o.tx.Independent(err)
}
