package installation

import (
	"errors"
	"path/filepath"

	installlayout "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/internal/layout"
	installrole "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/role"
)

// SupervisorPairMetadata retains the resolver's selected role observations.
// It is local filesystem metadata, never permission to launch either role.
type SupervisorPairMetadata struct {
	Client         installrole.BundleRole
	Daemon         installrole.BundleRole
	SelectionError error
}

// ObserveSelectedSupervisorPair first uses runtime selection unchanged. When
// a selected role is unavailable, the same owner exposes the fixed candidate
// paths to preserve independent role availability without selecting a fallback.
func ObserveSelectedSupervisorPair(lookup ExecutableLookup) SupervisorPairMetadata {
	client, daemon, err := ResolvePrivateSupervisorExecutables(lookup)
	if err == nil {
		return SupervisorPairMetadata{Client: installrole.BundleRole{Path: client}, Daemon: installrole.BundleRole{Path: daemon}}
	}
	pair := unavailableSelectedPair(lookup, err)
	pair.SelectionError = err
	return pair
}

func unavailableSelectedPair(lookup ExecutableLookup, selectionErr error) SupervisorPairMetadata {
	if lookup.AcceptedBootstrapPair != (BootstrapPair{}) {
		return observePairCandidates(lookup.AcceptedBootstrapPair.Client, lookup.AcceptedBootstrapPair.Daemon)
	}
	directory, err := installlayout.BundledSupervisorDirectory(lookup.InitialExecutable)
	if err != nil {
		return SupervisorPairMetadata{Client: installrole.BundleRole{Err: err}, Daemon: installrole.BundleRole{Err: err}}
	}
	selected := installlayout.SelectBundledSupervisorDirectory(directory, lookup.InitialExecutable != "")
	if lookup.InitialExecutable != "" || installlayout.BundledSupervisorPairHasEntry(selected) {
		return observePairCandidates(filepath.Join(selected, "pueue"), filepath.Join(selected, "pueued"))
	}
	path, err := installlayout.LookPath(lookup.Environment, "pueue")
	if err != nil {
		return SupervisorPairMetadata{Client: installrole.BundleRole{Err: errors.Join(selectionErr, err)}, Daemon: installrole.BundleRole{Err: selectionErr}}
	}
	client, err := installrole.ResolveSupervisorExecutable(path, "pueue")
	if err != nil {
		return SupervisorPairMetadata{Client: installrole.BundleRole{Path: path, Err: err}, Daemon: installrole.BundleRole{Err: selectionErr}}
	}
	return observePairCandidates(client, filepath.Join(filepath.Dir(client), "pueued"))
}

func observePairCandidates(client, daemon string) SupervisorPairMetadata {
	return SupervisorPairMetadata{Client: installrole.ObserveBindingRole(client, "pueue"), Daemon: installrole.ObserveBindingRole(daemon, "pueued")}
}
