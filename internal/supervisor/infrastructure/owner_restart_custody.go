package infrastructure

import (
	"context"
	"errors"
	"os"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task"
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
func (w *daemonWaitOwner) RequireRuntimeRestartCustody(ctx context.Context, root string, expected lifetime.ProcessRef) (qualified bool, resultErr error) {
	err := w.RequireDaemonWaitCustody(ctx, root, expected)
	if err == nil || !pureDaemonWaitCustody(err) {
		return false, err
	}
	released, err := w.releasedHistoricalResidents(ctx)
	if err != nil {
		return false, err
	}
	if released == 0 {
		return false, ErrDaemonWaitCustody
	}
	return true, w.requireServing(ctx)
}

// RequireRuntimeRestartHistoricalClosure reports whether every same-boot
// historical resident before this one has exited. A live one returns the
// tagged historical pending error; closure is never inferred from release.
func (w *daemonWaitOwner) RequireRuntimeRestartHistoricalClosure(ctx context.Context, root string) error {
	if w == nil || ctx == nil {
		return os.ErrInvalid
	}
	if root != w.origin.Root() {
		return ErrIdentity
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
		return 0, ErrDaemonWaitCustody
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.closed || entry.journal == nil {
		return 0, os.ErrClosed
	}
	current, err := ReferenceStartup(entry.operation.Intent())
	if err != nil {
		return 0, err
	}
	released := 0
	err = entry.journal.withHistoricalRecords(ctx, func(reader ownerRecordReader, pin taskdir.RootPin) error {
		return observeHistoricalCustodians(ctx, entry.journal, reader, pin, current, func(evidence settlementEvidence, settlement startupSettlement, bootID string) error {
			if releaseErr := requireServingReleased(evidence, settlement, bootID); releaseErr != nil {
				return releaseErr
			}
			released++
			return nil
		})
	})
	return released, err
}

// requireServingReleased accepts a live predecessor only with its own
// validated serving-release fence. Any other live predecessor contradicts its
// settlement and fails closed instead of becoming a refusal.
func requireServingReleased(evidence settlementEvidence, settlement startupSettlement, bootID string) error {
	if err := evidence.reobserve(settlement, bootID); err != nil {
		return err
	}
	if settlement.Reason != settlementServingReleased {
		return errors.Join(task.ErrEvidenceFault, ErrIdentity)
	}
	return nil
}

// Only the exact sentinel leaf, as the host's wire classifier compares it,
// qualifies; an Is alias or a joined fault keeps the original failure.
func pureDaemonWaitCustody(err error) bool {
	expected := reflect.ValueOf(ErrDaemonWaitCustody)
	return task.AllErrorCauses(err, func(cause error) bool {
		value := reflect.ValueOf(cause)
		return value.IsValid() && value.Comparable() && value.Type() == expected.Type() && value.Equal(expected)
	})
}
