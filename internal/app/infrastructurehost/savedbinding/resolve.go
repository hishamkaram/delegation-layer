package savedbinding

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

// The referenced journal owns the binding. Fixed owner composition re-reads
// that exact slot through its canonical reader; the source selects no path or
// executable. The caller owns the borrowed Store throughout this resolution.
func Resolve(ctx context.Context, store *taskdir.Store, source infrabinding.SavedBindingSource) (supervisorref.SupervisorRef, error) {
	if source.Kind == infrabinding.SavedBindingTaskMetadata {
		return supervisorcontrol.ReadTaskMetadataSupervisor(ctx, store, source)
	}
	if ctx == nil || store == nil {
		return supervisorref.SupervisorRef{}, os.ErrInvalid
	}
	if err := source.Validate(); err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	if source.RootID != pin.RootID() {
		return supervisorref.SupervisorRef{}, infraorigin.ErrIdentity
	}
	binding, err := readInfrastructureSavedBinding(ctx, store, source)
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	if err = source.ValidateBinding(binding); err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	if !supervisorroot.IsPrivateConfig(pin.Root(), binding.ConfigPath) {
		return supervisorref.SupervisorRef{}, infraorigin.ErrIdentity
	}
	current, err := store.PinRootContext(ctx)
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	if !pin.Equal(current) {
		return supervisorref.SupervisorRef{}, infraorigin.ErrIdentity
	}
	return binding, nil
}

func readInfrastructureSavedBinding(ctx context.Context, store *taskdir.Store, source infrabinding.SavedBindingSource) (binding supervisorref.SupervisorRef, resultErr error) {
	if source.Kind == infrabinding.SavedBindingWorkspaceRequest {
		operation, err := workspaceoperation.LoadOperation(ctx, store, source.OwnerID)
		if err != nil {
			return binding, err
		}
		defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
		return operation.Request().Supervisor, nil
	}
	td, err := store.OpenTask(source.OwnerID)
	if err != nil {
		return binding, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	switch source.Kind {
	case infrabinding.SavedBindingTaskMetadata:
		return binding, infraorigin.ErrIdentity
	case infrabinding.SavedBindingTaskSubmission:
		submission, readErr := td.ReadSubmission()
		if readErr != nil {
			return binding, readErr
		}
		return submission.Supervisor, nil
	case infrabinding.SavedBindingTaskStop:
		request, readErr := td.ReadStopRequest(source.RecordID)
		if readErr != nil {
			return binding, readErr
		}
		return request.Supervisor, nil
	case infrabinding.SavedBindingWorkspaceRequest:
		return binding, infraorigin.ErrIdentity
	default:
		return binding, infraorigin.ErrIdentity
	}
}
