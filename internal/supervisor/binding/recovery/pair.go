package recovery

import (
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	installrole "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/role"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func ResolveRecoveryPrivateSupervisorExecutables(root string, saved supervisorref.SupervisorRef, lookup installation.ExecutableLookup) (client, daemon string, resultErr error) {
	client, daemon, available, err := AvailableSavedPair(root, saved)
	if err != nil || available {
		return client, daemon, err
	}
	client, daemon, resolveErr := installation.ResolvePrivateSupervisorExecutables(lookup)
	if resolveErr == nil {
		return client, daemon, nil
	}
	return "", "", prooferr.Classify(queueprotocol.ErrBinding, fmt.Errorf("resolve private supervisor executables: %w", resolveErr))
}

// AvailableSavedPair preserves recorded installation paths while present.
// Reserved historical copies are data, never executable candidates.
func AvailableSavedPair(root string, saved supervisorref.SupervisorRef) (client, daemon string, available bool, resultErr error) {
	if err := supervisorref.ValidateSupervisorRef(saved); err != nil {
		return "", "", false, err
	}
	if legacyref.IsLegacyStateSupervisorClient(root, saved) || saved.ClientExecutable == "" || saved.DaemonExecutable == "" {
		return "", "", false, nil
	}
	client, clientErr := installrole.ResolveSupervisorExecutable(saved.ClientExecutable, "pueue")
	daemon, daemonErr := installrole.ResolveSupervisorExecutable(saved.DaemonExecutable, "pueued")
	if clientErr == nil && daemonErr == nil {
		return client, daemon, true, nil
	}
	for _, err := range []error{clientErr, daemonErr} {
		if err != nil && !prooferr.DecisionIs(err, os.ErrNotExist) {
			return "", "", false, errors.Join(clientErr, daemonErr)
		}
	}
	// Only positive native absence reaches here; hard resolution faults above
	// remain errors rather than permission to choose another installation.
	return "", "", false, nil
}
