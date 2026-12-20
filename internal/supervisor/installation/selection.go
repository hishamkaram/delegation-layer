package installation

import (
	"errors"
	"fmt"
	"path/filepath"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	installlayout "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/internal/layout"
	installrole "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/role"
)

// ExecutableLookup locates a supervisor pair that no binding records: the
// explicit initial executable, else the bundled installation, else PATH from
// Environment. Environment is the launch scope captured by composition; nil
// is the standalone process environment.
type ExecutableLookup struct {
	InitialExecutable string
	Environment       []string
	// Resident composition owns this immutable input from its accepted startup
	// artifacts. Canonical bootstrap and explicit migration consume it under target locks;
	// recorded generations and migration phases retain their existing owner.
	// The zero value leaves standalone selection unchanged. This is not native
	// launch authority.
	AcceptedBootstrapPair BootstrapPair
}

type BootstrapPair struct {
	Client string
	Daemon string
}

func ResolveInitialExecutable(lookup ExecutableLookup) (string, error) {
	path := lookup.InitialExecutable
	if path == "" {
		var err error
		path, err = installlayout.LookPath(lookup.Environment, "pueue")
		if err != nil {
			return "", fmt.Errorf("resolving pueue executable: %w", err)
		}
	}
	if !filepath.IsAbs(path) {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		path = absolute
	}
	return path, nil
}

// ResolvePrivateSupervisorExecutables selects installed fixed roles in place.
// The state root owns bindings and configuration, never executable inventories.
func ResolvePrivateSupervisorExecutables(lookup ExecutableLookup) (client, daemon string, resultErr error) {
	if lookup.AcceptedBootstrapPair != (BootstrapPair{}) {
		return resolveAcceptedSupervisorPair(lookup.AcceptedBootstrapPair)
	}
	directory, err := installlayout.BundledSupervisorDirectory(lookup.InitialExecutable)
	if err != nil {
		return "", "", err
	}
	selectedDirectory := installlayout.SelectBundledSupervisorDirectory(directory, lookup.InitialExecutable != "")
	client, daemon, clientErr := resolveSupervisorPair(selectedDirectory)
	if clientErr == nil {
		return client, daemon, nil
	}
	clientErr = classifyUnavailableBundledPair(clientErr)
	if lookup.InitialExecutable != "" || installlayout.BundledSupervisorPairHasEntry(selectedDirectory) {
		return "", "", clientErr
	}

	pathClient, pathErr := installlayout.LookPath(lookup.Environment, "pueue")
	if pathErr != nil {
		// Preserve closed-scope PATH diagnostics alongside bundle absence.
		// The absence classifier, not this lookup, owns optional recovery.
		return "", "", errors.Join(clientErr, pathErr)
	}
	client, err = installrole.ResolveSupervisorExecutable(pathClient, "pueue")
	if err != nil {
		return "", "", err
	}
	daemon, err = installrole.ResolveSupervisorExecutable(filepath.Join(filepath.Dir(client), "pueued"), "pueued")
	if err != nil {
		return "", "", fmt.Errorf("%w: pueue and pueued must be installed as one executable pair: %w", queueprotocol.ErrConfiguration, err)
	}
	return client, daemon, nil
}

func resolveSupervisorPair(directory string) (client, daemon string, resultErr error) {
	client, err := installrole.ResolveSupervisorExecutable(filepath.Join(directory, "pueue"), "pueue")
	if err != nil {
		return "", "", err
	}
	daemon, err = installrole.ResolveSupervisorExecutable(filepath.Join(directory, "pueued"), "pueued")
	if err != nil {
		return "", "", fmt.Errorf("%w: pueue and pueued must be installed as one executable pair: %w", queueprotocol.ErrConfiguration, err)
	}
	return client, daemon, nil
}

// The accepted context stores resolved native paths. Re-observation may refuse
// their replacement by an alias, but must never select a sibling client instead.
func resolveAcceptedSupervisorPair(accepted BootstrapPair) (string, string, error) {
	for _, path := range []string{accepted.Client, accepted.Daemon} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return "", "", queueprotocol.ErrConfiguration
		}
	}
	client, clientErr := installrole.ResolveSupervisorExecutable(accepted.Client, "pueue")
	daemon, daemonErr := installrole.ResolveSupervisorExecutable(accepted.Daemon, "pueued")
	if err := errors.Join(clientErr, daemonErr); err != nil {
		return "", "", err
	}
	if client != accepted.Client || daemon != accepted.Daemon {
		return "", "", errors.Join(queueprotocol.ErrConfiguration, ErrSupervisorSelectionChanged)
	}
	return client, daemon, nil
}
