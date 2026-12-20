package scopeenv

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopeid"
)

const Key = "DELEGATION_LAYER_PROCESS_SCOPE"

// WithoutMarker returns an owned snapshot with only this package's
// exact reserved key removed. Nil stays nil; explicit empty stays nonnil. It
// reads no ambient environment and attests no process identity or authority.
func WithoutMarker(environment []string) []string {
	if environment == nil {
		return nil
	}
	result := make([]string, 0, len(environment))
	for _, entry := range environment {
		key, _, _ := strings.Cut(entry, "=")
		if key != Key {
			result = append(result, entry)
		}
	}
	return result
}

func Configure(cmd *exec.Cmd, identifier string) error {
	if cmd == nil {
		return fmt.Errorf("%w: nil command", scopeerr.ErrInvalidRef)
	}
	if identifier == "" || strings.ContainsRune(identifier, '\x00') || strings.ContainsRune(identifier, '=') {
		return fmt.Errorf("%w: invalid process-scope marker", scopeerr.ErrInvalidRef)
	}
	prefix := Key + "="
	environment := cmd.Env
	if environment == nil {
		environment = os.Environ()
	}
	cmd.Env = append(WithoutMarker(environment), prefix+identifier)
	return nil
}

// Marked reports positive scope evidence from any entry, even when the
// environment contains duplicate marker names.
func Marked(environment []string) bool {
	for _, entry := range environment {
		key, value, found := strings.Cut(entry, "=")
		if found && key == Key && scopeid.ValidateGroup(value) == nil {
			return true
		}
	}

	return false
}
