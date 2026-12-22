package drainrecord

import (
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type Pair struct {
	ClientExecutable string `json:"client_executable"`
	DaemonExecutable string `json:"daemon_executable"`
}

type OperationRef struct {
	OperationID upgradestate.UpgradeOperationID `json:"operation_id"`
}

// Drain owns OP, authorization and installation selection. Migration owns
// native progress and validates its derived target against SelectedPair.
// All writers hold the actual bootstrap EX and resident commit guard.
type Record struct {
	Root                    migration.UpgradeRoot           `json:"root"`
	Predecessor             supervisorref.SupervisorRef     `json:"predecessor"`
	OperationID             upgradestate.UpgradeOperationID `json:"operation_id"`
	Mode                    upgradestate.UpgradeMode        `json:"mode"`
	Phase                   upgradestate.UpgradePhase       `json:"phase"`
	CompletionAuthorization OperationRef                    `json:"completion_authorization,omitzero"`
	SelectedPair            Pair                            `json:"selected_pair,omitzero"`
	MigrationReference      OperationRef                    `json:"migration_reference,omitzero"`
	PredecessorStart        PredecessorStart                `json:"predecessor_start,omitzero"`
	RetiringAlias           bool                            `json:"retiring_alias,omitempty"`
	Coordinated             bool                            `json:"coordinated,omitempty"`
}

func (record Record) Observation() upgradestate.PrivateUpgradeObservation {
	return upgradestate.PrivateUpgradeObservation{OperationID: record.OperationID, Mode: record.Mode, Phase: record.Phase, Predecessor: record.Predecessor, Coordinated: record.Coordinated}
}

func (record Record) RequireOwner(verified upgradestate.UpgradeOperationID) error {
	if record.Coordinated && verified != record.OperationID || !record.Coordinated && verified != "" {
		return upgradestate.ErrPrivateUpgradeOperation
	}
	return nil
}

func Validate(root string, record Record) error {
	if record.Root.Path != root {
		return protocol.ErrBinding
	}
	if err := migration.ValidateUpgradeSubject(record.Root, record.Predecessor, record.OperationID, record.Mode); err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	if err := record.PredecessorStart.validate(); err != nil {
		return err
	}
	return record.validatePhase()
}

func (record Record) validatePhase() error {
	if record.Phase != upgradestate.UpgradeDraining && record.PredecessorStart.Accepted() && record.PredecessorStart.PID == 0 {
		return protocol.ErrBinding
	}
	if record.Coordinated && record.Mode != upgradestate.UpgradeOperationRequired {
		return protocol.ErrBinding
	}
	if record.RetiringAlias && record.Phase != upgradestate.UpgradeAbandoning {
		return protocol.ErrBinding
	}
	switch record.Phase {
	case upgradestate.UpgradeDraining, upgradestate.UpgradeAwaitingInstallation, upgradestate.UpgradeAbandoning:
		if record.Phase != upgradestate.UpgradeDraining && record.Mode != upgradestate.UpgradeOperationRequired {
			return protocol.ErrBinding
		}
		if record.CompletionAuthorization != (OperationRef{}) || record.SelectedPair != (Pair{}) || record.MigrationReference != (OperationRef{}) {
			return protocol.ErrBinding
		}
		return nil
	case upgradestate.UpgradeAuthorized, upgradestate.UpgradeMigrating:
		return validateAuthorizedPrivateUpgrade(record)
	default:
		return protocol.ErrBinding
	}
}

func validateAuthorizedPrivateUpgrade(record Record) error {
	ref := OperationRef{OperationID: record.OperationID}
	if record.Mode == upgradestate.UpgradeOperationRequired && record.CompletionAuthorization != ref || record.Mode == upgradestate.UpgradeReactive && record.CompletionAuthorization != (OperationRef{}) {
		return protocol.ErrBinding
	}
	if record.SelectedPair != (Pair{}) {
		for _, path := range []string{record.SelectedPair.ClientExecutable, record.SelectedPair.DaemonExecutable} {
			if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
				return protocol.ErrBinding
			}
		}
	}
	if record.Phase == upgradestate.UpgradeMigrating {
		if record.MigrationReference != ref || record.SelectedPair == (Pair{}) {
			return protocol.ErrBinding
		}
	} else if record.MigrationReference != (OperationRef{}) {
		return protocol.ErrBinding
	}
	return nil
}

func ValidateReselection(before, after Record) error {
	if before.Phase != upgradestate.UpgradeAuthorized || after.Phase != upgradestate.UpgradeAuthorized || before.MigrationReference != (OperationRef{}) ||
		before.SelectedPair == (Pair{}) || after.SelectedPair == (Pair{}) || before.SelectedPair == after.SelectedPair {
		return protocol.ErrBinding
	}
	unchanged := before
	unchanged.SelectedPair = after.SelectedPair
	if unchanged != after {
		return protocol.ErrBinding
	}
	return nil
}

func ValidateTransition(before, after Record) error {
	if before.Root != after.Root || before.OperationID != after.OperationID || before.Mode != after.Mode || before.Predecessor != after.Predecessor || before.Coordinated != after.Coordinated {
		return protocol.ErrBinding
	}
	if err := validatePrivateUpgradePredecessorProgress(before, after); err != nil {
		return err
	}
	if before.Phase == upgradestate.UpgradeAbandoning {
		if before != after {
			return protocol.ErrBinding
		}
		return nil
	}
	return validateProgress(before, after)
}

func validateProgress(before, after Record) error {
	if before.SelectedPair != (Pair{}) && before.SelectedPair != after.SelectedPair {
		return protocol.ErrBinding
	}
	if before.CompletionAuthorization != (OperationRef{}) && before.CompletionAuthorization != after.CompletionAuthorization {
		return protocol.ErrBinding
	}
	if before.MigrationReference != (OperationRef{}) && before.MigrationReference != after.MigrationReference {
		return protocol.ErrBinding
	}
	if !privateUpgradePhaseAdvances(before.Phase, after.Phase) {
		return protocol.ErrBinding
	}
	return nil
}

func privateUpgradePhaseAdvances(before, after upgradestate.UpgradePhase) bool {
	if before == after {
		return true
	}
	switch before {
	case upgradestate.UpgradeDraining:
		return after == upgradestate.UpgradeAuthorized || after == upgradestate.UpgradeAwaitingInstallation || after == upgradestate.UpgradeAbandoning
	case upgradestate.UpgradeAwaitingInstallation:
		return after == upgradestate.UpgradeAuthorized
	case upgradestate.UpgradeAuthorized:
		return after == upgradestate.UpgradeMigrating
	case upgradestate.UpgradeMigrating, upgradestate.UpgradeAbandoning:
		return false
	default:
		return false
	}
}

// MatchesGeneration binds a journal to the selected upgrade operation. A
// transition must additionally prove the predecessor's recorded start.
func (record Record) MatchesGeneration(generation migration.UpgradeGeneration) bool {
	return record.OperationID == generation.OperationID && record.Root == generation.Root &&
		record.Predecessor == generation.Predecessor && record.Mode == generation.Mode &&
		record.SelectedPair.ClientExecutable == generation.Target.ClientExecutable &&
		record.SelectedPair.DaemonExecutable == generation.Target.DaemonExecutable &&
		(record.Phase == upgradestate.UpgradeAuthorized || record.Phase == upgradestate.UpgradeMigrating)
}
