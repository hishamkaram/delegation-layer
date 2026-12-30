package workslots

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const (
	PreauthLimit   = 16
	OperationLimit = 16
	ControlLimit   = 4
)

type Class uint8

const (
	Preauth Class = iota
	Operation
	Control
	// Answered is an Operation whose work has settled. Only its reply and close
	// remain, so it keeps its place in the operation pool but blocks no stop.
	Answered
)

var ErrBusy = errors.New("infrastructure owner operation capacity unavailable")

// For selects the reserved control pool independently of the operation pool.
// The caller accounts for current connections and initial work under its mutex.
func For(action ownerframe.OwnerAction) (Class, int) {
	class, limit := Operation, OperationLimit
	if action == ownerframe.OwnerStatus || action == ownerframe.OwnerRuntimeRestartPreflight {
		class, limit = Control, ControlLimit
	}

	return class, limit
}

func BusyOnly(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, ErrBusy) })
}
