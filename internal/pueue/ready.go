package pueue

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/versionprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Ready verifies that the configured daemon accepts a bounded status request
// with the queue schema required by this client. An empty queue is healthy.
func (c *Client) Ready(ctx context.Context) error {
	result, err := c.readyCommand(ctx)
	if err != nil {
		return versionprobe.BindingError(err)
	}
	return c.validateReadyResult(result)
}

// readyCommand validates the binding immediately before the status probe.
// Version discovery belongs to Bind. Every control validates selected
// executable metadata and configuration before the actual protocol command.
func (c *Client) readyCommand(ctx context.Context) (CommandResult, error) {
	return c.statusAfterVerifiedVersion(ctx)
}

func (c *Client) statusAfterVerifiedVersion(ctx context.Context) (CommandResult, error) {
	if err := ctx.Err(); err != nil {
		return CommandResult{}, err
	}
	if err := c.verifyBinding(); err != nil {
		return CommandResult{}, err
	}
	result, err := c.command(ctx, nil, "status", "--json")
	return commandstatus.ClassifyReady(result, err)
}

// groupAfterVerifiedBinding observes only Pueue's bounded group state after
// verifying the saved executable and configuration binding. Private supervisor
// lifecycle controls use this instead of a queue-wide status response when
// they need liveness and ordinary-group scheduling facts, not task rows.
func (c *Client) groupAfterVerifiedBinding(ctx context.Context) (CommandResult, error) {
	if err := ctx.Err(); err != nil {
		return CommandResult{}, err
	}
	if err := c.verifyBinding(); err != nil {
		return CommandResult{}, err
	}
	return c.command(ctx, nil, "group", "--json")
}

func (c *Client) validateReadyResult(result CommandResult) error {
	if result.Err != nil {
		return prooferr.Classify(protocol.ErrBinding, result.Err)
	}
	if _, err := commandstatus.Snapshot(result, c.runtimeBinding.ObservedVersion); err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}

func waitReady(ctx context.Context, client *Client, timeout time.Duration) error {
	return waitPrivateReady(ctx, client, timeout, true)
}

func waitPrivateReady(ctx context.Context, client *Client, timeout time.Duration, cleanupSuccessful bool) error {
	return waitPrivateReadyWithProbe(ctx, client, timeout, cleanupSuccessful, client.Ready)
}

// Both purposes share command completion, natural pending ownership and polls.
// The caller selects only its error projection at the verified readiness edge.
func waitPrivateReadyWithProbe(ctx context.Context, client *Client, timeout time.Duration, cleanupSuccessful bool, probe func(context.Context) error) error {
	if ctx == nil {
		return context.Canceled
	}
	if timeout <= 0 {
		return protocol.ErrConfiguration
	}
	var lastErr error
	cleaned := false
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		attemptErr, done := waitReadyAttempt(ctx, client, timeout, probe)
		if attemptErr == nil {
			return nil
		}
		lastErr = attemptErr
		if retry, cleanErr := client.cleanupStatusOverflow(ctx, lastErr, cleanupSuccessful, cleaned); cleanErr != nil {
			return errors.Join(lastErr, cleanErr)
		} else if retry {
			cleaned = true
			continue
		}
		if done {
			return lastErr
		}
		select {
		case <-ctx.Done():
			return errors.Join(lastErr, ctx.Err())
		case <-ticker.C:
		}
	}
}

func waitReadyAttempt(ctx context.Context, client *Client, timeout time.Duration, probe func(context.Context) error) (error, bool) {
	readyContext, cancel := context.WithTimeout(ctx, timeout)
	err := probe(readyContext)
	cancel()
	if err == nil {
		return nil, true
	}
	if pending := transport.PendingFrom(err); pending != nil {
		return processReadyPending(ctx, client, err, pending)
	}
	return err, false
}

// privateClientReadySnapshotWithCleanup projects the endpoint observation onto
// the existing observer contract: absent is (false, nil) and a refusal is its
// typed ErrBinding error.
func privateClientReadySnapshotWithCleanup(ctx context.Context, client *Client, cleanupSuccessful bool) (queuestatus.QueueSnapshot, bool, error) {
	snapshot, observation, err := privateClientObserveSnapshot(ctx, client, cleanupSuccessful)
	if err != nil {
		return queuestatus.QueueSnapshot{}, false, err
	}
	return snapshot, observation.ready(), observation.projectedError()
}

func privateClientObserveSnapshot(ctx context.Context, client *Client, cleanupSuccessful bool) (queuestatus.QueueSnapshot, PrivateEndpointObservation, error) {
	if client == nil {
		return queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, protocol.ErrConfiguration
	}
	cleaned := false
	for {
		result, err := privateReadyAttempt(ctx, client)
		if err != nil {
			if observation, handled, endpointErr := privateReadyEndpointFailure(ctx, client, result, err); handled {
				return queuestatus.QueueSnapshot{}, observation, endpointErr
			}
			if retry, cleanErr := client.cleanupStatusOverflow(ctx, err, cleanupSuccessful, cleaned); cleanErr != nil {
				return queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, errors.Join(err, cleanErr)
			} else if retry {
				cleaned = true
				continue
			}
			return queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, prooferr.Classify(protocol.ErrBinding, err)
		}
		if err = client.validateReadyResult(result); err != nil {
			return queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, prooferr.Classify(protocol.ErrBinding, err)
		}
		snapshot, err := commandstatus.Snapshot(result, client.runtimeBinding.ObservedVersion)
		if err != nil {
			return queuestatus.QueueSnapshot{}, PrivateEndpointObservation{}, prooferr.Classify(protocol.ErrBinding, err)
		}
		return snapshot, PrivateEndpointObservation{state: PrivateEndpointReady}, nil
	}
}

func privateReadyAttempt(ctx context.Context, client *Client) (CommandResult, error) {
	result, err := client.readyCommand(ctx)
	if pending := transport.PendingFrom(err); pending != nil {
		return awaitReadyPending(ctx, client, pending)
	}
	return result, err
}

// privateClientObserveGroups verifies the private endpoint through Pueue's
// bounded group response. Lifecycle admission needs only daemon liveness and
// group scheduling facts; it must not deserialize every task row while a large
// private queue is active.
func privateClientObserveGroups(ctx context.Context, client *Client) (map[string]queuestatus.Group, PrivateEndpointObservation, error) {
	if client == nil {
		return nil, PrivateEndpointObservation{}, protocol.ErrConfiguration
	}
	groups, result, err := client.privateGroups(ctx)
	if err == nil {
		return groups, PrivateEndpointObservation{state: PrivateEndpointReady}, nil
	}
	if transport.PendingFrom(err) != nil {
		return nil, PrivateEndpointObservation{}, err
	}
	if observation, handled, endpointErr := privateReadyEndpointFailure(ctx, client, result, err); handled {
		return nil, observation, endpointErr
	}
	return nil, PrivateEndpointObservation{}, prooferr.Classify(protocol.ErrBinding, err)
}

func (c *Client) privateGroups(ctx context.Context) (map[string]queuestatus.Group, CommandResult, error) {
	result, err := c.groupAfterVerifiedBinding(ctx)
	if pending := transport.PendingFrom(err); pending != nil {
		result, err = transport.AwaitPending(ctx, pending)
	}
	if err != nil {
		return nil, result, err
	}
	groups, err := commandstatus.Groups(result)
	return groups, result, err
}

// privateReadyEndpointFailure is the only producer of absent and refused
// observations. A nonzero liveness command is absent or refused only when it
// is a clean ordinary completion and the exact Unix socket proves that state.
// Any other command, capture, parse, or probe fault stays an operational error
// even when the socket is absent, and a live endpoint with an incompatible
// response is never mistaken for a stopped daemon.
func privateReadyEndpointFailure(ctx context.Context, client *Client, result CommandResult, err error) (observation PrivateEndpointObservation, handled bool, resultErr error) {
	if !result.Started || result.ExitCode == 0 {
		return PrivateEndpointObservation{}, false, nil
	}
	unavailable, refused, probeErr := client.endpointProbe(ctx)
	if probeErr != nil {
		return PrivateEndpointObservation{}, true, errors.Join(err, probeErr)
	}
	if (unavailable || refused) && privateRefusalCompletion(result, err) {
		state := PrivateEndpointRefused
		if unavailable {
			state = PrivateEndpointAbsent
		}
		return PrivateEndpointObservation{state: state, cause: err}, true, nil
	}
	return PrivateEndpointObservation{}, true, prooferr.Classify(protocol.ErrBinding, err)
}
