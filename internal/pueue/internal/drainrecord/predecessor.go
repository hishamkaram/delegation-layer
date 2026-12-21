package drainrecord

import (
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// The retained drain alone owns this comparable acceptance/birth receipt. No
// ready bit is stored: every advance still needs a fresh live queue check.
type PredecessorStart struct {
	Version      int    `json:"version"`
	BootID       string `json:"boot_id"`
	PID          int    `json:"pid,omitempty"`
	ProcessStart string `json:"process_start,omitempty"`
}

func (record PredecessorStart) Accepted() bool {
	return record != (PredecessorStart{})
}

func (record PredecessorStart) validate() error {
	if !record.Accepted() {
		return nil
	}
	if record.Version != 1 || bootid.Compare(record.BootID, record.BootID) != bootid.Same {
		return protocol.ErrBinding
	}
	if record.PID == 0 && record.ProcessStart == "" {
		return nil
	}
	_, err := processidentity.NewProcessRef(record.PID, record.ProcessStart)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}

func validatePrivateUpgradePredecessorProgress(before, after Record) error {
	old, next := before.PredecessorStart, after.PredecessorStart
	if old == next {
		return nil
	}
	if before.Phase != upgradestate.UpgradeDraining || after.Phase != upgradestate.UpgradeDraining {
		return protocol.ErrBinding
	}
	if !old.Accepted() {
		if next.Version != 1 || next.PID != 0 || next.ProcessStart != "" {
			return protocol.ErrBinding
		}
		return next.validate()
	}
	if old.PID != 0 || old.Version != next.Version || old.BootID != next.BootID || next.PID <= 0 {
		return protocol.ErrBinding
	}
	return next.validate()
}

func ValidateRecoveredPredecessor(birth PredecessorStart, migration migration.Record) error {
	if !birth.Accepted() || migration.LegacyPID == 0 {
		return nil
	}
	if bootid.Compare(birth.BootID, migration.UpgradeGeneration.LegacyBootID) != bootid.Same {
		return protocol.ErrBinding
	}
	expected, err := processidentity.NewProcessRef(birth.PID, birth.ProcessStart)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	observed, err := processidentity.NewProcessRef(migration.LegacyPID, migration.LegacyProcessStart)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	same, err := processidentity.SameProcess(observed, expected)
	if err != nil || !same {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}
