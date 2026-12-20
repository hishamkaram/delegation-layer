package contract

import (
	"fmt"
)

func PolicyError(reason string) error {
	return fmt.Errorf("%w: %s", ErrUnsupportedProfile, reason)
}
