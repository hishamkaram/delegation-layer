package recordfault

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Barrier is the one construction of a failed durability barrier's
// error, its injected fault included: uncertain durability with the
// barrier's cause, unsafe metadata reduced to a diagnostic by JoinOutcome,
// so no evidence fault is reported beside it. scope names the barrier in the
// message; an empty scope adds nothing.
func Barrier(scope string, err error) error {
	if scope == "" {
		return prooferr.JoinOutcome(fmt.Errorf("%w: %w", prooferr.ErrUncertainDurability, err))
	}
	return prooferr.JoinOutcome(fmt.Errorf("%w: %s: %w", prooferr.ErrUncertainDurability, scope, err))
}
