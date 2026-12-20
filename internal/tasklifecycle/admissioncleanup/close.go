package admissioncleanup

import (
	"errors"
)

func JoinClose(primary, closeErr error) error {
	if closeErr != nil {
		return errors.Join(primary, closeErr)
	}
	return primary
}
