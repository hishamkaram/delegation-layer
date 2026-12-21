package deadline

import (
	"context"
	"fmt"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
)

func Require(ctx context.Context) error {
	if ctx == nil {
		return servicedef.ErrConfiguration
	}
	if _, ok := ctx.Deadline(); !ok {
		return fmt.Errorf("%w: finite caller deadline required", servicedef.ErrConfiguration)
	}
	return ctx.Err()
}
