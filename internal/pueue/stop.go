package pueue

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandclass"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/stoproute"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// StopResult keeps request, routing, acknowledgment and observation separate.
// Acknowledged is nil when there is no completed response.
type StopResult struct {
	Requested     bool
	Matched       bool
	Attempted     bool
	Action        string
	NumericTaskID *int64
	Acknowledged  *bool
	InFlight      bool
	ObservedState protocol.State
	Message       string
	Pending       *Pending
}

// Stop routes one immutable request to exactly one freshly revalidated job.
// A request without an already-bound numeric target remains unknown forever;
// discovering a later target requires a separately authorized new request.
func (c *Client) Stop(ctx context.Context, permit *taskdir.StopPermit) (StopResult, error) {
	return c.withPrivateStop(ctx, func(controlContext context.Context) (StopResult, error) {
		return c.stopLocked(controlContext, permit)
	})
}

// withPrivateStop keeps exact identity observation and a numeric mutation in
// one exclusive scope. Pueue reuses removed IDs; submissions and cleanup must
// not change the target between those two operations. Pending errors retain
// the same lock until the command settles.
func (c *Client) withPrivateStop(ctx context.Context, stop func(context.Context) (StopResult, error)) (StopResult, error) {
	result := StopResult{ObservedState: protocol.StateUnknown}
	controlContext, cancel, err := c.privateControlContext(ctx)
	if err != nil {
		return result, err
	}
	defer cancel()
	err = c.withPrivateBootstrapLock(controlContext, func(lockedContext context.Context) error {
		result, err = stop(lockedContext)
		return err
	})
	return result, err
}

func (c *Client) stopLocked(ctx context.Context, permit *taskdir.StopPermit) (StopResult, error) {
	result := StopResult{ObservedState: protocol.StateUnknown}
	if permit == nil {
		return result, task.ErrInvalidPermit
	}
	request, err := permit.Request()
	if err != nil {
		return result, err
	}
	result.Requested = true
	if request.Supervisor != c.binding {
		return result, protocol.ErrBinding
	}
	if request.NumericTaskID == nil {
		return result, fmt.Errorf("%w: stop request has no saved numeric target", protocol.ErrUnknown)
	}
	id := *request.NumericTaskID
	result.NumericTaskID = &id
	identity := protocol.Identity{RootID: request.RootID, TaskID: request.TaskID, SpecSHA256: request.SpecSHA256, MetaSHA256: request.MetaSHA256, NumericTaskID: &id}
	observation, err := settlePendingControlObservation(c, ctx, func(controlContext context.Context) (queueobservation.Observation, error) {
		return c.Reconcile(controlContext, identity)
	})
	result.Pending = transport.PendingFrom(err)
	result.InFlight = result.Pending != nil
	if err != nil {
		return result, err
	}
	result.Matched, result.ObservedState = observation.Matched, observation.State
	if !observation.Matched {
		return result, protocol.ErrUnknown
	}
	return c.stopMatched(ctx, permit, result)
}

func (c *Client) stopMatched(ctx context.Context, permit *taskdir.StopPermit, result StopResult) (StopResult, error) {
	return c.applyMatchedStop(ctx, result, func() error { return permit.Consume() }, nil)
}

// applyMatchedStop rechecks the live binding under the same exclusive lease,
// then consumes the matching permit at command start. Only inspection stops
// clear an event registration before a queued row is removed.
func (c *Client) applyMatchedStop(ctx context.Context, result StopResult, consumePermit func() error, clearEvent func(context.Context, ...int64) error) (StopResult, error) {
	action, actionErr := stoproute.Action(result.ObservedState)
	if actionErr != nil || action == "" {
		return result, actionErr
	}
	result.Action = action
	// Recheck immutable files after the external observation, without replacing it
	// with an add, fallback endpoint or second mutation attempt.
	current, err := c.readBinding()
	if err != nil || current != c.runtimeBinding {
		return result, prooferr.Classify(protocol.ErrBinding, err)
	}
	if clearEvent != nil && action == "remove" {
		if err = clearEvent(ctx, *result.NumericTaskID); err != nil {
			return result, err
		}
	}
	consume := func() error {
		if consumeErr := consumePermit(); consumeErr != nil {
			return consumeErr
		}
		result.Attempted = true
		return nil
	}
	command, err := c.command(ctx, consume, result.Action, strconv.FormatInt(*result.NumericTaskID, 10))
	if p := transport.PendingFrom(err); p != nil {
		result.Pending, result.InFlight = p, true
		return result, err
	}
	if !result.Attempted {
		return result, err
	}
	result.Acknowledged = commandclass.Acknowledgment(command, err)
	if result.Acknowledged != nil && *result.Acknowledged {
		result.Message = "supervisor acknowledged request; termination remains separately observed"
	} else if result.Acknowledged != nil && !*result.Acknowledged {
		result.Message = "supervisor request failed or was refused; termination remains unknown"
	}
	return result, err
}
