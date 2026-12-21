package rootidentity

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The endpoint needs only fresh root observations. Production always borrows
// its actual Store; this port supplies no lease, pin value or authority.
type Observer interface {
	PinRootContext(context.Context) (taskdir.RootPin, error)
}
