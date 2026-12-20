package schedulingrecord

import (
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const name = "ordinary-scheduling.json"

func Path(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, name)
}

// ReadPrivateSchedulingEvidence returns the bounded application-owned
// scheduling evidence bytes for this state root. Pueue owns only the fixed
// durable location and file safety; it does not interpret the record.
func Read(stateRoot string) ([]byte, bool, error) {
	if !supervisorroot.IsPrivateConfig(stateRoot, supervisorroot.ConfigPath(stateRoot)) {
		return nil, false, protocol.ErrConfiguration
	}
	data, err := recordfile.Read(Path(stateRoot), protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, prooferr.Classify(protocol.ErrBinding, err)
	}
	return data, true, nil
}

// ReplacePrivateSchedulingEvidence atomically stores bounded application-owned
// evidence at the existing scheduling record path. Callers serialize policy
// changes with the private transition and bootstrap locks.
func Replace(stateRoot string, data []byte) error {
	if !supervisorroot.IsPrivateConfig(stateRoot, supervisorroot.ConfigPath(stateRoot)) || len(data) == 0 || int64(len(data)) > protocol.MaxControlBytes {
		return protocol.ErrConfiguration
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	return recordfile.Replace(
		base,
		Path(stateRoot),
		".private-scheduling-",
		"private scheduling evidence",
		data,
		false,
	)
}
