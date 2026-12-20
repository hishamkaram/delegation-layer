package migrationjournal

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
)

func State(base string) (identity migrationrecord.DaemonIdentity, found bool, pending *migrationrecord.Record, resultErr error) {
	identity, found, resultErr = identityrecord.ReadDaemon(base)
	if resultErr != nil {
		return migrationrecord.DaemonIdentity{}, false, nil, resultErr
	}
	record, pendingFound, err := Read(base)
	if err != nil {
		return migrationrecord.DaemonIdentity{}, false, nil, err
	}
	if pendingFound {
		pending = &record
	}
	return identity, found, pending, nil
}
