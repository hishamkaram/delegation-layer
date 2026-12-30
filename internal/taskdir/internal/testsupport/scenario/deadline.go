package scenario

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

const (
	// scenarioCap bounds a scenario that issues many durable operations; it
	// is far above the observed loaded runtime and below the default
	// `go test` timeout. scenarioCleanupReserve is left for store and
	// directory cleanup before the test binary's own deadline.
	scenarioCap            = 10 * time.Minute
	scenarioCleanupReserve = 10 * time.Second
)

// Deadline is the one finite deadline of a multi-operation scenario:
// min(now+scenarioCap, t.Deadline()-scenarioCleanupReserve).
func Deadline(t *testing.T) time.Time {
	t.Helper()
	deadline := time.Now().Add(scenarioCap)
	if limit, ok := t.Deadline(); ok {
		if reserved := limit.Add(-scenarioCleanupReserve); reserved.Before(deadline) {
			deadline = reserved
		}
	}
	return deadline
}

// Context carries Deadline into every operation of a scenario
// so no call falls back to the short per-operation persistence timeout.
func Context(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(t.Context(), Deadline(t))
	t.Cleanup(cancel)
	return ctx
}

// InitializationTimeout only bounds initialization that never finishes.
const InitializationTimeout = hanglimit.Duration
