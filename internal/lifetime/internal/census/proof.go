package census

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func RequireConsecutiveEmpty(
	ctx context.Context,
	observe func(context.Context) (bool, error),
) (bool, error) {
	if ctx == nil {
		return false, scopeerr.ErrNilContext
	}
	if observe == nil {
		return false, fmt.Errorf("%w: process-scope census observer is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	for generation := 0; generation < 2; generation++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		empty, err := observe(ctx)
		if err != nil || !empty {
			return empty, err
		}
	}
	return true, nil
}
