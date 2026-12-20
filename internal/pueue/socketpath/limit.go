package socketpath

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

var ErrTooLong = errors.New("unix socket path too long")

// ValidateBytes shares the native pathname bound with other
// Delegate-owned Unix endpoints. It checks byte length only; the caller owns
// pathname validity, filesystem identity and native bind errors.
func ValidateBytes(goos string, pathBytes int) error {
	if pathBytes < 0 {
		return fmt.Errorf("%w: negative Unix socket pathname size", protocol.ErrConfiguration)
	}
	limit, ok := Limit(goos)
	if !ok {
		return fmt.Errorf("%w: unsupported platform", protocol.ErrConfiguration)
	}
	if pathBytes > limit {
		return fmt.Errorf("%w: %w", protocol.ErrConfiguration, ErrTooLong)
	}
	return nil
}

func Limit(goos string) (int, bool) {
	switch goos {
	case "darwin":
		return 103, true
	case "linux":
		return 107, true
	default:
		return 0, false
	}
}
