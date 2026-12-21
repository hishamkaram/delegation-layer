// Package migrationtarget prepares the selected supervisor pair under the caller’s bootstrap lock.
package migrationtarget

import (
	"context"
	"errors"
	"path/filepath"

	targetselection "github.com/hishamkaram/delegation-layer/internal/app/migrationtarget/selection"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// PrepareInspectionWithLock prepares the private target of
// the inspection migration of head, which the caller proved as the current
// group head under the bootstrap lock.
func PrepareInspectionWithLock(ctx context.Context, store *taskdir.Store, head grouprecord.GroupRequestRecord, lookup installation.ExecutableLookup, options pueue.Options) (*pueue.Client, error) {
	pending, err := generationhistory.Pending(store.Root)
	if err != nil {
		return nil, err
	}
	proposals, err := inspectiongroup.ProveGroupMigrationSuccessorsOf(ctx, store, head)
	if err != nil {
		return nil, err
	}
	if len(proposals) == 0 {
		return PrepareCurrentWithLock(ctx, store.Root, lookup, options)
	}
	var recorded supervisorref.SupervisorRef
	if pending {
		recorded, err = targetselection.PendingWithLock(store.Root, proposals)
		if err != nil {
			return nil, err
		}
		retarget, precheckErr := retargetUnavailableInspectionSuccessor(store.Root, recorded)
		if precheckErr != nil {
			return nil, precheckErr
		}
		if retarget {
			client, prepareErr := PrepareCurrentWithLock(ctx, store.Root, lookup, options)
			if prepareErr != nil {
				return nil, recordedTransitionPending(prepareErr)
			}
			return client, nil
		}
	} else {
		var selection targetselection.Selection
		recorded, selection, err = targetselection.BeforeJournalWithLock(ctx, store, proposals)
		if err != nil {
			return nil, err
		}
		if selection == targetselection.Undecided {
			return PrepareCurrentWithLock(ctx, store.Root, lookup, options)
		}
	}
	client, err := pueue.PrepareRecordedPrivateMigrationWithLock(ctx, store.Root, recorded, options)
	if err != nil {
		return nil, recordedTransitionPending(err)
	}
	return client, nil
}

// recordedTransitionPending reports a recorded private transition that could
// not be prepared as pending migration. A failed durability proof is not
// one: a retry repeats the proof, so it keeps its own class.
func recordedTransitionPending(err error) error {
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return err
	}
	return &recoveryfault.PrivateRecoveryError{ReasonCode: "transition_pending", Err: errors.Join(err, queueprotocol.ErrPrivateSupervisorMigrationRequired)}
}

func retargetUnavailableInspectionSuccessor(root string, recorded supervisorref.SupervisorRef) (bool, error) {
	missing, err := pueue.PrivateSupervisorPairMissing(recorded)
	if err != nil || !missing {
		return false, err
	}
	return pueue.PrivateMigrationRetargetableWithLock(root)
}

func PrepareCurrentWithLock(ctx context.Context, root string, lookup installation.ExecutableLookup, options pueue.Options) (*pueue.Client, error) {
	clientExecutable, daemonExecutable, err := Pair(lookup)
	if err != nil {
		return nil, err
	}
	return pueue.PreparePrivateForMigrationWithLock(ctx, clientExecutable, daemonExecutable, root, options)
}

// The accepted context owns resident selection. Its pair is derived from the
// selected installed client; no mutable state inventory or program copy is read.
// Ordinary CLI migration retains its current-installation selection policy.
func Pair(lookup installation.ExecutableLookup) (string, string, error) {
	accepted := lookup.AcceptedBootstrapPair
	if accepted == (installation.BootstrapPair{}) {
		return installation.ResolvePrivateSupervisorExecutables(lookup)
	}
	for _, path := range []string{accepted.Client, accepted.Daemon} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return "", "", queueprotocol.ErrConfiguration
		}
	}
	return accepted.Client, accepted.Daemon, nil
}

// PrepareHandoffWithLock keeps the published private generation
// authoritative across a handoff retry, even when a newer pair has been staged.
// The caller holds the root bootstrap lock.
func PrepareHandoffWithLock(ctx context.Context, root string, lookup installation.ExecutableLookup, options pueue.Options) (*pueue.Client, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	supervisor, found, err := pueue.PreparePublishedPrivateWithLock(ctx, root, options)
	if err != nil || found {
		return supervisor, err
	}
	return PrepareCurrentWithLock(ctx, root, lookup, options)
}
