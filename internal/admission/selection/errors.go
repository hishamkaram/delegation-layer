package selection

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ErrNoReadyProvider reports that automatic selection refused every provider.
var ErrNoReadyProvider = errors.New("no provider is ready for the requested delegation")

// NoReadyProvider reports whether that refusal is the whole error. A permission
// that no provider supports stands beside it and has its own code and remedy.
func NoReadyProvider(err error) bool { return prooferr.Explains(ErrNoReadyProvider, err) }
