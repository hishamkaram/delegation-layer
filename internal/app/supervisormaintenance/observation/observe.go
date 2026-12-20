package observation

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/projection"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"

	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Observe(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, jobs []queuestatus.Job, control *controlresponse.SupervisorControl) error {
	assessment, err := queuecleanup.New().AssessMaintenance(ctx, store, binding, jobs)
	projection.ApplyAssessment(control, assessment)
	control.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if supervisormaintenance.MaintenanceBusy(err) {
		return nil
	}
	return err
}

func ObserveAtRoot(ctx context.Context, root string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job, control *controlresponse.SupervisorControl) (resultErr error) {
	var store *taskdir.Store
	if err := migrationqueue.OpenStore(ctx, root, &store); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	return Observe(ctx, store, binding, jobs, control)
}
