package provision

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/managedconfig"
)

func RuntimeAbsent(base string) (bool, error) {
	// The legacy endpoint and PID both live under run. Requiring that whole
	// directory to be absent also rejects unrecognized runtime residue without
	// following a symlinked component. Data presence likewise proves that setup
	// advanced beyond the pre-start config publication repaired here.
	for _, path := range []string{
		managedconfig.CompactSocketPath(base),
		filepath.Join(base, "run"),
		filepath.Join(base, "data"),
	} {
		if _, err := os.Lstat(path); err == nil {
			return false, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return true, nil
}
