package taskrunner

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Repair(ctx context.Context, store *taskdir.Store, client *pueue.Client, runnerExecutable string) (*pueue.Client, error) {
	target, err := runnerrepair.PlanQueuedRunnerRepairTarget(runnerExecutable)
	if err != nil {
		return nil, privateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	if err = runnerrepair.EnsurePrivateQueuedRunnerRepairContext(ctx, store, client, target); err != nil {
		return nil, privateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	return client, nil
}

// Warm admission clients still need task scoping; saved recovery already scopes.
func PrepareWarm(ctx context.Context, store *taskdir.Store, client *pueue.Client, binding supervisorref.SupervisorRef, runnerExecutable string) (*pueue.Client, error) {
	prepared, err := Repair(ctx, store, client, runnerExecutable)
	if err != nil {
		return nil, err
	}
	if err = prepared.ScopePrivateTask(ctx, store.Root, binding); err != nil {
		return nil, privateadmission.ClosePrivateAdmissionTransition(prepared, err)
	}
	return prepared, nil
}
