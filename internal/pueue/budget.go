package pueue

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

// Fresh bootstrap observes the supervisor once while binding the client, twice
// while checking an existing endpoint, and twice while checking a daemon just
// started by this process. Saved-binding recovery adds two exact binding
// probes before a restart, so the shared budget covers that maximum path.
const (
	privateBootstrapObservationPhases      = 7
	privateReconciliationObservationPhases = 2
	// Migration performs one current-pair preparation, legacy binding and
	// queue inspection, shutdown acknowledgement and endpoint drain, then
	// successor startup and readiness reconciliation. Keep this explicit so
	// the outer deadline is derived from the full transition rather than one
	// bootstrap attempt.
	privateMigrationObservationPhases = 8
)

// PrivateControlTimeout bounds the complete private supervisor control
// sequence, including migration. The migration path may bind the current
// pair, reopen the legacy endpoint, inspect its queue, stop it, wait for the
// endpoint to disappear, restart the successor, and verify readiness. The
// observation budget therefore covers those phases as well as ordinary
// bootstrap and reconciliation.
func PrivateControlTimeout(options Options) time.Duration {
	observationTimeout := options.ObservationTimeout
	if observationTimeout <= 0 {
		observationTimeout = DefaultObservationTimeout
	}
	const maxDuration = time.Duration(1<<63 - 1)
	const phases = privateBootstrapObservationPhases + privateReconciliationObservationPhases + privateMigrationObservationPhases
	if observationTimeout > maxDuration/phases {
		return maxDuration
	}
	return observationTimeout * phases
}

func privateBootstrapOptions(ctx context.Context, options Options) (context.Context, context.CancelFunc, Options, error) {
	if ctx == nil {
		return nil, nil, Options{}, context.Canceled
	}
	normalized, err := normalizeOptions(options)
	if err != nil {
		return nil, nil, Options{}, err
	}
	bootstrapContext, cancel, err := privateBootstrapContext(ctx, normalized.ObservationTimeout)
	if err != nil {
		return nil, nil, Options{}, err
	}
	return bootstrapContext, cancel, normalized, nil
}

// privateProbeOptions preserves an explicit caller control deadline. Readiness
// commands remain individually bounded by Options.ObservationTimeout, while a
// caller that owns a full private-supervisor transition does not lose most of
// its budget merely by observing the generation before taking that transition.
func privateProbeOptions(ctx context.Context, options Options) (context.Context, context.CancelFunc, Options, error) {
	if ctx == nil {
		return nil, nil, Options{}, context.Canceled
	}
	normalized, err := normalizeOptions(options)
	if err != nil {
		return nil, nil, Options{}, err
	}
	if _, bounded := ctx.Deadline(); bounded {
		return ctx, func() {}, normalized, nil
	}
	probeContext, cancel, err := privateBootstrapContext(ctx, normalized.ObservationTimeout)
	if err != nil {
		return nil, nil, Options{}, err
	}
	return probeContext, cancel, normalized, nil
}

func privateBootstrapContext(ctx context.Context, observationTimeout time.Duration) (context.Context, context.CancelFunc, error) {
	if ctx == nil {
		return nil, nil, context.Canceled
	}
	const maxDuration = time.Duration(1<<63 - 1)
	if observationTimeout <= 0 || observationTimeout > maxDuration/privateBootstrapObservationPhases {
		return nil, nil, protocol.ErrConfiguration
	}
	bootstrapContext, cancel := context.WithTimeout(ctx, observationTimeout*privateBootstrapObservationPhases)
	return bootstrapContext, cancel, nil
}

func (c *Client) privateControlContext(ctx context.Context) (context.Context, context.CancelFunc, error) {
	if c == nil {
		return nil, nil, protocol.ErrConfiguration
	}
	if ctx == nil {
		return nil, nil, context.Canceled
	}
	timeout := PrivateControlTimeout(c.options)
	if timeout <= 0 {
		return nil, nil, protocol.ErrConfiguration
	}
	controlContext, cancel := context.WithTimeout(ctx, timeout)
	return controlContext, cancel, nil
}
