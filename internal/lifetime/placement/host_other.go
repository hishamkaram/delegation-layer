//go:build !linux && !darwin

package placement

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func checkNativeHostPlacement(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return scopeerr.ErrUnsupported
}
