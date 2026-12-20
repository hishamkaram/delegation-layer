package probefault

import (
	"errors"
)

// ErrNative masks sensitive native diagnostics at every inspection entry point.
var ErrNative = errors.New("native inspection unavailable")
