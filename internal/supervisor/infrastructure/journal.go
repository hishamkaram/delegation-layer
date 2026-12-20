package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// intentJournal owns only its ControlDir and closure state. The caller owns
// the borrowed Store and closes it afterward. RootPin is an observation; this
// journal provides neither election policy nor permission to start a process.
type intentJournal struct {
	mu      sync.RWMutex
	closed  bool
	store   *taskdir.Store
	control *taskdir.ControlDir
	pin     taskdir.RootPin
	bootID  string
}

func openIntentJournal(ctx context.Context, store *taskdir.Store, create bool) (*intentJournal, error) {
	if store == nil {
		return nil, os.ErrInvalid
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return nil, err
	}
	bootID, err := bootid.Current()
	if err != nil {
		return nil, err
	}
	if bootid.Compare(bootID, bootID) != bootid.Same {
		return nil, fmt.Errorf("%w: journal requires a known stable boot identity", infraorigin.ErrIdentity)
	}
	control, err := store.OpenInfrastructureContext(ctx, create)
	if err != nil {
		return nil, err
	}
	current, err := store.PinRootContext(ctx)
	if err == nil && !pin.Equal(current) {
		err = taskfault.ErrIdentityMismatch
	}
	if err != nil {
		return nil, errors.Join(err, control.Close())
	}
	return &intentJournal{store: store, control: control, pin: pin, bootID: bootID}, nil
}

func (j *intentJournal) Close() error {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.closed = true
	if j.control == nil {
		return os.ErrClosed
	}
	return j.control.Close()
}

func (j *intentJournal) withOpen(ctx context.Context, callback func() error) error {
	if j == nil || ctx == nil {
		return os.ErrInvalid
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	if j.closed || j.store == nil || j.control == nil {
		return os.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return callback()
}

func (j *intentJournal) checkRoot(ctx context.Context) error {
	current, err := j.store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !j.pin.Equal(current) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// putIntent performs only a short canonical record transaction. created=false
// is never permission to replace an intent or perform a fresh native Start.
func (j *intentJournal) putIntent(ctx context.Context, lease *Lease, intent infrastartup.StartupIntent) (created bool, resultErr error) {
	// created is recovery ownership, not a positive answer: the producer keeps
	// an intent it wrote as its accepted reference even when the transaction
	// then fails, so the caller reconciles that record instead of starting again.
	resultErr = j.withLeaseTransaction(ctx, lease, func(tx *taskdir.ControlTransaction) error {
		if err := rootidentity.ValidateCurrentIntent(intent, j.pin, j.bootID); err != nil {
			return err
		}
		if err := startupread.ValidateAppend(ctx, transactionread.Borrow(tx), j.pin, intent); err != nil {
			return err
		}
		if _, err := transactionread.Borrow(tx).LaunchContext(ctx, intent.Inputs.Context, j.pin); err != nil {
			return err
		}
		// A native pin fault rests on none of the records read; a root
		// identity verdict does, so only the former survives a failed proof.
		if err := j.checkRoot(ctx); err != nil {
			return tx.IndependentNative(err)
		}
		var err error
		created, err = tx.Put(recordpath.IntentName(intent.Sequence), intent)
		return err
	})
	return created, resultErr
}

// Startup record mutators borrow the same actual instance lease and current root
// inside a short record transaction. Nothing in this closure may start a process
// or wait for readiness; the runtime coordinator owns those decisions.
func (j *intentJournal) withLeaseTransaction(ctx context.Context, lease *Lease, callback func(*taskdir.ControlTransaction) error) error {
	return j.withOpen(ctx, func() error {
		if lease == nil || lease.identity.Path() != filepath.Join(j.pin.Root(), instancefile.Name) {
			return infraorigin.ErrIdentity
		}
		return lease.WithHeld(ctx, func() error {
			if err := j.checkRoot(ctx); err != nil {
				return err
			}
			return j.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
				if err := j.checkRoot(ctx); err != nil {
					return err
				}
				return callback(tx)
			})
		})
	})
}

// withRecords runs one proving record transaction. Its callers act on what
// they read, so every record the callback read is durable before the result
// returns. The callback must not enter another journal transaction.
func (j *intentJournal) withRecords(ctx context.Context, callback func(*taskdir.ControlTransaction, transactionread.Reader) error) error {
	return j.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		return callback(tx, transactionread.Borrow(tx))
	})
}

// The value forms run one journal transaction through taskdir.ControlValue:
// the caller receives what read returned only after the transaction and its
// final proof succeed, and the zero value beside any error.

// leaseValue is the value form of withLeaseTransaction.
func leaseValue[T any](ctx context.Context, j *intentJournal, lease *Lease, read func(*taskdir.ControlTransaction) (T, error)) (T, error) {
	return taskdir.ControlValue(func(fn func(*taskdir.ControlTransaction) error) error {
		return j.withLeaseTransaction(ctx, lease, fn)
	}, read)
}

// lockedValue is the value form of one proving control.WithLock transaction.
func lockedValue[T any](ctx context.Context, j *intentJournal, read func(*taskdir.ControlTransaction) (T, error)) (T, error) {
	return taskdir.ControlValue(func(fn func(*taskdir.ControlTransaction) error) error {
		return j.control.WithLock(ctx, fn)
	}, read)
}

// recordsValue is the value form of withRecords.
func recordsValue[T any](ctx context.Context, j *intentJournal, read func(*taskdir.ControlTransaction, transactionread.Reader) (T, error)) (T, error) {
	return lockedValue(ctx, j, func(tx *taskdir.ControlTransaction) (T, error) {
		return read(tx, transactionread.Borrow(tx))
	})
}

// historicalValue is the value form of withHistoricalRecords.
func historicalValue[T any](ctx context.Context, j *intentJournal, read func(*taskdir.ControlTransaction, startupread.OwnerReader, taskdir.RootPin) (T, error)) (T, error) {
	return taskdir.ControlValue(func(fn func(*taskdir.ControlTransaction) error) error {
		return j.withHistoricalRecords(ctx, func(tx *taskdir.ControlTransaction, _ startupread.OwnerReader, _ taskdir.RootPin) error {
			return fn(tx)
		})
	}, func(tx *taskdir.ControlTransaction) (T, error) {
		return read(tx, transactionread.Borrow(tx), j.pin)
	})
}

// pinnedIntent is the latest intent and whether one exists.
type pinnedIntent struct {
	intent infrastartup.StartupIntent
	found  bool
}

func (j *intentJournal) latestIntent(ctx context.Context) (infrastartup.StartupIntent, bool, error) {
	latest, err := historicalValue(ctx, j, func(_ *taskdir.ControlTransaction, reader startupread.OwnerReader, pin taskdir.RootPin) (pinnedIntent, error) {
		intent, found, err := startupread.LatestPinnedIntent(ctx, reader, pin)
		return pinnedIntent{intent: intent, found: found}, err
	})
	return latest.intent, latest.found, err
}

// withHistoricalRecords reads history for a caller that acts on it: the one
// record transaction proves every record the callback read before returning.
func (j *intentJournal) withHistoricalRecords(ctx context.Context, callback func(*taskdir.ControlTransaction, startupread.OwnerReader, taskdir.RootPin) error) error {
	return j.withOpen(ctx, func() error {
		if err := j.checkRoot(ctx); err != nil {
			return err
		}
		if err := j.withRecords(ctx, func(tx *taskdir.ControlTransaction, reader transactionread.Reader) error {
			return callback(tx, reader, j.pin)
		}); err != nil {
			return err
		}
		return j.checkRoot(ctx)
	})
}
