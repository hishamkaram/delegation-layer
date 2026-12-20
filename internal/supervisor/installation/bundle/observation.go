package bundle

import (
	"errors"
	"os"
	"path/filepath"

	installlayout "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/internal/layout"
	installrole "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/role"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ObserveBundle selects only roles belonging to the loaded Delegate installation.
// It shares the runtime's colocated/libexec selection rule and never falls back
// to unrelated PATH tools. An incomplete colocated pair remains authoritative.
func ObserveBundle(self string) map[string]installrole.BundleRole {
	self = installlayout.CanonicalExecutablePath(self)
	directory := filepath.Dir(self)
	supervisorDirectory := installlayout.SelectBundledSupervisorDirectory(directory, false)
	paths := map[string]string{"delegate": self, "delegate_run": installlayout.ManagedRunnerFromExecutable(self), "pueue": filepath.Join(supervisorDirectory, "pueue"), "pueued": filepath.Join(supervisorDirectory, "pueued")}
	roles := make(map[string]installrole.BundleRole, len(paths))
	for name, path := range paths {
		selected, err := installrole.ResolveSupervisorExecutable(path, name)
		if err == nil {
			path = selected
		}
		roles[name] = installrole.BundleRole{Path: path, Err: err}
	}
	return roles
}

// BundleRoleStatus distinguishes reliable absence/invalid metadata from I/O
// failures whose cause prevents a complete observation.
func BundleRoleStatus(err error) string {
	switch {
	case err == nil:
		return "available"
	case prooferr.DecisionIs(err, os.ErrNotExist):
		return "missing"
	case errors.Is(err, os.ErrPermission):
		return "observation_incomplete"
	default:
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return "observation_incomplete"
		}
		return "unusable"
	}
}
