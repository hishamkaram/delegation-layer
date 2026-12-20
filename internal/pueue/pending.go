package pueue

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/versionprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func reapReadyPending(ctx context.Context, pending *Pending) (CommandResult, error) {
	return transport.AwaitPending(ctx, pending)
}

func awaitReadyPending(ctx context.Context, client *Client, pending *Pending) (CommandResult, error) {
	for pending != nil {
		result, contextErr := reapReadyPending(ctx, pending)
		if contextErr != nil && transport.PendingFrom(contextErr) != nil {
			return result, contextErr
		}
		if !pending.VersionProbe() {
			return commandstatus.ClassifyReady(result, result.Err)
		}
		if _, versionErr := versionprobe.Validate(result); versionErr != nil {
			return CommandResult{}, versionErr
		}
		status, statusErr := client.statusAfterVerifiedVersion(ctx)
		if statusErr == nil {
			return status, nil
		}
		if next := transport.PendingFrom(statusErr); next != nil {
			pending = next
			continue
		}
		return status, statusErr
	}
	return CommandResult{}, nil
}

func classifyReadyProcess(result CommandResult) (error, bool) {
	if result.Err == nil {
		return nil, false
	}
	err := prooferr.Classify(protocol.ErrBinding, result.Err)
	return err, result.Started && result.ExitCode != 0
}

func processReadyPending(ctx context.Context, client *Client, lastErr error, pending *Pending) (error, bool) {
	result, contextErr := awaitReadyPending(ctx, client, pending)
	if contextErr != nil {
		return errors.Join(lastErr, contextErr), true
	}
	if processErr, retry := classifyReadyProcess(result); processErr != nil {
		if retry {
			return processErr, false
		}
		return processErr, true
	}
	return client.validateReadyResult(result), true
}

func (c *Client) awaitPendingForControl(ctx context.Context, pending *Pending) (CommandResult, error) {
	if ctx == nil {
		return CommandResult{}, context.Canceled
	}
	timeout := c.options.ObservationTimeout
	if timeout <= 0 {
		timeout = DefaultObservationTimeout
	}
	waitContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return transport.AwaitPending(waitContext, pending)
}

// settlePendingControlObservation gives an exact task control one bounded
// chance to finish a read-only observation before it decides whether to mutate
// its saved numeric target. Callers must pass only reconciliation functions:
// a mutation that becomes pending is never retried here.
func settlePendingControlObservation[T any](c *Client, ctx context.Context, observe func(context.Context) (T, error)) (T, error) {
	var zero T
	if c == nil || observe == nil {
		return zero, protocol.ErrConfiguration
	}
	observation, err := observe(ctx)
	pending := transport.PendingFrom(err)
	if pending == nil {
		return observation, err
	}
	if _, waitErr := c.awaitPendingForControl(ctx, pending); waitErr != nil {
		return observation, errors.Join(protocol.ErrUnknown, waitErr)
	}
	return observe(ctx)
}
