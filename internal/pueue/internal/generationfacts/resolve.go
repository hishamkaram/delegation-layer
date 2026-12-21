package generationfacts

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Alias retirement alone may ignore alias state, including partially removed
// artifacts. Its remover still owns record validation and completed history.
func Complete(stateRoot string, binding supervisorref.SupervisorRef, allowRecoveryAlias bool) (bool, error) {
	if !supervisorroot.IsPrivateConfig(stateRoot, binding.ConfigPath) {
		return false, protocol.ErrConfiguration
	}
	facts, err := Load(stateRoot)
	if err != nil {
		return false, err
	}
	return facts.Complete(binding, allowRecoveryAlias)
}

// Resolve is the one successor decision;
// UpgradeControl may observe an exact draining predecessor through completed
// history. General and TaskRead retain their completed-generation policies.
func Resolve(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef, purpose generationphase.Purpose) (supervisorref.SupervisorRef, bool, error) {
	if ctx == nil {
		return supervisorref.SupervisorRef{}, false, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return supervisorref.SupervisorRef{}, false, err
	}
	if !supervisorroot.IsPrivateConfig(stateRoot, saved.ConfigPath) {
		return supervisorref.SupervisorRef{}, false, protocol.ErrConfiguration
	}
	if err := generationref.Validate(saved); err != nil {
		return supervisorref.SupervisorRef{}, false, err
	}
	facts, err := Load(stateRoot)
	if err != nil {
		return supervisorref.SupervisorRef{}, false, err
	}
	if facts.PublishedErr != nil || !facts.PublishedFound {
		return supervisorref.SupervisorRef{}, false, facts.PublishedErr
	}
	current := facts.Published
	if supervisorref.SameSupervisorIdentity(saved, current) {
		return resolveObservablePrivateGeneration(ctx, current, facts, purpose)
	}
	if purpose == generationphase.UpgradeControl && facts.Drain != nil {
		return resolveUpgradePredecessorHistory(ctx, stateRoot, saved, current, facts)
	}
	complete, err := facts.Complete(current, false)
	if err != nil {
		return supervisorref.SupervisorRef{}, false, err
	}
	if !complete {
		return supervisorref.SupervisorRef{}, false, protocol.ErrPrivateSupervisorMigrationRequired
	}
	connected, err := migrationhistory.Connected(ctx, stateRoot, saved, current)
	if err != nil || !connected {
		return supervisorref.SupervisorRef{}, false, err
	}
	return resolvedPrivateGeneration(ctx, current)
}

// resolvedPrivateGeneration is the one positive return of the successor
// resolvers: a generation is reported found only while the caller's context
// still stands, never beside its cancellation.
func resolvedPrivateGeneration(ctx context.Context, current supervisorref.SupervisorRef) (supervisorref.SupervisorRef, bool, error) {
	if err := ctx.Err(); err != nil {
		return supervisorref.SupervisorRef{}, false, err
	}
	return current, true, nil
}

func resolveUpgradePredecessorHistory(ctx context.Context, root string, saved, current supervisorref.SupervisorRef, facts generationphase.Facts) (supervisorref.SupervisorRef, bool, error) {
	phase, err := facts.UpgradePredecessorPhase(current, generationphase.UpgradeControl)
	if err != nil || phase < generationphase.Observable {
		return supervisorref.SupervisorRef{}, false, err
	}
	connected, err := migrationhistory.Connected(ctx, root, saved, current)
	if err != nil || !connected {
		return supervisorref.SupervisorRef{}, false, err
	}
	return resolvedPrivateGeneration(ctx, current)
}

func resolveObservablePrivateGeneration(ctx context.Context, current supervisorref.SupervisorRef, facts generationphase.Facts, purpose generationphase.Purpose) (supervisorref.SupervisorRef, bool, error) {
	phase, phaseErr := facts.PhaseFor(current, purpose)
	if phaseErr != nil {
		return supervisorref.SupervisorRef{}, false, phaseErr
	}
	if phase < generationphase.Observable {
		return supervisorref.SupervisorRef{}, false, protocol.ErrPrivateSupervisorMigrationRequired
	}
	return resolvedPrivateGeneration(ctx, current)
}
