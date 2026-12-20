package infrastructure

import (
	"context"
	"os"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/waitbirth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/waitinventory"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ObserveDaemonWait lends only completion knowledge. Exact registered birth/done
// is authoritative for this resident. A missing/pruned entry is never closure:
// only exhaustive canonical history may establish that no live custodian remains.
// The caller's canonical migration owner retains every durable closure witness.
func (w *daemonWaitOwner) ObserveDaemonWait(ctx context.Context, root string, expected processidentity.ProcessRef) (owned bool, closed bool, resultErr error) {
	if w == nil || ctx == nil {
		return false, false, os.ErrInvalid
	}
	if root != w.origin.Root() {
		return false, false, infraorigin.ErrIdentity
	}
	if _, err := processidentity.NewProcessRef(expected.PID(), expected.StartToken()); err != nil {
		return false, false, err
	}
	if err := w.requireServing(ctx); err != nil {
		return false, false, err
	}
	owned, closed, err := w.observeRegisteredWait(ctx, expected)
	if err != nil || owned {
		return owned, closed, err
	}
	if err = w.requireNoHistoricalCustodian(ctx); err != nil {
		return false, false, err
	}
	// Catch a registration completed while history was read. Native Start/birth
	// publication remains serialized by the caller's canonical bootstrap owner.
	owned, closed, err = w.observeRegisteredWait(ctx, expected)
	if err != nil || owned {
		return owned, closed, err
	}
	return false, false, w.requireServing(ctx)
}

func (w *daemonWaitOwner) observeRegisteredWait(ctx context.Context, expected processidentity.ProcessRef) (bool, bool, error) {
	w.mu.Lock()
	if w.registrationClosed {
		w.mu.Unlock()
		return false, false, os.ErrClosed
	}
	candidates := make([]waitbirth.Candidate, 0)
	for done, registration := range w.active {
		if registration.pid == expected.PID() {
			candidates = append(candidates, waitbirth.Candidate{Done: done, Birth: registration.birth})
		}
	}
	w.mu.Unlock()
	return waitbirth.Observe(ctx, expected, candidates)
}

func (w *daemonWaitOwner) requireNoHistoricalCustodian(ctx context.Context) error {
	entry := w.resident
	if entry == nil {
		return waitcustody.ErrDaemonWaitCustody
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.closed || entry.journal == nil {
		return os.ErrClosed
	}
	current, err := infrastartup.ReferenceStartup(entry.operation.Intent())
	if err != nil {
		return err
	}
	return entry.journal.withHistoricalRecords(ctx, func(tx *taskdir.ControlTransaction, reader startupread.OwnerReader, pin taskdir.RootPin) error {
		return waitinventory.ObserveCustodians(ctx, transactionread.Borrow(tx), reader, pin, current, waitinventory.Pending)
	})
}
