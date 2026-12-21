package infrastructure

import (
	"context"
	"errors"
	"os"
	"time"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/initialresult"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/workslots"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// prepareInitial retains the original startup deadline; live owner RPCs use
// their own finite request deadlines and never renew this initial preparation.
func (s *ownerServer) prepareInitial(ctx context.Context) (disposition infradisposition.Disposition, resultErr error) {
	if s == nil {
		return disposition, os.ErrInvalid
	}
	if s.entry.operation.Intent().Inputs.Initial.Kind == infrastartup.InitialUpgradePreflight {
		return infradisposition.Disposition{}, s.prepareUpgradePreflight(ctx)
	}
	var outcome infrapreparation.PreparationOutcome
	dispatched := false
	defer func() {
		if !dispatched && outcome == (infrapreparation.PreparationOutcome{}) {
			outcome = s.initialFailure(resultErr)
		}
		s.completeInitial(outcome, resultErr)
	}()
	if ctx == nil {
		return disposition, os.ErrInvalid
	}
	deadline, err := infraprotocol.CanonicalStartupTime(s.entry.operation.Intent().Deadline)
	if err != nil {
		return disposition, err
	}
	operation, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if err = operation.Err(); err != nil {
		return disposition, err
	}
	if err = s.registerInitial(); err != nil {
		return disposition, err
	}
	defer s.finishInitial()
	selected, reference, err := resolveSelectedContext(operation, s.journal, s.entry.operation.defaultContextReference(), infralaunch.LaunchContextReference{})
	if err != nil {
		return disposition, err
	}
	initial := s.entry.operation.Intent().Inputs.Initial
	startup, err := infrastartup.ReferenceStartup(s.entry.operation.Intent())
	if err != nil {
		return disposition, err
	}
	work := acceptedOwnerWork{operation: s.entry.operation, selected: selected, selectedReference: reference, request: ownerframe.OwnerRequest{Owner: startup, Action: ownerframe.PreparationAction(initial), Source: initial.Source, RestartFrom: initial.RestartFrom}}
	dispatched = true
	outcome, resultErr = s.executePreparation(operation, work)
	return outcome.Disposition, resultErr
}

// The server mutex owns completion and delivery. Intent remains the sole owner
// of the immutable purpose, context and original deadline.
// The runtime prepares once; that call's defer publishes completion once.
func (s *ownerServer) completeInitial(outcome infrapreparation.PreparationOutcome, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if outcome != (infrapreparation.PreparationOutcome{}) {
		reference, referenceErr := infrastartup.ReferenceStartup(s.entry.operation.Intent())
		if referenceErr != nil {
			outcome, err = infrapreparation.PreparationOutcome{}, errors.Join(err, referenceErr)
		} else {
			outcome.Startup = reference
		}
	}
	s.result.Complete(outcome, err, s.closing, s.restarts.Active())
}

func (s *ownerServer) checkInitialRequest(work acceptedOwnerWork) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if work.request.InitialResultFor != (infrastartup.StartupReference{}) && !initialresult.Matches(work.request, work.operation.Intent().Inputs, work.selectedReference) {
		if s.entry.operation.Intent().Inputs.Initial.Kind == infrastartup.InitialUpgradePreflight {
			return infraprotocol.ErrOwnerIncompatible
		}
		return infraorigin.ErrIdentity
	}
	if !s.restarts.Allows(work.request) {
		return workslots.ErrBusy
	}
	if s.result.Terminal() && !initialresult.Matches(work.request, work.operation.Intent().Inputs, work.selectedReference) {
		return workslots.ErrBusy
	}
	return nil
}

func (s *ownerServer) preparationForRequest(ctx context.Context, work acceptedOwnerWork) (infrapreparation.PreparationOutcome, bool, error) {
	if work.request.InitialResultFor == (infrastartup.StartupReference{}) {
		s.mu.Lock()
		terminal := s.result.Terminal()
		s.mu.Unlock()
		if terminal {
			return infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationBusy, Startup: work.request.Owner}, false, infraprotocol.ErrOwnerBusy
		}
		outcome, err := s.executePreparation(ctx, work)
		return outcome, false, err
	}
	select {
	case <-s.result.Done():
	case <-ctx.Done():
		return s.initialFailure(ctx.Err()), false, ctx.Err()
	}
	s.mu.Lock()
	result := s.result.Read()
	s.mu.Unlock()
	outcome, err := result.Outcome, result.Cause
	if outcome == (infrapreparation.PreparationOutcome{}) {
		return outcome, false, err
	}
	if work.request.PreparationOperation().Normalized() == (infrastartup.InitialOperation{}) && err == nil {
		outcome, err = s.executePreparation(ctx, work)
		return outcome, false, err
	}
	return outcome, true, err
}

func (s *ownerServer) deliverInitialResult() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.result.Acknowledge()
}

// Failed or partial writes leave delivery pending. Existing admitted writers
// drain normally after the runtime stops new admission.
func (s *ownerServer) awaitInitialHandoff(ctx context.Context) bool {
	s.mu.Lock()
	terminal := s.result.Terminal()
	s.mu.Unlock()
	if !terminal {
		return false
	}
	deadline, err := infraprotocol.CanonicalStartupTime(s.entry.operation.Intent().Deadline)
	if err != nil {
		return false
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-s.result.Delivered():
	case <-s.admissionStopped:
	case <-timer.C:
	case <-ctx.Done():
	}
	return true
}
