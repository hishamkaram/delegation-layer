package observation

import (
	"context"
)

// DaemonStartGuard protects only the canonical supervisor's native Start edge.
// The canonical supervisor still owns daemon selection and recovery.
type DaemonStartGuard interface {
	GuardDaemonStart(context.Context, string, func() error) error
}
