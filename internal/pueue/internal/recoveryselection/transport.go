package recoveryselection

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

var ErrUnavailable = errors.New("saved supervisor executable is unavailable")

func selectRecoveryExecutable(saved, fallback string) (string, error) {
	if saved != "" {
		if _, err := os.Stat(saved); err == nil {
			return saved, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", prooferr.Classify(protocol.ErrBinding, fmt.Errorf("inspect saved supervisor executable: %w", installedpath.Fact("recorded_client", saved, err)))
		}
	}
	if fallback == "" {
		return "", fmt.Errorf("%w: %w", protocol.ErrBinding, ErrUnavailable)
	}
	return fallback, nil
}

func Client(saved supervisorref.SupervisorRef, fallback string) (string, error) {
	if fallback != "" && legacyref.ClientPath(filepath.Dir(filepath.Dir(saved.ConfigPath)), fallback) {
		return "", fmt.Errorf("%w: historical executable copy is not installed transport", protocol.ErrBinding)
	}
	if legacyref.SavedClient(saved) {
		if fallback == "" {
			return "", fmt.Errorf("%w: historical supervisor copy requires an installed client", protocol.ErrBinding)
		}
		return installedpath.CanonicalRole("selected_client", fallback)
	}
	return selectRecoveryExecutable(saved.ClientExecutable, fallback)
}

func Daemon(saved supervisorref.SupervisorRef, fallback string) (string, error) {
	if fallback != "" && legacyref.ClientPath(filepath.Dir(filepath.Dir(saved.ConfigPath)), filepath.Join(filepath.Dir(fallback), "pueue")) {
		return "", fmt.Errorf("%w: historical executable copy is not installed transport", protocol.ErrBinding)
	}
	if !legacyref.SavedClient(saved) && saved.DaemonExecutable != "" {
		if _, err := os.Stat(saved.DaemonExecutable); err == nil {
			return savedDaemon(saved)
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", prooferr.Classify(protocol.ErrBinding, fmt.Errorf("inspect saved supervisor daemon: %w", installedpath.Fact("recorded_daemon", saved.DaemonExecutable, err)))
		}
	}
	if fallback == "" {
		return "", fmt.Errorf("%w: installed supervisor daemon is unavailable", protocol.ErrBinding)
	}
	resolved, err := installedpath.CanonicalRole("selected_daemon", fallback)
	if err != nil {
		return "", prooferr.Classify(protocol.ErrBinding, fmt.Errorf("installed supervisor daemon is unavailable: %w", err))
	}
	return resolved, nil
}

func savedDaemon(saved supervisorref.SupervisorRef) (string, error) {
	path := saved.DaemonExecutable
	if path == "" {
		path = filepath.Join(filepath.Dir(saved.ClientExecutable), "pueued")
	}
	resolved, err := installedpath.CanonicalRole("recorded_daemon", path)
	if err != nil {
		return "", prooferr.Classify(protocol.ErrBinding, fmt.Errorf("saved supervisor daemon is unavailable: %w", err))
	}
	return resolved, nil
}
