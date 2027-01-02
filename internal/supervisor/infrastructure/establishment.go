package infrastructure

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/launchselection"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	residentcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/retained"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func (s *ownerServer) executeOtherPreparation(ctx context.Context, work acceptedOwnerWork, reply ownerframe.OwnerReply) ownerframe.OwnerReply {
	established, err := s.prepareOtherRoot(ctx, work)
	reply.Startup, reply.InitialResultFor = established.Owner, established.InitialResultFor
	if err != nil {
		s.failReply(&reply, err)
	}
	return reply
}

// Capture A's environment before opening ANY B resource. No A
// guard survives capture. Accepted server work remains registered throughout B
// establishment, publication observation and parent cleanup. Preparation belongs
// to the client's direct, bound B request.
func (s *ownerServer) prepareOtherRoot(ctx context.Context, work acceptedOwnerWork) (established infrapreparation.EstablishedOwner, resultErr error) {
	if work.request.Initial.Kind == infrastartup.InitialRuntimeRestart {
		return established, infraprotocol.ErrOwnerRequest
	}
	starter, err := s.entry.captureOwnerProducer(ctx)
	if err != nil {
		return established, err
	}
	resources := &otherPreparationResources{}
	defer func() { resultErr = resources.finish(resultErr) }()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, work.request.Target.Root, predicate.Default())
	resources.reader = reader
	if err != nil {
		return established, err
	}
	pin, selected, err := launchselection.Target(ctx, reader, work.request)
	if err != nil {
		return established, err
	}
	target, err := taskdir.OpenStoreWithPredicatesContext(ctx, pin.Root(), predicate.Default())
	resources.target = target
	if err != nil {
		return established, err
	}
	current, err := target.PinRootContext(ctx)
	if err != nil {
		return established, err
	}
	if !pin.Equal(current) {
		return established, infraorigin.ErrIdentity
	}
	deadline, _ := ctx.Deadline() // Authenticated wire requests require one.
	source := capturedEstablishment{starter: starter, prepare: func(operation context.Context, _ *taskdir.Store) (string, error) {
		if err := operation.Err(); err != nil {
			return "", err
		}
		if err := work.operation.Validate(); err != nil {
			return "", err
		}
		if err := s.host.ValidateEstablishment(operation, target, work.request.Initial); err != nil {
			return "", err
		}
		return work.operation.Artifacts().Runner, nil
	}}
	attempt, establishErr := establishCaptured(ctx, target, EstablishmentRequest{Context: selected, Initial: work.request.Initial, Deadline: deadline}, source, producerNative{})
	resources.attempt = attempt
	return prepareEstablishedRoot(ctx, attempt, establishErr)
}

// A nonnil attempt retains cleanup authority even alongside a typed contact
// cause. Only the producer's fully closed nil-attempt result selects a live
// published owner without claiming an initial result.
func prepareEstablishedRoot(ctx context.Context, attempt *StartupAttempt, establishErr error) (infrapreparation.EstablishedOwner, error) {
	if attempt == nil {
		var contact *OwnerContactRequiredError
		if errors.As(establishErr, &contact) {
			return infrapreparation.EstablishedOwner{Owner: contact.Startup}, nil
		}
		return infrapreparation.EstablishedOwner{}, establishErr
	}
	reference := attempt.Reference()
	established := infrapreparation.EstablishedOwner{Owner: reference, InitialResultFor: reference}
	if establishErr != nil {
		return established, establishErr
	}
	err := attempt.WaitForContact(ctx)
	if startcontention.Only(err) {
		// The unfinished start belongs to another command, so none is named.
		return infrapreparation.EstablishedOwner{}, err
	}
	return established, err
}

// One accepted other-root operation owns its parent resources. Failure to close
// a borrower retains every dependency and transfers that actual owner graph in
// the error to the resident server; a reply/slot release never closes it by GC.
type otherPreparationResources struct {
	reader  *taskdir.ReadOnlyStore
	target  *taskdir.Store
	attempt *StartupAttempt
}

func (r *otherPreparationResources) finish(operationErr error) error {
	if cleanupErr := r.close(); cleanupErr != nil {
		done := make(chan struct{})
		close(done) // The synchronous Close attempt above has actually returned.
		var retained residentcleanup.ResidentCleanupCompletion = &otherPreparationCleanupError{resources: r, cause: cleanupErr, done: done}
		return errors.Join(operationErr, retained)
	}
	return operationErr
}

func (r *otherPreparationResources) close() error {
	if r.attempt != nil {
		if err := r.attempt.Close(); err != nil {
			return err
		}
		r.attempt = nil
	}
	if r.reader != nil {
		if err := r.reader.Close(); err != nil {
			return err
		}
		r.reader = nil
	}
	if r.target != nil {
		if err := r.target.Close(); err != nil {
			return err
		}
		r.target = nil
	}
	return nil
}

type otherPreparationCleanupError struct {
	resources *otherPreparationResources
	cause     error
	done      <-chan struct{}
}

func (*otherPreparationCleanupError) Error() string {
	return "infrastructure target cleanup unresolved"
}
func (e *otherPreparationCleanupError) Unwrap() error         { return e.cause }
func (*otherPreparationCleanupError) RetainsResidentCleanup() {}
func (e *otherPreparationCleanupError) CleanupDone() <-chan struct{} {
	return e.done
}
func (e *otherPreparationCleanupError) CleanupErr() error { return e.cause }
func (e *otherPreparationCleanupError) CleanupPending() bool {
	return e.resources.attempt != nil || e.resources.reader != nil || e.resources.target != nil
}
