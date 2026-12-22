package abandonment

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/reselection"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Candidate is read-only. A manual installation grant is irreversible, even
// when the old installed files remain present and the new pair is unknown.
func Candidate(root taskdir.RootPin, drain drainrecord.Record) (drainrecord.Record, error) {
	if drain.Mode != upgradestate.UpgradeOperationRequired || (drain.Phase != upgradestate.UpgradeDraining && drain.Phase != upgradestate.UpgradeAbandoning) {
		return drainrecord.Record{}, upgradestate.Pending("abandonment_not_permitted", nil)
	}
	if drain.PredecessorStart.Accepted() && drain.PredecessorStart.PID == 0 {
		return drainrecord.Record{}, upgradestate.Pending("predecessor_birth_unknown", protocol.ErrUnknown)
	}
	if err := reselection.CheckNoHistory(root.Root(), drain); err != nil {
		return drainrecord.Record{}, err
	}
	winner, found, err := Read(root, drain.OperationID)
	if err != nil || found && winner != drain {
		return drainrecord.Record{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	if drain.RetiringAlias {
		return drain, checkInterruptedRetirement(root.Root(), drain)
	}
	facts, err := reselection.LoadFacts(root.Root(), drain)
	if err != nil {
		return drainrecord.Record{}, err
	}
	if facts.AliasPresent && (drain.Phase == upgradestate.UpgradeAbandoning || facts.Alias.Record != selfAlias(drain)) {
		return drainrecord.Record{}, protocol.ErrBinding
	}
	next := drain
	next.Phase = upgradestate.UpgradeAbandoning
	next.RetiringAlias = facts.AliasPresent
	return next, drainrecord.ValidateTransition(drain, next)
}

func selfAlias(drain drainrecord.Record) recoverybinding.Record {
	return recoverybinding.Record{
		SchemaVersion: task.SchemaVersion, Supervisor: drain.Predecessor,
		ConfigPath:   recoverybinding.ConfigPath(drain.Root.Path),
		ConfigSHA256: drain.Predecessor.ConfigDigest,
	}
}

// RetiringAlias was persisted only after live quiescence under bootstrap EX.
// The drain still fences submissions. Either unlink may have survived a crash,
// so validate each remaining artifact independently before finishing removal.
func checkInterruptedRetirement(root string, drain drainrecord.Record) error {
	facts, err := generationfacts.Load(root)
	if err != nil {
		return err
	}
	if err = facts.CheckUpgradePredecessor(drain.Predecessor); err != nil {
		return err
	}
	if *facts.Drain != drain || facts.MigrationPresent || facts.Published != drain.Predecessor {
		return protocol.ErrBinding
	}
	if _, publishing, readErr := identityrecord.ReadPublication(root); readErr != nil || publishing {
		return prooferr.Classify(protocol.ErrBinding, readErr)
	}
	return checkRemainingAlias(root, selfAlias(drain))
}

func checkRemainingAlias(root string, expected recoverybinding.Record) error {
	if conflict, checkErr := recoveryconfig.ObservationConflict(root, true); checkErr != nil || conflict {
		return prooferr.Classify(protocol.ErrBinding, checkErr)
	}
	alias, found, err := recoverybinding.Read(root)
	if err != nil || found && alias != expected {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	data, err := recordfile.Read(expected.ConfigPath, protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	digest, err := recoveryconfig.Digest(expected, data)
	if err != nil || digest != expected.Supervisor.ResolvedConfigSHA256 {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}
