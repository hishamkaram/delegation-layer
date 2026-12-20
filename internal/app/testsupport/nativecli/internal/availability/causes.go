package availability

import (
	"context"
	"errors"
	"io"
	"os"
	"syscall"

	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// These read-only availability observations are resolved only after canonical
// serving release and exact physical closure. Independent faults stay errors.
func Only(cause error) bool {
	return prooferr.AllErrorCauses(cause, func(leaf error) bool {
		return prooferr.DecisionIs(leaf, os.ErrNotExist) || errors.Is(leaf, syscall.ECONNREFUSED) ||
			errors.Is(leaf, os.ErrDeadlineExceeded) || errors.Is(leaf, context.DeadlineExceeded) ||
			errors.Is(leaf, io.EOF) || errors.Is(leaf, infraprotocol.ErrOwnerBusy)
	})
}
