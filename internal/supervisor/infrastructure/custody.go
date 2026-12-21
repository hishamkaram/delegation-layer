package infrastructure

import (
	"context"
	"os"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/waitinventory"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RequireRuntimeRestartCustody grants restart custody to this serving resident
// either directly, when it owns the exact daemon's Wait, or qualified, when
// that Wait was stranded in released predecessors (#215). Qualification needs
// complete same-boot history in which at least one predecessor is still live
// and every live predecessor has a validated serving-release fence. It never
// adopts or transfers the Wait: the caller must prove the daemon's identity
// independently and wait for every historical resident to close before any
// successor Start. Any other observation failure is returned unchanged.
func (w *daemonWaitOwner) RequireRuntimeRestartCustody(ctx context.Context, root string, expected processidentity.ProcessRef) (qualified bool, resultErr error) {
	err := w.RequireDaemonWaitCustody(ctx, root, expected)
	if err == nil || !waitcustody.Only(err) {
		return false, err
	}
	released, err := w.releasedHistoricalResidents(ctx)
	if err != nil {
		return false, err
	}
	if released == 0 {
		return false, waitcustody.ErrDaemonWaitCustody
	}
	if err = w.requireServing(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// RequireRuntimeRestartHistoricalClosure reports whether every same-boot
// historical resident before this one has exited. A live one returns the
// tagged historical pending error; closure is never inferred from release.
func (w *daemonWaitOwner) RequireRuntimeRestartHistoricalClosure(ctx context.Context, root string) error {
	if w == nil || ctx == nil {
		return os.ErrInvalid
	}
	if root != w.origin.Root() {
		return infraorigin.ErrIdentity
	}
	if err := w.requireServing(ctx); err != nil {
		return err
	}
	if err := w.requireNoHistoricalCustodian(ctx); err != nil {
		return err
	}
	return w.requireServing(ctx)
}

func (w *daemonWaitOwner) releasedHistoricalResidents(ctx context.Context) (int, error) {
	entry := w.resident
	if entry == nil {
		return 0, waitcustody.ErrDaemonWaitCustody
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.closed || entry.journal == nil {
		return 0, os.ErrClosed
	}
	current, err := infrastartup.ReferenceStartup(entry.operation.Intent())
	if err != nil {
		return 0, err
	}
	// A count is a positive answer only once the history read is proven.
	return historicalValue(ctx, entry.journal, func(tx *taskdir.ControlTransaction, reader startupread.OwnerReader, pin taskdir.RootPin) (int, error) {
		return waitinventory.CountReleased(ctx, transactionread.Borrow(tx), reader, pin, current)
	})
}
