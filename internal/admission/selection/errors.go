package selection

import (
	"errors"
)

// ErrNoReadyProvider reports that automatic selection refused every provider.
var ErrNoReadyProvider = errors.New("no provider is ready for the requested delegation")
