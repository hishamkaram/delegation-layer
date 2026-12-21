package infrastructure

import (
	"context"
	"errors"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	replypolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/reply"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/restartrequest"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	residentcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/retained"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// The fixed dispatcher is shared by automatic startup and explicit fresh RPCs.
// Host cleanup has returned before classification or outcome publication.
func (s *ownerServer) dispatchPreparation(ctx context.Context, work acceptedOwnerWork) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, infrarestart.RuntimeRestartReport, error) {
	if err := restartrequest.Validate(work.operation.Intent(), work.request); err != nil {
		return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, infrarestart.RuntimeRestartReport{}, err
	}
	selected := work.selected.Clone()
	switch work.request.Action {
	case ownerframe.OwnerEnsureOwn:
		d, err := s.host.EnsureOwnRoot(ctx, work.operation, selected, s.entry.grant, s.waits)
		return d, infrapreparation.ManualMigrationReport{}, infrarestart.RuntimeRestartReport{}, err
	case ownerframe.OwnerPrepareContinuation:
		d, err := s.host.PrepareContinuation(ctx, work.operation, selected, work.request.Source, s.entry.grant, s.waits)
		return d, infrapreparation.ManualMigrationReport{}, infrarestart.RuntimeRestartReport{}, err
	case ownerframe.OwnerRecoverSaved:
		d, err := s.host.RecoverSaved(ctx, work.operation, selected, work.request.Source, s.entry.grant, s.waits)
		return d, infrapreparation.ManualMigrationReport{}, infrarestart.RuntimeRestartReport{}, err
	case ownerframe.OwnerMigrateOwn:
		d, r, err := s.host.MigrateOwnRoot(ctx, work.operation, selected, s.entry.grant, s.waits)
		return d, r, infrarestart.RuntimeRestartReport{}, err
	case ownerframe.OwnerRuntimeRestart:
		d, r, err := s.host.PrepareRuntimeRestart(ctx, work.operation, selected, work.request.RestartFrom, s.entry.grant, s.waits)
		return d, infrapreparation.ManualMigrationReport{}, r, err
	case ownerframe.OwnerStatus, ownerframe.OwnerEnsureOther, ownerframe.OwnerRuntimeRestartPreflight:
		return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, infrarestart.RuntimeRestartReport{}, infraorigin.ErrIdentity
	}
	return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, infrarestart.RuntimeRestartReport{}, infraorigin.ErrIdentity
}

func (s *ownerServer) executePreparation(ctx context.Context, work acceptedOwnerWork) (result infrapreparation.PreparationOutcome, resultErr error) {
	if work.request.Action == ownerframe.OwnerRuntimeRestart {
		defer func() { s.observeRuntimePreparation(work.request.RestartFrom, result, resultErr) }()
	}
	d, r, restart, err := s.dispatchPreparation(ctx, work)
	outcome := infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationOK, Startup: work.request.Owner, Disposition: d, Report: r, RuntimeRestart: restart}
	if invalid := replypolicy.ValidatePreparation(outcome, work.request.Action, work.request.RestartFrom, work.selectedReference); invalid != nil {
		s.connectionFault(errors.Join(err, invalid))
		return infrapreparation.PreparationOutcome{}, errors.Join(err, invalid)
	}
	if err == nil && (d == (infradisposition.Disposition{}) && r == (infrapreparation.ManualMigrationReport{}) && restart == (infrarestart.RuntimeRestartReport{}) || work.request.Action == ownerframe.OwnerMigrateOwn && r == (infrapreparation.ManualMigrationReport{}) || work.request.Action == ownerframe.OwnerRuntimeRestart && restart == (infrarestart.RuntimeRestartReport{})) {
		err = infraorigin.ErrIdentity
	}
	if err != nil {
		reply := ownerframe.OwnerReply{Action: work.request.Action, Startup: work.request.Owner, Report: r, RuntimeRestart: restart}
		s.failReply(&reply, err)
		outcome.Condition = infradisposition.PreparationCondition(reply.Code)
		outcome.Failure = s.host.ClassifyPreparation(err)
	}
	if invalid := outcome.Validate(); invalid != nil {
		s.connectionFault(errors.Join(err, invalid))
		return infrapreparation.PreparationOutcome{}, errors.Join(err, invalid)
	}
	if residentcleanup.Retains(err) && !outcome.Failure.IndependentFault {
		return infrapreparation.PreparationOutcome{}, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return outcome, err
}

func (s *ownerServer) initialFailure(err error) infrapreparation.PreparationOutcome {
	if err == nil {
		return infrapreparation.PreparationOutcome{}
	}
	reply := ownerframe.OwnerReply{}
	s.failReply(&reply, err)
	outcome := infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationCondition(reply.Code), Failure: s.host.ClassifyPreparation(err)}
	if outcome.Validate() != nil || residentcleanup.Retains(err) && !outcome.Failure.IndependentFault {
		return infrapreparation.PreparationOutcome{}
	}
	return outcome
}
