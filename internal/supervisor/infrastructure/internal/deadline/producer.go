package deadline

import (
	"context"
	"time"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// New requests require a future deadline. Accepted records retain their own
// deadlines; joins never rewrite them. Wall-clock changes are not a hard
// elapsed-time guarantee.
func ValidateProducer(deadline, now time.Time) error {
	if _, err := infraprotocol.CanonicalStartupTime(deadline.UTC().Format(time.RFC3339Nano)); err != nil || deadline.IsZero() {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	if !deadline.After(now) {
		return context.DeadlineExceeded
	}
	return nil
}
