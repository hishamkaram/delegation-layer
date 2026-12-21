package contract

import (
	"fmt"
)

func UnsupportedNativeFacts() error {
	return fmt.Errorf("%w: native authentication and policy proof is unavailable", ErrUnsupportedProfile)
}
