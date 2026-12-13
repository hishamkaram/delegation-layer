package infrastructure

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// StageLaunchContext publishes immutable, content-addressed request data in the
// target root. The caller retains the Store and its admission/root boundary.
// This grants no birth, lifecycle or daemon authority. A returned reference is
// preserved alongside a Close fault; callers must retain that fault too.
func StageLaunchContext(ctx context.Context, store *taskdir.Store, selected LaunchContext) (LaunchContextReference, error) {
	staged, err := stageLaunchContext(ctx, store, selected)
	return staged.reference, err
}

// StagedLaunchContext proves that this process completed StageLaunchContext
// for one exact root pin and context digest: every record publication,
// including its durability barrier, and the journal close succeeded. Only this
// package mints it, and only on complete success. It grants no birth, lifecycle
// or daemon authority.
type StagedLaunchContext struct {
	reference LaunchContextReference
	pin       taskdir.RootPin
}

// StageLaunchContextForEstablishment stages like StageLaunchContext and, only
// when staging and the journal close both succeed, returns the proof an
// outside establishment uses instead of publishing the same records again.
func StageLaunchContextForEstablishment(ctx context.Context, store *taskdir.Store, selected LaunchContext) (StagedLaunchContext, error) {
	staged, err := stageLaunchContext(ctx, store, selected)
	if err != nil {
		return StagedLaunchContext{}, err
	}
	return staged, nil
}

// Reference returns the staged context's content reference.
func (s StagedLaunchContext) Reference() LaunchContextReference { return s.reference }

// covers reports whether the proof was minted for this exact journal root and
// selected context. An absent or mismatched proof never implies presence.
func (s StagedLaunchContext) covers(pin taskdir.RootPin, selected LaunchContext) bool {
	if s.reference.Validate() != nil || !s.pin.Equal(pin) {
		return false
	}
	return s.reference.ValidateContext(selected, pin.Root(), pin.RootID()) == nil
}

func stageLaunchContext(ctx context.Context, store *taskdir.Store, selected LaunchContext) (staged StagedLaunchContext, resultErr error) {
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
