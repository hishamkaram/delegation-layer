// Package plain imports no record store, so its absence checks are out of
// the classify rule's absence scope.
package plain

import (
	"errors"
	"os"
)

// Missing decides absence of a caller's plain file error.
func Missing(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}
