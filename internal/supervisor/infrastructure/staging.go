package infrastructure

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contextstage"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// StageLaunchContext publishes immutable, content-addressed request data in the
// target root. The caller retains the Store and its admission/root boundary.
// This grants no birth, lifecycle or daemon authority. A failed publication
// returns no reference. A returned reference is preserved alongside a Close
// fault; callers must retain that fault too.
func StageLaunchContext(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (infralaunch.LaunchContextReference, error) {
	staged, err := stageLaunchContext(ctx, store, selected)
	return staged.reference, err
}

// StagedLaunchContext proves that this process completed StageLaunchContext
// for one exact root pin and context digest: every record publication,
// including its durability barrier, and the journal close succeeded. Only this
// package mints it, and only on complete success. It grants no birth, lifecycle
// or daemon authority.
type StagedLaunchContext struct {
	reference infralaunch.LaunchContextReference
	pin       taskdir.RootPin
}

// StageLaunchContextForEstablishment stages like StageLaunchContext and, only
// when staging and the journal close both succeed, returns the proof an
// outside establishment uses instead of publishing the same records again.
func StageLaunchContextForEstablishment(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (StagedLaunchContext, error) {
	staged, err := stageLaunchContext(ctx, store, selected)
	if err != nil {
		return StagedLaunchContext{}, err
	}
	return staged, nil
}

// Reference returns the staged context's content reference.
func (s StagedLaunchContext) Reference() infralaunch.LaunchContextReference { return s.reference }

// covers reports whether the proof was minted for this exact journal root and
// selected context. An absent or mismatched proof never implies presence.
func (s StagedLaunchContext) covers(pin taskdir.RootPin, selected infralaunch.LaunchContext) bool {
	if s.reference.Validate() != nil || !s.pin.Equal(pin) {
		return false
	}
	return s.reference.ValidateContext(selected, pin.Root(), pin.RootID()) == nil
}

func stageLaunchContext(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (staged StagedLaunchContext, resultErr error) {
	if ctx == nil || store == nil {
		return StagedLaunchContext{}, os.ErrInvalid
	}
	journal, err := openIntentJournal(ctx, store, true)
	if err != nil {
		return StagedLaunchContext{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	staged.pin = journal.pin
	staged.reference, _, resultErr = journal.stageContext(ctx, selected.Clone())
	return staged, resultErr
}

// stageContext publishes bounded immutable chunks tail first and the manifest last.
// Partial chunks are inert content, retained until root disposal. This operation
// borrows no instance lease and never owns native launch or lifecycle policy.
// The reference is returned only after the manifest publication succeeds.
func (j *intentJournal) stageContext(ctx context.Context, record infralaunch.LaunchContext) (infralaunch.LaunchContextReference, bool, error) {
	record = record.Clone()
	var reference infralaunch.LaunchContextReference
	var created bool
	err := j.withOpen(ctx, func() error {
		if err := j.checkRoot(ctx); err != nil {
			return err
		}
		var err error
		reference, created, err = contextstage.Publish(record, j.pin,
			func(name string, chunk infralaunch.Chunk) error {
				_, chunkErr := publishContextRecord(ctx, j, name, chunk)
				return chunkErr
			},
			func(name string, manifest infralaunch.Manifest) (bool, error) {
				return publishContextRecord(ctx, j, name, manifest)
			})
		return err
	})
	if err != nil {
		return infralaunch.LaunchContextReference{}, false, err
	}
	return reference, created, nil
}

func publishContextRecord[T infralaunch.Chunk | infralaunch.Manifest](ctx context.Context, journal *intentJournal, name string, record T) (bool, error) {
	if err := journal.checkRoot(ctx); err != nil {
		return false, err
	}
	created, err := lockedValue(ctx, journal, func(tx *taskdir.ControlTransaction) (bool, error) {
		if err := journal.checkRoot(ctx); err != nil {
			return false, err
		}
		return tx.Put(name, record)
	})
	if err != nil {
		return false, err
	}
	if err = journal.checkRoot(ctx); err != nil {
		return false, err
	}
	return created, nil
}

func (j *intentJournal) readContext(ctx context.Context, reference infralaunch.LaunchContextReference) (record infralaunch.LaunchContext, resultErr error) {
	resultErr = j.withOpen(ctx, func() error {
		if err := j.checkRoot(ctx); err != nil {
			return err
		}
		// The caller launches from this context, so its records are proven.
		var err error
		record, err = lockedValue(ctx, j, func(tx *taskdir.ControlTransaction) (infralaunch.LaunchContext, error) {
			return transactionread.Borrow(tx).LaunchContext(ctx, reference, j.pin)
		})
		if err != nil {
			return err
		}
		return j.checkRoot(ctx)
	})
	if resultErr != nil {
		return infralaunch.LaunchContext{}, resultErr
	}
	return record, nil
}
