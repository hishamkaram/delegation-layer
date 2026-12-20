package inspectionworker

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionclient"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionworker/candidate"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionworker/probe"
	"github.com/hishamkaram/delegation-layer/internal/app/workerchild"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Run owns the saved supervisor client and one start permit through settlement.
func Run(observeContext context.Context, operation *inspectionop.Operation, supervised bool, workerOptions pueue.Options, lifetimeChild *workerchild.Child, store *taskdir.Store, record inspectioncontract.RequestRecord, prepare candidate.Prepare, report func(error)) (resultErr error) {
	supervisor, identity, err := inspectionclient.Open(observeContext, operation, supervised, record.Binding, workerOptions)
	if err != nil {
		return inspectionresult.Cause("resume-supervisor", err)
	}
	var maintenanceErr error
	defer func() { supervisorclient.CloseMaintenance(supervisor, errors.Join(resultErr, maintenanceErr)) }()

	startPermit, err := operation.ClaimStartContext(observeContext, time.Now())
	if err != nil {
		return inspectionresult.Cause("claim-start", err)
	}
	if err = startPermit.Consume(); err != nil {
		return inspectionresult.CompleteFailure(observeContext, operation, "consume-start", report)
	}

	facts, workErr, stopErr := probe.Run(observeContext, operation, supervisor, identity, lifetimeChild, store, record, prepare)
	maintenanceErr = errors.Join(workErr, stopErr)
	if workErr != nil || stopErr != nil {
		return inspectionresult.SettleFailure(observeContext, operation, workErr, stopErr, report)
	}

	completedAt := time.Now()
	if operation.Expired(completedAt) {
		return inspectionresult.CompleteFailure(observeContext, operation, "inspection-expired", report)
	}
	return inspectionresult.CompleteEligible(observeContext, operation, facts, completedAt, report)
}
