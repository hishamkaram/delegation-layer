package identityrecord

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const (
	privateSupervisorBindingRecordName   = "supervisor.identity.json"
	privateIdentityPublicationRecordName = "identity.pending.json"
)

func ReadDaemon(base string) (identity migration.DaemonIdentity, found bool, resultErr error) {
	data, err := recordfile.Read(DaemonPath(base), protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return migration.DaemonIdentity{}, false, nil
	}
	if err != nil {
		return migration.DaemonIdentity{}, false, err
	}
	if err := controlrecord.DecodeStrict(data, &identity); err != nil {
		return migration.DaemonIdentity{}, false, prooferr.Classify(protocol.ErrBinding, err)
	}
	if err := migration.CheckDaemonIdentity(identity); err != nil {
		return migration.DaemonIdentity{}, false, err
	}
	return identity, true, nil
}

func BindingPath(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, privateSupervisorBindingRecordName)
}

func PublicationPath(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, privateIdentityPublicationRecordName)
}

func DaemonPath(base string) string {
	return filepath.Join(base, "daemon.identity.json")
}

func ReadPublication(stateRoot string) (Publication, bool, error) {
	var pending Publication
	pendingPath := PublicationPath(stateRoot)
	data, err := recordfile.Read(pendingPath, protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return pending, false, nil
	}
	if err != nil {
		return pending, false, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read private identity publication: %w", err))
	}
	pending, err = DecodePublication(stateRoot, data)
	return pending, err == nil, err
}
