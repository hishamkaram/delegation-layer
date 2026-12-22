package generationphase

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// The migration owner writes these records under the EX bootstrap lock.
// Readers retain the SH generation lease for the entire decision and probe.
// Alias validity is separate: generic retirement deliberately ignores it only
// after its own validation and history guards, including orphan recovery.
type Facts struct {
	Published           supervisorref.SupervisorRef
	PublishedFound      bool
	PublishedErr        error
	Identity            migration.DaemonIdentity
	IdentityFound       bool
	IdentityErr         error
	Migration           migration.Record
	MigrationPresent    bool
	MigrationErr        error
	Alias               recoverybinding.Alias
	AliasPresent        bool
	AliasErr            error
	AliasPublishing     bool
	AliasPublicationErr error
	Settled             bool
	TransitionErr       error
	// Raw read owner; transitionErr retains its existing derived priority.
	IdentityPublicationReadErr error
	RuntimeRestartPending      bool
	Drain                      *drainrecord.Record
}

// The pure generation decision over privateGenerationFacts. The facts are
// loaded once under the caller's generation lease; these methods read them
// only and perform no I/O.
type Phase uint8

const (
	Unavailable Phase = iota
	Observable
	Complete
)

func (facts Facts) PublishedReady(binding supervisorref.SupervisorRef) (bool, error) {
	if !facts.Settled || facts.TransitionErr != nil {
		return false, facts.TransitionErr
	}
	if facts.IdentityErr != nil || !facts.IdentityFound {
		return false, facts.IdentityErr
	}
	if !migration.MatchesBinding(facts.Identity, binding) {
		return false, nil
	}
	return facts.PublishedFound && supervisorref.SameSupervisorIdentity(facts.Published, binding), facts.PublishedErr
}

// runtimeRefused is an early positive-mismatch observation, not admission
// authority. Required read faults survive even when a missing or unsettled
// dependency prevents publishedReady from reaching them. Alias/migration
// policy remains with its existing retirement and submission owners.
func (facts Facts) RuntimeRefused(runtime supervisorref.SupervisorRef) (bool, error) {
	if err := errors.Join(facts.PublishedErr, facts.IdentityErr, facts.TransitionErr, facts.IdentityPublicationReadErr); err != nil {
		return false, err
	}
	if facts.RuntimeRestartPending {
		return false, restartstate.ErrPrivateRuntimeRestartPending
	}
	if facts.Drain != nil {
		return false, upgradestate.ErrPrivateUpgradePending
	}
	ready, err := facts.PublishedReady(facts.Published)
	if err != nil {
		return false, err
	}
	if ready {
		return !supervisorref.SameSupervisorIdentity(facts.Published, runtime), nil
	}
	return facts.Settled && facts.IdentityFound && facts.PublishedFound, nil
}

func (facts Facts) Complete(binding supervisorref.SupervisorRef, allowRecoveryAlias bool) (bool, error) {
	if facts.Drain != nil {
		return false, prooferr.Classify(upgradestate.ErrPrivateUpgradePending, facts.MigrationErr, facts.AliasErr, facts.PublishedErr, facts.IdentityErr, facts.TransitionErr, facts.IdentityPublicationReadErr)
	}
	if facts.RuntimeRestartPending {
		return false, prooferr.Classify(restartstate.ErrPrivateRuntimeRestartPending, facts.MigrationErr, facts.AliasErr,
			facts.PublishedErr, facts.IdentityErr, facts.TransitionErr, facts.IdentityPublicationReadErr)
	}
	if facts.MigrationErr != nil || facts.MigrationPresent {
		return false, facts.MigrationErr
	}
	if unfinished, err := facts.RecoveryAliasUnfinished(); !allowRecoveryAlias && unfinished {
		return false, err
	}
	return facts.PublishedReady(binding)
}

// recoveryAliasUnfinished reports a legacy recovery alias that is present,
// partly published or partly removed, or whose files cannot be read. Only
// alias retirement, which owns that recovery, may look past one.
func (f Facts) RecoveryAliasUnfinished() (bool, error) {
	unfinished := f.AliasErr != nil || f.AliasPresent || f.AliasPublicationErr != nil || f.AliasPublishing
	return unfinished, errors.Join(f.AliasErr, f.AliasPublicationErr)
}

// privateGenerationPurpose names the consumer of a generation decision.
// Saved-row reads and exact upgrade control may observe a draining predecessor;
// that exception grants no completed-generation or admission authority.
type Purpose uint8

const (
	// privateGenerationGeneral serves probes, successor resolution, migration
	// and alias retirement: the alias must hold the saved config's raw bytes.
	General Purpose = iota
	// privateGenerationTaskRead serves only the read of saved task rows under
	// the generation lease. An alias whose own bytes resolve to the saved
	// effective config is equivalent for that read. It grants no submission,
	// repair, cleanup or retirement authority.
	TaskRead
	// Exact cancellation keeps its original permit and numeric identity lease.
	UpgradeControl
)

func (facts Facts) Phase(binding supervisorref.SupervisorRef) (Phase, error) {
	return facts.PhaseFor(binding, General)
}

func (facts Facts) PhaseFor(binding supervisorref.SupervisorRef, purpose Purpose) (Phase, error) {
	if facts.Drain != nil {
		if purpose == General {
			return Unavailable, upgradestate.ErrPrivateUpgradePending
		}
		return facts.UpgradePredecessorPhase(binding, purpose)
	}
	if facts.MigrationErr != nil {
		return Unavailable, facts.MigrationErr
	}
	ready, err := facts.PublishedReady(binding)
	if err != nil || !ready || !generationref.Matches(facts.Published, binding) {
		return Unavailable, err
	}
	if facts.MigrationPresent && (!migration.Prepared(facts.Migration) || !migration.MatchesBinding(facts.Migration.Legacy, binding)) {
		return Unavailable, nil
	}
	aliasMatches, aliasErr := facts.observableAliasMatches(binding, purpose)
	if aliasErr != nil || !aliasMatches {
		return Unavailable, aliasErr
	}
	if facts.MigrationPresent || facts.AliasPresent {
		return Observable, nil
	}
	return Complete, nil
}

func (facts Facts) observableAliasMatches(binding supervisorref.SupervisorRef, purpose Purpose) (bool, error) {
	if facts.AliasErr != nil || facts.AliasPublicationErr != nil || facts.AliasPublishing {
		return false, errors.Join(facts.AliasErr, facts.AliasPublicationErr)
	}
	if !facts.AliasPresent {
		return true, nil
	}
	if purpose == TaskRead || purpose == UpgradeControl {
		return facts.Alias.Matches(binding), nil
	}
	return supervisorref.SameSupervisorIdentity(facts.Alias.Record.Supervisor, binding) && facts.Alias.Record.ConfigSHA256 == binding.ConfigDigest, nil
}

func (facts Facts) UpgradePredecessorPhase(binding supervisorref.SupervisorRef, purpose Purpose) (Phase, error) {
	if err := facts.CheckUpgradePredecessor(binding); err != nil {
		return Unavailable, err
	}
	matched, err := facts.observableAliasMatches(binding, purpose)
	if err != nil || !matched {
		return Unavailable, err
	}
	return Observable, nil
}

// CheckUpgradePredecessor checks the generation, not the recovery alias.
// Interrupted retirement must authenticate the remaining alias files separately.
func (facts Facts) CheckUpgradePredecessor(binding supervisorref.SupervisorRef) error {
	if err := errors.Join(facts.MigrationErr, facts.PublishedErr, facts.IdentityErr, facts.TransitionErr, facts.IdentityPublicationReadErr); err != nil {
		return err
	}
	if facts.Drain == nil || !facts.PublishedFound || !facts.IdentityFound || facts.Drain.Predecessor != facts.Published ||
		!generationref.Matches(binding, facts.Published) || !migration.MatchesBinding(facts.Identity, binding) {
		return upgradestate.ErrPrivateUpgradePending
	}
	if facts.MigrationPresent && !migration.Prepared(facts.Migration) {
		return upgradestate.ErrPrivateUpgradePending
	}
	return nil
}

func (facts Facts) ProbeBinding(required Phase, purpose Purpose) (supervisorref.SupervisorRef, bool, error) {
	if facts.PublishedErr != nil || !facts.PublishedFound {
		return supervisorref.SupervisorRef{}, false, facts.PublishedErr
	}
	if required == Complete {
		complete, completeErr := facts.Complete(facts.Published, false)
		return facts.Published, complete, completeErr
	}
	phase, err := facts.PhaseFor(facts.Published, purpose)
	return facts.Published, phase >= required, err
}
