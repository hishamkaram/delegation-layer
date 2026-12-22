package reselection

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/upgradepair"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// This decision performs canonical reads only. Probes and root-wide queue
// authorization remain outside the resident's non-reentrant commit guard.
func Eligible(root string, drain drainrecord.Record, authenticate func(aliasPresent bool) error) (bool, error) {
	missing, err := upgradepair.Missing(drain.SelectedPair)
	if err != nil || !missing {
		return false, err
	}
	if drain.Phase != upgradestate.UpgradeAuthorized || drain.MigrationReference != (drainrecord.OperationRef{}) {
		return false, protocol.ErrBinding
	}
	facts, err := LoadFacts(root, drain)
	if err != nil {
		return false, err
	}
	if err = CheckNoHistory(root, drain); err != nil {
		return false, err
	}
	if err = authenticate(facts.AliasPresent); err != nil {
		return false, err
	}
	return true, nil
}

func CheckNoHistory(root string, drain drainrecord.Record) error {
	history, _, err := migrationhistory.Read(filepath.Join(root, privatepath.SupervisorDirectory))
	if err != nil {
		return err
	}
	for _, record := range history.Migrations {
		if record.UpgradeGeneration.OperationID == drain.OperationID {
			return protocol.ErrBinding
		}
	}
	return nil
}

// LoadFacts verifies the exact drain and published predecessor before
// either a cold start or a change of the selected installation.
func LoadFacts(root string, drain drainrecord.Record) (generationphase.Facts, error) {
	facts, err := generationfacts.Load(root)
	if err != nil {
		return facts, err
	}
	if facts.MigrationPresent || facts.MigrationErr != nil || facts.Drain == nil || *facts.Drain != drain || facts.Published != drain.Predecessor {
		return facts, prooferr.Classify(protocol.ErrBinding, facts.MigrationErr, facts.PublishedErr)
	}
	phase, err := facts.PhaseFor(drain.Predecessor, generationphase.UpgradeControl)
	if err != nil || phase != generationphase.Observable {
		return facts, prooferr.Classify(protocol.ErrBinding, err)
	}
	if _, publishing, publicationErr := identityrecord.ReadPublication(root); publicationErr != nil || publishing {
		return facts, prooferr.Classify(protocol.ErrBinding, publicationErr)
	}
	return facts, nil
}
