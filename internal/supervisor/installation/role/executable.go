package role

import (
	"fmt"
	"os"
	"path/filepath"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

// ResolveSupervisorExecutable validates one selected installed role without fallback.
func ResolveSupervisorExecutable(candidate, name string) (string, error) {
	path, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", fmt.Errorf("%w: %s executable is unavailable: %w", queueprotocol.ErrConfiguration, name, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("%w: inspect %s executable: %w", queueprotocol.ErrConfiguration, name, err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("%w: %s executable must be executable regular file", queueprotocol.ErrConfiguration, name)
	}
	return path, nil
}
