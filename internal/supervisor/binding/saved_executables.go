package binding

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	installclient "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/client"
	installrole "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/role"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// ResolveSavedSupervisorClient preserves a recorded installation while present.
// Historical state copies select the installed role without opening the copy.
// This selects a transport only; the saved binding remains authoritative.
func ResolveSavedSupervisorClient(root string, saved supervisorref.SupervisorRef, lookup installation.ExecutableLookup) (string, error) {
	if err := supervisorref.ValidateSupervisorRef(saved); err != nil {
		return "", err
	}
	if !legacyref.IsLegacyStateSupervisorClient(root, saved) && saved.ClientExecutable != "" {
		client, err := installrole.ResolveSupervisorExecutable(saved.ClientExecutable, "pueue")
		if err == nil || !prooferr.DecisionIs(err, os.ErrNotExist) {
			return client, err
		}
	}
	return installclient.ResolveInstalledSupervisorClient(lookup)
}
