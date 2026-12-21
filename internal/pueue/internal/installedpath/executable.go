package installedpath

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Canonical(path string) (string, error) {
	observation := Observe(path)
	return observation.Path, observation.Err
}

// Executable observation owns the original metadata failure separately from
// the contextual error graph. Named diagnostics classify that exact fact;
// ordinary callers retain the complete configuration and filesystem causes.
type Observation struct {
	Path  string
	Cause error
	Err   error
}

func Observe(path string) Observation {
	if !filepath.IsAbs(path) {
		err := fmt.Errorf("%w: executable must be absolute", protocol.ErrConfiguration)
		return Observation{Cause: err, Err: err}
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return Observation{Cause: err, Err: fmt.Errorf("%w: executable unavailable: %w", protocol.ErrConfiguration, err)}
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return Observation{Cause: err, Err: err}
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		err = fmt.Errorf("%w: executable must be an executable regular file", protocol.ErrConfiguration)
		return Observation{Cause: err, Err: err}
	}
	return Observation{Path: resolved}
}
