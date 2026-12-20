package drainproof

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Acknowledge reports a phase or completion that an earlier
// call already made visible. That call's rename may have outlived a failed
// directory barrier, so the retry proves the directory before it reports
// success and returns no observation with a failed proof.
func Acknowledge(root taskdir.RootPin, visible upgradestate.PrivateUpgradeObservation) (upgradestate.PrivateUpgradeObservation, error) {
	if err := recordfile.Acknowledge(filepath.Join(root.Root(), privatepath.SupervisorDirectory)); err != nil {
		return upgradestate.PrivateUpgradeObservation{}, err
	}
	return visible, nil
}

// Winner checks the retained record even when publication returned an error.
// A matching record cannot erase an uncertain write or its failed barrier.
func Winner(root taskdir.RootPin, candidate drainrecord.Record, writeErr error) (drainrecord.Record, error) {
	winner, committed, readErr := drainread.Read(root, candidate.OperationID)
	if readErr != nil || !committed || winner != candidate {
		return drainrecord.Record{}, prooferr.Classify(protocol.ErrBinding, writeErr, readErr)
	}
	return winner, writeErr
}
