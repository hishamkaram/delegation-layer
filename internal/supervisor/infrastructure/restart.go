package infrastructure

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/reconciliation"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func (s *ownerServer) executeRuntimeRestartPreflight(ctx context.Context, work acceptedOwnerWork, reply ownerframe.OwnerReply) ownerframe.OwnerReply {
	custody, err := s.host.ObserveRuntimeRestartCustody(ctx, work.operation, work.selected.Clone(), s.waits)
	if invalid := custody.Validate(); invalid != nil {
		err = errors.Join(err, invalid)
	}
	if err != nil {
		custody = infrarestart.RuntimeRestartCustodyUnknown
		reply.Code = ownerframe.OwnerFault
		s.connectionFault(err)
	}
	reply.RestartPreflight = infrarestart.RuntimeRestartPreflight{
		Protocol: infraprotocol.RuntimeRestartProtocolVersion,
		From:     infrarestart.RuntimeRestartReference{RootID: work.request.RootID, Startup: work.request.Owner},
		Custody:  custody, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	return reply
}

// The control journal remains authoritative. This server-owned gate is derived
// only from its validated runtime observations, and is cleared by a verified
// Ready result. It admits same-From reconciliation, never ordinary mutations.
func (s *ownerServer) observeRuntimePreparation(from infrastartup.StartupReference, outcome infrapreparation.PreparationOutcome, cause error) {
	failure := outcome.Failure
	if outcome == (infrapreparation.PreparationOutcome{}) && cause != nil {
		failure = s.host.ClassifyPreparation(cause)
	}
	safe := reconciliation.Safe(failure, cause, outcome.Condition)
	s.mu.Lock()
	stop := s.restarts.Observe(from, outcome, safe, func() infrastartup.InitialOperation {
		if s.entry == nil {
			return infrastartup.InitialOperation{}
		}
		return s.entry.operation.Intent().Inputs.Initial
	})
	if stop {
		s.closing = true
	}
	s.mu.Unlock()
	if stop {
		s.stopAccepting()
	}
}

func (s *ownerServer) keepsRuntimeReconciliation() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closing && s.restarts.Active()
}
