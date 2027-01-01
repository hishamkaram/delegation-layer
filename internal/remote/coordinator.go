package remote

import (
	"context"
	"errors"
	"fmt"
	"time"

	peercheck "github.com/hishamkaram/delegation-layer/internal/remote/capability"
	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	obscache "github.com/hishamkaram/delegation-layer/internal/remote/observation"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const (
	DefaultTransferTimeout     = 15 * time.Minute
	DefaultTransferIdleTimeout = 30 * time.Second

	// The caller already has its answer and waits no longer than this for the
	// current state to be recorded.
	currentStateTimeout  = 10 * time.Second
	currentStateAttempts = 3
)

var ErrAdmissionRejected = prooferr.NewVerdict("remote admission was rejected before task creation")

type Coordinator struct {
	Exchange       connretry.Exchange
	Retry          connretry.RetryPolicy
	ResourceGuards resourceadmission.GuardPolicy
	support        peercheck.Support
}

// Dispatch writes send-intent before the first admitting request. A lost response
// switches every later attempt to existing-only reconciliation, even on restart.
func (c Coordinator) Dispatch(ctx context.Context, reference *Reference) (protocol.Response, error) {
	read, err := reference.readAdmission(ctx, true, true)
	if err != nil {
		return protocol.Response{}, err
	}
	if read.rejection != nil {
		return read.rejected(), ErrAdmissionRejected
	}
	intent, digest, brief := read.intent, read.digest, read.brief
	operation := protocol.Reconcile
	if !read.sent {
		operation = protocol.Admit
	}
	request := protocol.Request{IntentSHA256: digest, Version: protocol.ProtocolVersion, Operation: operation, Expected: &intent.Destination, Root: intent.Destination.Root, TaskID: intent.TaskID, Intent: &intent, Data: brief}
	if operation == protocol.Admit {
		c.support, err = c.support.Verify(ctx, c, c.ResourceGuards, intent.Destination, intent.Config)
		if err != nil {
			return protocol.Response{}, err
		}
		if c.ResourceGuards != (resourceadmission.GuardPolicy{}) {
			policy := c.ResourceGuards
			request.ResourceGuards = &policy
		}
		request.BeforeWrite = func() error {
			first, gateErr := reference.beginSend(ctx, digest)
			if gateErr != nil {
				return gateErr
			}
			if !first {
				return connretry.ErrAdmissionAlreadySent
			}
			return nil
		}
	}
	answer, err := c.ask(ctx, reference, request)
	response := answer.Response
	if response.TaskRecord == "not_created" {
		return response, prooferr.Classify(ErrAdmissionRejected, reference.recordRejection(ctx, digest, response))
	}
	if err != nil {
		return response, admissionUncertainty(ctx, reference, digest, err)
	}
	if err = reference.recordAcceptance(ctx, intent, digest, response); err != nil {
		if operation == protocol.Admit && !response.Existing {
			// Later attempts only look for the task, so keep this answer: a
			// refusal it carries is not reported again.
			response = c.cacheRemoteObservation(ctx, reference, request, answer)
		}
		return response, acceptanceReceiptFailure(ctx, reference, digest, err)
	}
	return c.cacheRemoteObservation(ctx, reference, request, answer), nil
}

func (c Coordinator) Reconcile(ctx context.Context, reference *Reference) (protocol.Response, error) {
	read, err := reference.readAdmission(ctx, true, false)
	if err != nil {
		return protocol.Response{}, err
	}
	if read.rejection != nil {
		return read.rejected(), ErrAdmissionRejected
	}
	intent, digest, brief := read.intent, read.digest, read.brief
	request := protocol.Request{Version: protocol.ProtocolVersion, Operation: protocol.Reconcile, IntentSHA256: digest, Expected: &intent.Destination, Root: intent.Destination.Root, TaskID: intent.TaskID, Intent: &intent, Data: brief}
	answer, err := c.ask(ctx, reference, request)
	response := answer.Response
	if response.TaskRecord == "not_created" {
		return response, prooferr.Classify(ErrAdmissionRejected, reference.recordRejection(ctx, digest, response))
	}
	if err != nil {
		return response, admissionUncertainty(ctx, reference, digest, err)
	}
	if err = reference.recordAcceptance(ctx, intent, digest, response); err != nil {
		return response, acceptanceReceiptFailure(ctx, reference, digest, err)
	}
	return c.cacheRemoteObservation(ctx, reference, request, answer), nil
}

func (c Coordinator) Observe(ctx context.Context, reference *Reference, operation protocol.Operation, after uint64, watchNanos int64) (protocol.Response, error) {
	if operation != protocol.Status && operation != protocol.Collect && operation != protocol.Events {
		return protocol.Response{}, fmt.Errorf("%w: not an observation", protocol.ErrProtocol)
	}
	intent, err := reference.ObserveIntent(ctx)
	if err != nil {
		return protocol.Response{}, err
	}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		return protocol.Response{}, err
	}
	request := protocol.Request{IntentSHA256: digest, Version: protocol.ProtocolVersion, Operation: operation, Expected: &intent.Destination, Root: intent.Destination.Root, TaskID: intent.TaskID, After: after, WatchNanos: watchNanos}
	answer, err := c.ask(ctx, reference, request)
	if err != nil {
		return answer.Response, err
	}
	return c.cacheRemoteObservation(ctx, reference, request, answer), nil
}

func (c Coordinator) Control(ctx context.Context, reference *Reference, operation protocol.Operation, control protocol.Control) (protocol.Response, error) {
	if err := c.requireReadable(ctx, reference, control); err != nil {
		return protocol.Response{}, err
	}
	control, err := reference.SaveControl(ctx, operation, control)
	if err != nil {
		return protocol.Response{}, err
	}
	intent, err := reference.Intent(ctx)
	if err != nil {
		return protocol.Response{}, err
	}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		return protocol.Response{}, err
	}
	sent, err := c.sendableControl(ctx, intent.Destination, control)
	if err != nil {
		return protocol.Response{}, err
	}
	request := protocol.Request{IntentSHA256: digest, Version: protocol.ProtocolVersion, Operation: operation, Expected: &intent.Destination, Root: intent.Destination.Root, TaskID: intent.TaskID, Control: &sent}
	answer, err := c.ask(ctx, reference, request)
	if err != nil {
		return answer.Response, err
	}
	response := c.cacheRemoteObservation(ctx, reference, request, answer)
	if control.HasAuthor() && !sent.HasAuthor() {
		response.Diagnostics = append(response.Diagnostics, author.NotRecorded)
	}
	return response, nil
}

// requireReadable refuses a reply without answers before it is saved when the
// destination's release rejects such a reply.
func (c Coordinator) requireReadable(ctx context.Context, reference *Reference, control protocol.Control) error {
	if !control.Unanswered() {
		return nil
	}
	intent, err := reference.Intent(ctx)
	if err != nil {
		return err
	}
	err = peercheck.Require(ctx, c, intent.Destination, peercheck.UnansweredReplyCapability)
	if errors.Is(err, peercheck.ErrCapabilityUnsupported) {
		return fmt.Errorf("the destination runs an earlier Delegate release that takes only answers; nothing was sent, so answer the question or upgrade that machine: %w", err)
	}
	return err
}

// sendableControl drops the author for a destination of the previous release,
// which rejects the field. The saved control keeps it.
func (c Coordinator) sendableControl(ctx context.Context, destination protocol.Identity, control protocol.Control) (protocol.Control, error) {
	if !control.HasAuthor() {
		return control, nil
	}
	err := peercheck.Require(ctx, c, destination, peercheck.InteractionVersionCapability)
	if errors.Is(err, peercheck.ErrCapabilityUnsupported) {
		return control.WithoutAuthor(), nil
	}
	return control, err
}

// recordAcceptance validates the destination's exact acceptance before writing
// its receipt. Conflicting immutable evidence cannot be repaired by another
// reconciliation; preserve the returned acceptance and report the local fault.
func acceptanceReceiptFailure(ctx context.Context, reference *Reference, digest string, cause error) error {
	if prooferr.DecisionIs(cause, task.ErrEvidenceFault) {
		return fmt.Errorf("persist verified remote acceptance: %w", cause)
	}
	return admissionUncertainty(ctx, reference, digest, cause)
}

// The durable before-write marker survives disconnects and process restarts.
// After it exists, an unverified response cannot prove that admission failed.
// Preserve the underlying failure without turning protocol errors into retries.
func admissionUncertainty(ctx context.Context, reference *Reference, digest string, cause error) error {
	sent, markerErr := reference.sendVisible(ctx, digest)
	if sent || markerErr != nil {
		return prooferr.JoinOutcome(protocol.ErrAcceptanceUnknown, cause, markerErr)
	}
	return cause
}

// ask sends one request about the reference's task and notes the facts the
// observation cache orders its answer by. A cache fault never stops the request:
// the answer then follows no kept observation, and the cache decides what that
// allows.
func (c Coordinator) ask(ctx context.Context, reference *Reference, request protocol.Request) (obscache.Answer, error) {
	preceding, err := reference.NewestObservation(ctx)
	if err != nil {
		preceding = 0
	}
	response, err := c.Call(ctx, request)
	return obscache.Answer{Response: response, Preceding: preceding, ReceivedAt: time.Now()}, err
}

// Observation records are a bounded cache, never admission or control authority.
// A cache fault must not erase a verified destination result after it settles,
// so the caller always gets the answer to its own request.
func (c Coordinator) cacheRemoteObservation(ctx context.Context, reference *Reference, request protocol.Request, answer obscache.Answer) protocol.Response {
	response := answer.Response
	placement, err := reference.Observe(ctx, answer)
	if err == nil && placement == obscache.Unordered {
		err = c.observeCurrent(ctx, reference, request)
	}
	if err != nil {
		response.Diagnostics = append(response.Diagnostics, "observation_cache_write_failed")
	}
	return response
}

// observeCurrent asks for the task's state after answers that cannot be ordered,
// such as a long poll that another command's answer overtook. Dropping one could
// leave a state that a later answer never corrects, like running after a time
// out. A plain status is short, so another answer rarely overlaps it as well.
func (c Coordinator) observeCurrent(ctx context.Context, reference *Reference, request protocol.Request) error {
	ctx, cancel := context.WithTimeout(ctx, currentStateTimeout)
	defer cancel()
	status := protocol.Request{IntentSHA256: request.IntentSHA256, Version: request.Version, Operation: protocol.Status, Expected: request.Expected, Root: request.Root, TaskID: request.TaskID}
	for range currentStateAttempts {
		answer, err := c.ask(ctx, reference, status)
		if err != nil {
			return err
		}
		placement, err := reference.Observe(ctx, answer)
		if err != nil || placement != obscache.Unordered {
			return err
		}
	}
	return errors.New("every answer about the current state overlapped another one")
}

// Call executes a typed preparation or transfer operation with bounded transport retries.
func (c Coordinator) Call(ctx context.Context, request protocol.Request) (protocol.Response, error) {
	return connretry.Call(ctx, c.Exchange, c.Retry, request)
}

// PrepareDispatch verifies override support before callers upload a snapshot.
// Existing rejections and recorded sends retain their existing recovery path.
// Dispatch enforces the same requirement for callers without a preparation step.
func (c Coordinator) PrepareDispatch(ctx context.Context, reference *Reference) (Coordinator, error) {
	read, err := reference.readAdmission(ctx, false, true)
	if err != nil {
		return c, err
	}
	if read.rejection != nil || read.sent {
		return c, nil
	}
	c.support, err = c.support.Verify(ctx, c, c.ResourceGuards, read.intent.Destination, read.intent.Config)
	return c, err
}
