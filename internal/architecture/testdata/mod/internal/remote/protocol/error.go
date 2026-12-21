package protocol

import (
	"errors"
)

// ErrAcceptanceUnknown leaves an earlier send unknown.
var ErrAcceptanceUnknown = errors.New("acceptance unknown")
