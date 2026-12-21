package attribution

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Canonical generation metadata owns maintenance attribution. A generic
// transport may observe the same logical endpoint without every recorded role.
func Binding(root string, observed supervisorref.SupervisorRef) (supervisorref.SupervisorRef, error) {
	published, found, err := bindingrecord.Read(root)
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	if found && supervisorref.SameSupervisorIdentity(published, observed) {
		return published, nil
	}
	return observed, nil
}
