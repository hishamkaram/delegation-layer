package queuereconcile

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
)

func ReconcileStatus(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, spec, metaHash string, options superroute.SupervisorOptions, observed *projected.Observation) (observation queueobservation.Observation, resultErr error) {
	if ctx == nil {
		return queueobservation.Observation{}, context.Canceled
	}
	observed.MaintenanceDeferred = false
	observed.MaintenanceError = nil
	clientOptions := supervisorenv.OptionsWithEnvironment(options.Options, meta.Environment)
	submit, err := td.ReadSubmission()
	if err != nil {
		return queueobservation.Observation{}, err
	}
	source, err := supervisorbinding.NewSavedBindingSource(req.RootID, infrabinding.SavedBindingTaskSubmission, td.TaskID, "", submit.Supervisor)
	if err != nil {
		return queueobservation.Observation{}, err
	}
	options.Options = clientOptions
	client, err := options.SavedClient(ctx, root, submit.Supervisor, source)
	if err != nil {
		return queueobservation.Observation{}, supervisorprivateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	defer func() { supervisorclient.CloseMaintenance(client, resultErr) }()
	return ReconcileStatusWithClient(ctx, root, td, req, meta, spec, metaHash, client, observed)
}
