package maintenancefaults

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/history"
)

func Expected(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, history.ErrNotWriter) || errors.Is(err, history.ErrCacheBusy)
}
