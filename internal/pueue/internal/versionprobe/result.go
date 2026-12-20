package versionprobe

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// An unfinished probe has no result that can establish binding drift. Retain
// its command owner and any independently established failure unchanged.
func BindingError(err error) error {
	if err == nil || transport.PendingFrom(err) != nil {
		return err
	}
	return prooferr.Classify(protocol.ErrBinding, err)
}

func Validate(result transport.CommandResult) (string, error) {
	if result.Err != nil {
		return "", prooferr.Classify(protocol.ErrBinding, result.Err)
	}
	if len(result.Stdout) == 0 || len(result.Stdout) > protocol.MaxControlBytes || !utf8.Valid(result.Stdout) {
		return "", fmt.Errorf("%w: supervisor did not report a usable version", protocol.ErrBinding)
	}
	version := strings.TrimSpace(string(result.Stdout))
	if version == "" {
		return "", fmt.Errorf("%w: supervisor did not report a usable version", protocol.ErrBinding)
	}
	for _, character := range version {
		if unicode.IsControl(character) {
			return "", fmt.Errorf("%w: supervisor did not report a usable version", protocol.ErrBinding)
		}
	}
	return version, nil
}
