package generationphase

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func (facts Facts) InspectionReady(published supervisorref.SupervisorRef) (bool, error) {
	// Canonical Complete may short-circuit on a valid alias or pending phase.
	// Independent read/validation faults must survive that noncandidate result.
	if err := facts.InspectionReadFaults(); err != nil {
		return false, err
	}
	if facts.RuntimeRestartPending || facts.AliasPublishing {
		return false, nil
	}
	return facts.Complete(published, false)
}

func (facts Facts) CheckReadyCurrent(bootstrap bootstraprecord.Record, bootstrapFound bool, publication identityrecord.Publication, publishing bool, observed upgradestate.PrivateUpgradeObservation, latest migration.Record) error {
	if latest.UpgradeGeneration.OperationID != observed.OperationID || readyCurrentCompetingAuthority(facts, bootstrap, bootstrapFound) {
		return upgradestate.ErrPrivateUpgradeOperation
	}
	if !facts.PublishedFound || facts.Published != observed.Target || publishing && publication.Binding != observed.Target {
		return protocol.ErrBinding
	}
	if !publishing {
		complete, err := facts.Complete(observed.Target, false)
		if err != nil || !complete {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
	}
	return nil
}

func readyCurrentCompetingAuthority(facts Facts, bootstrap bootstraprecord.Record, bootstrapFound bool) bool {
	return facts.Drain != nil || facts.RuntimeRestartPending || facts.MigrationPresent || facts.AliasPresent || facts.AliasPublishing || bootstrapFound && bootstrap.RuntimeRestart == nil
}

func (facts Facts) InspectionReadFaults() error {
	return errors.Join(facts.PublishedErr, facts.IdentityErr, facts.MigrationErr, facts.AliasErr, facts.AliasPublicationErr, facts.TransitionErr, facts.IdentityPublicationReadErr)
}
