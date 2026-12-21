package runnerobservation

import (
	"context"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/runnerstart"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"

	"github.com/hishamkaram/delegation-layer/internal/app/taskview"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ForMode(ctx context.Context, supervised bool, root string, response *controlresponse.Envelope, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *metarecord.MetaRecord, options superroute.SupervisorOptions) (*pueue.Client, queueobservation.Observation, error) {
	if supervised {
		return Resume(ctx, response, td, options)
	}
	return Reconcile(ctx, root, response, td, req, meta, options)
}

func Reconcile(ctx context.Context, root string, response *controlresponse.Envelope, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *metarecord.MetaRecord, options superroute.SupervisorOptions) (*pueue.Client, queueobservation.Observation, error) {
	observed := projected.Observation{}
	client, observation, err := runnerstart.ReconcileRunner(ctx, root, &observed, td, req, meta, options)
	taskview.Apply(response, observed, root)
	return client, observation, err
}

func Resume(ctx context.Context, response *controlresponse.Envelope, td *taskdir.TaskDir, options superroute.SupervisorOptions) (*pueue.Client, queueobservation.Observation, error) {
	observed := projected.Observation{}
	client, observation, err := runnerstart.ResumeSupervisedRunner(ctx, &observed, td, options.Options, options.Lookup)
	taskview.Apply(response, observed, "")
	return client, observation, err
}
