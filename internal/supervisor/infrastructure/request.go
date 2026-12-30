package infrastructure

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contactio"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	replypolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/reply"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/restartrequest"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/workslots"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	residentcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/retained"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

type acceptedOwnerWork struct {
	request           ownerframe.OwnerRequest
	operation         Operation
	selected          infralaunch.LaunchContext
	selectedReference infralaunch.LaunchContextReference
}

func (s *ownerServer) handleConnection(parent context.Context, connection *net.UnixConn) {
	defer s.finishConnection(connection)
	if err := connection.SetDeadline(time.Now().Add(contactio.FrameReadTimeout)); err != nil {
		s.connectionFault(err)
		return
	}
	request, stop, upgrade, err := ownerframe.ReadOwnerControlFrame(bufio.NewReader(connection))
	if err != nil {
		if errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return
		}
		s.connectionFault(err)
		return
	}
	if stop.StopProtocol != 0 {
		s.handleStopConnection(parent, connection, stop)
		return
	}
	if upgrade.Protocol != 0 {
		s.handleUpgradeConnection(parent, connection, upgrade)
		return
	}
	// This request owns its finite wire deadline. Socket loss does not cancel
	// accepted work; no transport context is retained by the canonical operation.
	ctx, cancel, err := contactio.Context(parent, request)
	if err != nil {
		s.connectionFault(err)
		return
	}
	defer cancel()
	deadline, _ := ctx.Deadline() // contactio.Context requires a finite deadline.
	if err = s.setRequestDeadline(connection, deadline); err != nil {
		s.connectionFault(err)
		return
	}
	work, err := s.acceptWork(ctx, connection, request)
	if err != nil {
		s.refuseOwnerWork(ctx, connection, request, err)
		return
	}

	s.respondToWork(ctx, connection, work)
}

func (s *ownerServer) respondToWork(ctx context.Context, connection *net.UnixConn, work acceptedOwnerWork) {
	reply, initialResult := s.executeWork(ctx, work)
	s.operationAnswered(connection)
	if err := s.writeReply(connection, reply); err != nil {
		s.connectionFault(err)
	} else if initialResult {
		s.deliverInitialResult()
	}
}

// Cleanup-owning error wrappers retain their actual owner graph. Once one
// appears, close admission atomically before releasing its operation slot.
// At most the already-admitted operations can add further retained failures.
// Ordinary diagnostics remain bounded independently and never prove closure.
func (s *ownerServer) connectionFault(err error) {
	retained := residentcleanup.Retains(err)
	s.mu.Lock()
	if s.requestDiagnostic == nil {
		s.requestDiagnostic = ownerServerError{err}
	}
	if retained {
		s.closing = true
		s.cleanupFailure = errors.Join(s.cleanupFailure, ownerServerError{err})
	}
	s.mu.Unlock()
	if retained {
		s.stopAccepting()
	}
}

func (s *ownerServer) acceptWork(ctx context.Context, connection *net.UnixConn, request ownerframe.OwnerRequest) (acceptedOwnerWork, error) {
	intent, assumption, publication, operation, err := s.readResident(ctx)
	if err != nil {
		return acceptedOwnerWork{}, err
	}
	if err = peerauth.Request(ctx, connection, intent, assumption, publication, request); err != nil {
		return acceptedOwnerWork{}, err
	}
	if err = restartrequest.Validate(operation.Intent(), request); err != nil {
		return acceptedOwnerWork{}, err
	}
	work := acceptedOwnerWork{request: request, operation: operation}
	if ownerframe.OwnPreparationAction(request.Action) || request.Action == ownerframe.OwnerRuntimeRestartPreflight {
		work.selected, work.selectedReference, err = resolveSelectedContext(ctx, s.journal, operation.defaultContextReference(), request.Context)
		if err != nil {
			return acceptedOwnerWork{}, err
		}
		if request.Action == ownerframe.OwnerRuntimeRestartPreflight && work.selectedReference != operation.defaultContextReference() {
			return acceptedOwnerWork{}, infraorigin.ErrIdentity
		}
	}
	// Native/record authentication and context reads precede the atomic closing
	// decision. No host work executes before this registration succeeds.
	if err = s.checkInitialRequest(work); err != nil {
		return acceptedOwnerWork{}, err
	}
	if err = s.admitConnection(connection, request.Action); err != nil {
		return acceptedOwnerWork{}, err
	}
	return work, nil
}

func (s *ownerServer) readResident(ctx context.Context) (infrastartup.StartupIntent, infrastartup.StartupAssumption, infrastartup.OwnerPublication, Operation, error) {
	e := s.entry
	e.mu.Lock()
	defer e.mu.Unlock()
	var assumption infrastartup.StartupAssumption
	var publication infrastartup.OwnerPublication
	if e.closed || e.journal == nil || e.lease == nil {
		return infrastartup.StartupIntent{}, assumption, publication, Operation{}, os.ErrClosed
	}
	intent := e.operation.Intent()
	err := e.journal.withOpen(ctx, func() error {
		return e.lease.WithHeld(ctx, func() error {
			var err error
			assumption, publication, err = e.residentRecordsHeld(ctx)
			return err
		})
	})
	return intent, assumption, publication, e.operation, err
}

func (s *ownerServer) executeWork(ctx context.Context, work acceptedOwnerWork) (ownerframe.OwnerReply, bool) {
	reply := ownerframe.ReplyFor(work.request, ownerframe.OwnerOK)
	switch work.request.Action {
	case ownerframe.OwnerStatus:
		// Status confirms authenticated resident contact, never daemon readiness.
	case ownerframe.OwnerRuntimeRestartPreflight:
		return s.executeRuntimeRestartPreflight(ctx, work, reply), false
	case ownerframe.OwnerEnsureOwn, ownerframe.OwnerRecoverSaved, ownerframe.OwnerPrepareContinuation, ownerframe.OwnerMigrateOwn, ownerframe.OwnerRuntimeRestart:
		return s.executeOwnPreparation(ctx, work, reply)
	case ownerframe.OwnerEnsureOther:
		return s.executeOtherPreparation(ctx, work, reply), false
	default:
		reply.Code = ownerframe.OwnerIncompatible
	}
	return reply, false
}

func (s *ownerServer) executeOwnPreparation(ctx context.Context, work acceptedOwnerWork, reply ownerframe.OwnerReply) (ownerframe.OwnerReply, bool) {
	outcome, replayed, err := s.preparationForRequest(ctx, work)
	if outcome == (infrapreparation.PreparationOutcome{}) {
		s.failReply(&reply, err)
		return reply, false
	}
	reply.Code, reply.Disposition = ownerframe.OwnerReplyCode(outcome.Condition), outcome.Disposition
	reply.Report, reply.Failure = outcome.Report, outcome.Failure
	reply.RuntimeRestart = outcome.RuntimeRestart
	reply.Target = infraorigin.Record{Root: work.operation.Intent().Inputs.Root, RootID: work.operation.Intent().Inputs.RootID}
	reply.Startup = work.request.Owner
	return reply, replayed
}

func (s *ownerServer) failReply(reply *ownerframe.OwnerReply, err error) {
	reply.Code = ownerframe.OwnerFault
	if residentcleanup.Retains(err) {
		s.connectionFault(err)
		return
	}
	if code, quiet := replypolicy.QuietFailureCode(*reply, err, s.host.ClassifyPreparation(err)); quiet {
		reply.Code = code
		return
	}
	s.connectionFault(err)
	reply.Code = replypolicy.FailureCode(*reply, err)
}

// Serialize deadline extension with closing so an incomplete connection cannot
// overwrite the stop-admission wakeup and delay draining.
func (s *ownerServer) setRequestDeadline(connection *net.UnixConn, deadline time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return os.ErrClosed
	}
	return connection.SetDeadline(deadline)
}

// Busy is an authenticated, exact-subject non-admission result. Its bounded
// transport write never extends the original request's finite deadline.
func (s *ownerServer) setBusyDeadline(connection *net.UnixConn, ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return os.ErrClosed
	}
	return connection.SetWriteDeadline(contactio.BusyDeadline(ctx))
}

func (s *ownerServer) refuseOwnerWork(ctx context.Context, connection *net.UnixConn, request ownerframe.OwnerRequest, err error) {
	reply := ownerframe.ReplyFor(request, ownerframe.OwnerRefused)
	switch {
	case residentcleanup.Retains(err):
		s.connectionFault(err)
	case workslots.BusyOnly(err):
		reply.Code = ownerframe.OwnerBusy
	default:
		s.connectionFault(err)
		if errors.Is(err, context.DeadlineExceeded) {
			reply.Code = ownerframe.OwnerTimeout
		}
	}
	if reply.Code == ownerframe.OwnerBusy {
		if deadlineErr := s.setBusyDeadline(connection, ctx); deadlineErr != nil {
			s.connectionFault(deadlineErr)
			return
		}
	}
	if writeErr := ownerframe.WriteOwnerFrame(connection, reply); writeErr != nil {
		s.connectionFault(writeErr)
	}
}
