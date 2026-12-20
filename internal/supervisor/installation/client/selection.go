package client

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	installlayout "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/internal/layout"
	installrole "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/role"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ResolveInstalledSupervisorClient selects only the installed client in the captured scope.
func ResolveInstalledSupervisorClient(lookup installation.ExecutableLookup) (string, error) {
	if lookup.InitialExecutable != "" {
		return installrole.ResolveSupervisorExecutable(lookup.InitialExecutable, "pueue")
	}
	directory, err := installlayout.BundledSupervisorDirectory(lookup.InitialExecutable)
	if err != nil {
		return "", err
	}
	client, err := installrole.ResolveSupervisorExecutable(filepath.Join(directory, "pueue"), "pueue")
	if err == nil || !prooferr.DecisionIs(err, os.ErrNotExist) || lookup.InitialExecutable != "" {
		return client, err
	}
	client, err = installrole.ResolveSupervisorExecutable(filepath.Join(directory, "..", "libexec", "pueue"), "pueue")
	if err == nil || !prooferr.DecisionIs(err, os.ErrNotExist) || lookup.Environment == nil {
		return client, err
	}
	candidate, err := installlayout.LookPath(lookup.Environment, "pueue")
	if err != nil {
		return "", fmt.Errorf("resolve captured installed pueue: %w", err)
	}
	return installrole.ResolveSupervisorExecutable(candidate, "pueue")
}
