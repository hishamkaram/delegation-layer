package runner

import (
	"os"
	"path/filepath"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	installlayout "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/internal/layout"
)

func ResolveRunner(raw string, runnerExecutable string) (string, error) {
	if raw == "" {
		raw = runnerExecutable
	}
	if raw == "" {
		self, err := os.Executable()
		if err != nil {
			return "", err
		}
		raw = installlayout.ManagedRunnerFromExecutable(self)
	}
	if !filepath.IsAbs(raw) || filepath.Clean(raw) != raw {
		return "", queueprotocol.ErrConfiguration
	}
	resolved, err := filepath.EvalSymlinks(raw)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", queueprotocol.ErrConfiguration
	}
	return resolved, nil
}
