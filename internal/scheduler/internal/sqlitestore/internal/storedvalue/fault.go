package storedvalue

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Fault reports a stored value that fails its contract.
func Fault(subject string, err error) error {
	return prooferr.Classify(task.ErrInvariantFault, fmt.Errorf("stored %s: %w", subject, err))
}
