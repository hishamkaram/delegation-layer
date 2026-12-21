package bindingrecord

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Read returns the validated active generation for a
// Delegate-owned private root. It never repairs, migrates, or starts a daemon;
// callers must still use Client operations, which revalidate the generation
// under the appropriate supervisor lease before issuing controls.
func Read(stateRoot string) (binding supervisorref.SupervisorRef, found bool, resultErr error) {
	data, err := recordfile.Read(identityrecord.BindingPath(stateRoot), protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return supervisorref.SupervisorRef{}, false, nil
	}
	if err != nil {
		return supervisorref.SupervisorRef{}, false, prooferr.Classify(protocol.ErrBinding, err)
	}
	binding, err = identityrecord.DecodeBinding(stateRoot, data)
	return binding, err == nil, err
}

func status(stateRoot string, binding supervisorref.SupervisorRef) (known, matches bool, resultErr error) {
	persisted, found, err := Read(stateRoot)
	if err != nil || !found {
		return found, false, err
	}
	return true, supervisorref.SameSupervisorIdentity(persisted, binding), nil
}

func Verify(stateRoot string, binding supervisorref.SupervisorRef, ready bool) error {
	known, matches, err := status(stateRoot, binding)
	if err != nil {
		return err
	}
	if known && !matches {
		return fmt.Errorf("%w: private supervisor logical binding changed", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if !known {
		_, daemonFound, daemonErr := identityrecord.ReadDaemon(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
		if daemonErr != nil {
			return daemonErr
		}
		if daemonFound && !ready {
			return fmt.Errorf("%w: private supervisor logical binding is unavailable", protocol.ErrPrivateSupervisorMigrationRequired)
		}
	}
	return nil
}

// LogicalDrift reports whether the persisted private
// supervisor configuration or endpoint differs from the binding currently
// resolved by the installation. It does not compare executable provenance;
// explicit generation changes remain owned by migration.
func LogicalDrift(stateRoot string, binding supervisorref.SupervisorRef) (bool, error) {
	if !supervisorroot.IsPrivateConfig(stateRoot, binding.ConfigPath) {
		return false, protocol.ErrConfiguration
	}
	known, matches, err := status(stateRoot, binding)
	if err != nil {
		return false, err
	}
	return known && !matches, nil
}

// DaemonPresent reports whether the state root has durable
// launch provenance for a previously started private supervisor. Callers use
// this before starting a replacement when no logical inspection journal can
// identify the predecessor endpoint; an unreachable endpoint plus a saved
// identity is ambiguous and must fail closed.
func DaemonPresent(stateRoot string) (bool, error) {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return false, protocol.ErrConfiguration
	}
	_, found, err := identityrecord.ReadDaemon(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	return found, err
}
