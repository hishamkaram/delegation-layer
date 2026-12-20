//go:build darwin

package lifetime

import (
	"context"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func openPlatformScope(ctx context.Context, ref Ref) (*Scope, error) {
	if ref.kind == lifetimebackend.KindProcessGroup {
		return openProcessGroupScope(ctx, ref)
	}
	return nil, scopeerr.ErrUnsupported
}
