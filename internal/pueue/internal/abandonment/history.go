// Package abandonment retains the exact preparation released by its owner.
// While a matching active drain exists the receipt alone never means success.
package abandonment

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func path(root taskdir.RootPin, op upgradestate.UpgradeOperationID) string {
	return filepath.Join(root.Root(), privatepath.SupervisorDirectory, "abandoned-"+strings.TrimPrefix(string(op), "upgrade-v1:")+".json")
}

func Read(root taskdir.RootPin, op upgradestate.UpgradeOperationID) (drainrecord.Record, bool, error) {
	if _, err := upgradestate.ParseUpgradeOperationID(string(op)); err != nil {
		return drainrecord.Record{}, false, err
	}
	data, err := recordfile.Read(path(root, op), protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return drainrecord.Record{}, false, nil
	}
	if err != nil {
		return drainrecord.Record{}, false, err
	}
	var saved bootstraprecord.Record
	if err = controlrecord.DecodeStrict(data, &saved); err != nil {
		return drainrecord.Record{}, false, prooferr.Classify(protocol.ErrBinding, err)
	}
	if err = bootstraprecord.Validate(root.Root(), saved); err != nil {
		return drainrecord.Record{}, false, err
	}
	d := saved.DrainV1
	if saved.SchemaVersion != task.SchemaVersion || d == nil || d.Root != drainread.Subject(root) || d.OperationID != op || d.Phase != upgradestate.UpgradeAbandoning {
		return drainrecord.Record{}, false, protocol.ErrBinding
	}
	return *d, true, nil
}

// Retain reuses the active drain's exact bytes and identity. A failed
// publication leaves the fence intact for replay under the same exclusive lock.
func Retain(root taskdir.RootPin, drain drainrecord.Record) error {
	if drain.Root != drainread.Subject(root) || drain.Phase != upgradestate.UpgradeAbandoning {
		return protocol.ErrBinding
	}
	if err := drainrecord.Validate(root.Root(), drain); err != nil {
		return err
	}
	data, err := controlrecord.MarshalCanonical(bootstraprecord.Record{SchemaVersion: task.SchemaVersion, DrainV1: &drain})
	if err != nil {
		return err
	}
	file := path(root, drain.OperationID)
	writeErr := recordfile.Publish(filepath.Dir(file), file, data)
	winner, found, readErr := Read(root, drain.OperationID)
	if readErr != nil || !found || winner != drain {
		return prooferr.Classify(protocol.ErrBinding, writeErr, readErr)
	}
	return writeErr
}
