package migrationhistory

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// The completed edge and exact published successor jointly authorize replay;
// a pending identity body by itself does not encode migration completion.
func CompletionRecorded(root, base string, binding supervisorref.SupervisorRef, pending migrationrecord.Record) (bool, error) {
	if pending.UpgradeGeneration.OperationID != "" && !pending.UpgradeGeneration.Completed {
		return false, nil
	}
	history, _, err := Read(base)
	if err != nil {
		return false, err
	}
	for _, existing := range history.Migrations {
		if existing != pending {
			continue
		}
		published, found, err := bindingrecord.Read(root)
		if err != nil || !found || published != binding {
			return false, err
		}
		identity, found, err := identityrecord.ReadDaemon(base)
		if err != nil || !found || identity != migrationrecord.ForBinding(binding) {
			return false, err
		}
		_, publishing, err := identityrecord.ReadPublication(root)
		return !publishing, err
	}
	return false, nil
}
