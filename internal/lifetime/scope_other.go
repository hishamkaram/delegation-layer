//go:build !linux && !darwin

package lifetime

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func openPlatformScope(context.Context, Ref) (*Scope, error) {
	return nil, scopeerr.ErrUnsupported
}
