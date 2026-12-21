package probe

import (
	"context"
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionstop"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionworker/candidate"
	"github.com/hishamkaram/delegation-layer/internal/app/launchorigin"
	"github.com/hishamkaram/delegation-layer/internal/app/modelscope"
	"github.com/hishamkaram/delegation-layer/internal/app/workerchild"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Run executes candidate preparation and inspection under one lifetime and deadline.
func Run(observeContext context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, identity queueprotocol.InspectionIdentity, lifetimeChild *workerchild.Child, store *taskdir.Store, record inspectioncontract.RequestRecord, prepare candidate.Prepare) (json.RawMessage, error, error) {
	lifetime := lifetimeChild.Lifetime()
	stopper := inspectionstop.New(operation, supervisor, identity, lifetime)
	options := execution.SupervisedOptions{Stopper: stopper, Lifetime: lifetime, PrepareEnvironment: launchorigin.Prepare(store)}
	// This worker has only its persisted deadline, not caller cancellation.
	// Bound custody observation by that deadline, then cancel its setup observer
	// before the existing process budget owner arms the same absolute deadline.
	worker := context.WithoutCancel(observeContext)
	setup, cancel := context.WithDeadline(worker, operation.Deadline())
	project, projectErr := modelscope.Custody(setup, store, record)
	cancel()
	options.Project = project

	attempt := inspection{operation: operation, record: record, prepare: prepare, projectErr: projectErr}
	workErr, stopErr := execution.RunSupervisedContext(worker, operation.Deadline(), options, attempt.inspect)
	return attempt.facts, workErr, stopErr
}

// inspection holds one synchronous probe's inputs and output. Only the
// execution scope can supply the armed context for candidate work.
type inspection struct {
	operation  *inspectionop.Operation
	record     inspectioncontract.RequestRecord
	prepare    candidate.Prepare
	projectErr error
	facts      json.RawMessage
}

func (i *inspection) inspect(scope execution.PreflightScope) error {
	if i.projectErr != nil {
		return inspectionresult.Cause("project-custody", i.projectErr)
	}
	return candidate.Inspect(scope, i.operation, i.record, i.prepare, &i.facts)
}
