package pueue

import (
	"context"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/eventstore"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/maintenancewake"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/provision"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"golang.org/x/sys/unix"
)

const privateQueueMaintenanceSettlePolls = 4

const (
	privateQueueMaintenanceStateLockName = "queue-maintenance-state.lock"
)

func requestPrivateQueueMaintenance(ctx context.Context, stateRoot string) (uint64, error) {
	return requestPrivateQueueMaintenanceScope(ctx, stateRoot, true)
}

func requestPrivateCandidateQueueMaintenance(ctx context.Context, stateRoot string) (uint64, error) {
	return requestPrivateQueueMaintenanceScope(ctx, stateRoot, false)
}

func requestPrivateQueueMaintenanceScope(ctx context.Context, stateRoot string, full bool) (uint64, error) {
	var requested uint64
	err := withPrivateQueueMaintenanceState(ctx, stateRoot, func(base string, record maintenancewake.Record) error {
		if err := record.Request(full); err != nil {
			return err
		}
		requested = record.Requested
		return maintenancewake.Write(base, record)
	})
	return requested, err
}

// RequestPrivateQueueMaintenance durably records optional cleanup work before
// a callback attempts to bind the current private supervisor. A failed bind or
// crashed maintenance owner therefore cannot consume the only wake-up signal.
func RequestPrivateQueueMaintenance(ctx context.Context, stateRoot string) error {
	_, err := requestPrivateQueueMaintenance(ctx, stateRoot)
	return err
}

// RequestPrivateCandidateQueueMaintenance records cleanup work bounded to
// rows with durable terminal-event candidates. A later full recovery request
// dominates it.
func RequestPrivateCandidateQueueMaintenance(ctx context.Context, stateRoot string) error {
	_, err := requestPrivateCandidateQueueMaintenance(ctx, stateRoot)
	return err
}

// PrivateQueueMaintenanceRetryNeeded is an unlocked durable-work hint. Atomic
// record replacement makes each read coherent; only the election lock proves
// that a live owner exists. An unattempted or interrupted generation remains
// pending. A completed failed attempt requires a later wake before it
// is retried, which prevents an elected owner from spinning on one failure.
func PrivateQueueMaintenanceRetryNeeded(stateRoot string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), DefaultObservationTimeout)
	defer cancel()
	return PrivateQueueMaintenanceRetryNeededContext(ctx, stateRoot)
}

// PrivateQueueMaintenanceRetryNeededContext is the bounded-context form used
// by callers that already own an observation lifetime.
func PrivateQueueMaintenanceRetryNeededContext(ctx context.Context, stateRoot string) (bool, error) {
	if ctx == nil {
		return false, context.Canceled
	}
	base, err := eventstore.ExistingBase(stateRoot)
	if err != nil {
		return false, err
	}
	record, err := maintenancewake.Read(base)
	if err != nil {
		return false, err
	}
	if record.Pending() {
		return true, nil
	}
	return privateTerminalEventWakePending(ctx, stateRoot)
}

// WaitForPrivateQueueMaintenanceIdle waits for the current elected owner, if
// any, to release the per-root maintenance election. It never consumes a wake
// or runs cleanup; callers that need durable completion must first observe the
// requested generation as attempted.
func WaitForPrivateQueueMaintenanceIdle(ctx context.Context, stateRoot string) error {
	if ctx == nil {
		return context.Canceled
	}
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return protocol.ErrConfiguration
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	present, err := provision.LockFilePresent(base, privateQueueMaintenanceLockName)
	if err != nil || !present {
		return err
	}
	return withPrivateQueueMaintenance(ctx, stateRoot, func() error { return nil })
}

// settlePrivateQueueMaintenanceWake gives callbacks in one completion burst a
// short bounded window to publish wake generations before the elected owner
// captures their latest value and snapshots the queue. The durable attempted
// watermark provides the correctness boundary; this wait only avoids
// control-plane scan fan-out.
func settlePrivateQueueMaintenanceWake(ctx context.Context, stateRoot string) error {
	previous, err := readPrivateQueueMaintenanceWake(ctx, stateRoot)
	if err != nil {
		return err
	}
	for range privateQueueMaintenanceSettlePolls {
		timer := time.NewTimer(privateQueueSettlementPoll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		current, readErr := readPrivateQueueMaintenanceWake(ctx, stateRoot)
		if readErr != nil {
			return readErr
		}
		if current == previous {
			return nil
		}
		previous = current
	}
	return nil
}

func readPrivateQueueMaintenanceWake(ctx context.Context, stateRoot string) (maintenancewake.Wake, error) {
	var wake maintenancewake.Wake
	err := withPrivateQueueMaintenanceState(ctx, stateRoot, func(_ string, record maintenancewake.Record) error {
		wake = record.Wake()
		return nil
	})
	return wake, err
}

func beginPrivateQueueMaintenancePass(ctx context.Context, stateRoot string, force bool) (uint64, bool, bool, error) {
	var target uint64
	full := force
	run := false
	err := withPrivateQueueMaintenanceState(ctx, stateRoot, func(_ string, record maintenancewake.Record) error {
		eventPending, eventErr := privateTerminalEventWakePending(ctx, stateRoot)
		if eventErr != nil {
			return eventErr
		}
		target, full, run = record.Begin(force, eventPending)
		return nil
	})
	return target, full, run, err
}

func finishPrivateQueueMaintenancePass(ctx context.Context, stateRoot string, target uint64, full, succeeded bool) (bool, error) {
	pending := false
	err := withPrivateQueueMaintenanceState(ctx, stateRoot, func(base string, record maintenancewake.Record) error {
		pending = record.Finish(target, full, succeeded)
		return maintenancewake.Write(base, record)
	})
	return pending, err
}

func withPrivateQueueMaintenanceState(ctx context.Context, stateRoot string, callback func(string, maintenancewake.Record) error) error {
	if ctx == nil {
		return context.Canceled
	}
	if callback == nil || !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return protocol.ErrConfiguration
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := provision.LockFile(base, privateQueueMaintenanceStateLockName); err != nil {
		return err
	}
	return withPublishedPrivateLock(ctx, stateRoot, privateQueueMaintenanceStateLockName, unix.LOCK_EX, func() error {
		record, err := maintenancewake.Read(base)
		if err != nil {
			return err
		}
		return callback(base, record)
	})
}
