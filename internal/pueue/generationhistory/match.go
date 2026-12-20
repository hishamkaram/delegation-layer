package generationhistory

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Matches reports whether a task or inspection
// receipt belongs to the current private supervisor generation or a published
// predecessor retained in the migration history. Terminal queue rows remain
// auditable after a later logical migration without accepting another root's
// supervisor identity. It issues no barrier, so its answer serves a report; a
// caller that acts on a match uses ProveMatches.
func Matches(stateRoot string, binding supervisorref.SupervisorRef) (bool, error) {
	if !supervisorroot.IsPrivateConfig(stateRoot, binding.ConfigPath) {
		return false, protocol.ErrConfiguration
	}
	if current, found, err := bindingrecord.Read(stateRoot); err != nil {
		return false, err
	} else if found && supervisorref.SameSupervisorIdentity(current, binding) {
		return true, nil
	}
	history, found, err := migrationhistory.Read(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	if err != nil || !found {
		return false, err
	}
	return history.Matches(binding), nil
}

// ProveMatches answers the same question for a
// caller that acts on a match, such as removing or migrating a queue row. A
// match comes from a visible binding or history record, so it is acknowledged
// before it is returned. No match issues no barrier and proves nothing.
func ProveMatches(stateRoot string, binding supervisorref.SupervisorRef) (bool, error) {
	matches, err := Matches(stateRoot, binding)
	if err != nil || !matches {
		return false, err
	}
	if err = recordfile.Acknowledge(filepath.Join(stateRoot, privatepath.SupervisorDirectory)); err != nil {
		return false, err
	}
	return true, nil
}
