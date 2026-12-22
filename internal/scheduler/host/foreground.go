package host

import (
	"context"
	"errors"
	"os"

	hostproc "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/process"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Foreground fences compatibility run from older managed-host receipts. The
// caller retains H, owns its direct runtime E, and calls Finish after releasing E.
type Foreground struct {
	owner   *Lease
	store   *taskdir.Store
	journal *taskdir.ControlDir
	epoch   hostjournal.Epoch
}

func (l *Lease) AnnounceForeground(ctx context.Context, store *taskdir.Store) (result *Foreground, resultErr error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lock == nil || store == nil || l.rootID != store.RootID || l.root != store.Root {
		return nil, protocol.ErrIdentity
	}
	if err := installationStatus(activation.Pending(store.Root)); err != nil {
		return nil, err
	}
	journal, err := store.OpenSchedulerHostContext(ctx, true)
	if err != nil {
		return nil, err
	}
	defer func() {
		if result == nil {
			resultErr = errors.Join(resultErr, journal.Close())
		}
	}()
	sequence, err := hostjournal.NextSequence(ctx, journal)
	if err != nil {
		return nil, err
	}
	epoch, err := randomid.NewRandomID()
	if err != nil {
		return nil, err
	}
	ref, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		return nil, err
	}
	record := hostjournal.Epoch{Protocol: protocol.ProtocolVersion, RootID: store.RootID, Sequence: sequence, Epoch: epoch, Host: hostproc.Identity(ref), UID: os.Geteuid(), Kind: hostjournal.Foreground}
	if _, err = hostjournal.Publish(ctx, journal, hostjournal.EpochName(sequence), record); err != nil {
		return nil, err
	}
	if err := installationStatus(activation.Pending(store.Root)); err != nil {
		return nil, err
	}
	return &Foreground{owner: l, store: store, journal: journal, epoch: record}, nil
}

func installationStatus(pending bool, err error) error {
	if err != nil {
		return diagnostic.StateRead.Wrap(errors.Join(protocol.ErrPending, err))
	}
	if pending {
		return diagnostic.Pending.Wrap(protocol.ErrPending)
	}
	return nil
}

func (f *Foreground) Finish(ctx context.Context) (resultErr error) {
	f.owner.mu.Lock()
	defer f.owner.mu.Unlock()
	if f.owner.lock == nil {
		return os.ErrClosed
	}
	execution, err := scheduler.AcquireOwnerLease(ctx, f.store)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, execution.Close()) }()
	finished := hostjournal.ForegroundDone{RootID: f.epoch.RootID, Epoch: f.epoch.Epoch, Host: f.epoch.Host}
	_, err = hostjournal.Publish(ctx, f.journal, hostjournal.ForegroundDoneName(f.epoch.Sequence), finished)
	return err
}

func (f *Foreground) Close() error { return f.journal.Close() }
