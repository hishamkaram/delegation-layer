package guardian

import (
	"context"
	"time"

	guardianbackoff "github.com/hishamkaram/delegation-layer/internal/guardian/internal/backoff"
)

// waitFinalizationBackoff treats an injected wait failure as a test-hook
// failure, never as permission to abandon an owned scope. The production
// default is already bounded; the fallback also keeps a faulty test hook from
// turning a retry loop into a busy loop.
func (g *Guardian) waitFinalizationBackoff(ctx context.Context, delay time.Duration) {
	if err := g.options.FinalizationBackoff(ctx, delay); err == nil {
		return
	}
	guardianbackoff.Resident(delay)
}

func (g *Guardian) waitFinalizationRetry(ctx context.Context, delay time.Duration, retry func(context.Context) error) {
	if retry != nil && retry(ctx) != nil {
		guardianbackoff.Resident(delay)
		return
	}
	g.waitFinalizationBackoff(ctx, delay)
}
