package cli

import (
	"errors"
	"fmt"
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/pathsearch"
)

// CLIInfo describes the installed executable selected for one task. Current
// discovery records only the resolved path. SHA256 is an optional historical
// observation: definitions reconstructed from records admitted before direct
// launch may carry it, and current discovery always leaves it empty.
type CLIInfo struct {
	Path   string
	SHA256 string
}

// NotFoundError names a provider program that no PATH entry holds.
type NotFoundError struct {
	Name  string
	cause error
}

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("provider executable %q is unavailable: %v", e.Name, e.cause)
}

func (e *NotFoundError) Unwrap() error { return e.cause }

// LocateCLI resolves a provider executable in the selected lookup environment
// without starting or reading it. Help output is observed later by the
// supervised inspection worker immediately before the provider launch.
func LocateCLI(name string, environment []string) (CLIInfo, error) {
	path, err := pathsearch.LookPath(name, environment)
	if errors.Is(err, exec.ErrNotFound) {
		return CLIInfo{}, &NotFoundError{Name: name, cause: err}
	}
	if err != nil {
		return CLIInfo{}, fmt.Errorf("provider executable %q is unavailable: %w", name, err)
	}
	return LocateCLIPath(path)
}

// LocateCLIPath applies the static availability checks used before a
// supervised capability probe: it resolves the canonical path and requires a
// regular file with an execute bit. It never reads or fingerprints the
// provider's bytes, because the user owns provider installations and updates.
func LocateCLIPath(path string) (CLIInfo, error) {
	canonical, err := verifiedexec.LocatePath(path)
	if err != nil {
		return CLIInfo{}, fmt.Errorf("resolve provider executable: %w", err)
	}
	return CLIInfo{Path: canonical}, nil
}
