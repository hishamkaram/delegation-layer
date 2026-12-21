package restartpurpose

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restarthistory"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Purpose struct {
	operation infrastructure.Operation
	from      infrarestart.RuntimeRestartReference
	current   infrarestart.RuntimeRestartReference
}

func (p Purpose) AuthorizeSuccessor(ctx context.Context, root string, previous, successor restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef) (resultErr error) {
	if err := p.validateSuccessorSubject(root, previous, successor); err != nil {
		return err
	}
	if err := pueue.RequireRuntimeRestartBootstrap(ctx, root); err != nil {
		return err
	}
	if err := validateRuntimeRestartSuccessorBinding(ctx, root, previous, successor, binding); err != nil {
		return err
	}
	return p.requireOriginalClosed(ctx, root)
}

func (p Purpose) AuthorizeRetirement(ctx context.Context, root string, previous, retiring, replacement restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef) (resultErr error) {
	if err := p.validateSuccessorSubject(root, previous, replacement); err != nil {
		return err
	}
	if err := pueue.RequireRuntimeRestartBootstrap(ctx, root); err != nil {
		return err
	}
	observed, err := restartview.Observe(ctx, root, previous)
	if err != nil {
		return err
	}
	if observed.Phase != restartstate.RuntimeRestartSuccessorAccepted || observed.Successor != retiring || !observed.SuccessorBirthRecorded {
		return infraorigin.ErrIdentity
	}
	if err = validateRuntimeRestartSuccessorBinding(ctx, root, previous, retiring, binding); err != nil {
		return err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	if err = p.requireRetiringOwnerClosed(ctx, reader, retiring); err != nil {
		return err
	}
	return p.requireOriginalClosed(ctx, root)
}

func (p Purpose) requireRetiringOwnerClosed(ctx context.Context, reader *taskdir.ReadOnlyStore, token restartstate.RuntimeRestartReference) error {
	retiring, err := infrarestart.ParseRuntimeRestartReference(string(token))
	if err != nil || retiring.RootID != p.from.RootID || retiring.Startup.Sequence <= p.from.Startup.Sequence || retiring.Startup.Sequence >= p.current.Startup.Sequence {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	selected, err := restarthistory.ReadRuntimeRestartSuccessorContext(ctx, reader, p.from, retiring)
	if err != nil || selected != p.operation.Intent().Inputs.Context {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	closed, err := ownerstatus.ObserveOwnerProcessClosed(ctx, reader, retiring.Startup)
	if err != nil {
		return err
	}
	if closed.State != ownerstatus.OwnerServingReleased || closed.ProcessClosure != ownerstatus.OwnerProcessClosed || closed.Startup != retiring.Startup {
		return &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_owner_pending", Err: restartstate.ErrPrivateRuntimeRestartPending}
	}
	return ctx.Err()
}

func (p Purpose) validateSuccessorSubject(root string, previous, successor restartstate.RuntimeRestartReference) error {
	if root != p.operation.Intent().Inputs.Root {
		return infraorigin.ErrIdentity
	}
	parsedFrom, err := infrarestart.ParseRuntimeRestartReference(string(previous))
	if err != nil || parsedFrom != p.from {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	parsedSuccessor, err := infrarestart.ParseRuntimeRestartReference(string(successor))
	if err != nil || parsedSuccessor != p.current {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	_, original, err := Role(p.operation, p.from)
	if err != nil || original {
		return errors.Join(infraprotocol.ErrOwnerRequest, err)
	}
	return nil
}

func validateRuntimeRestartSuccessorBinding(ctx context.Context, root string, previous, successor restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef) error {
	observed, err := restartview.Observe(ctx, root, previous)
	if err != nil {
		return err
	}
	if observed.Binding != binding || observed.Successor != "" && observed.Successor != successor {
		return infraorigin.ErrIdentity
	}
	published, found, err := bindingrecord.Read(root)
	if err != nil || !found || published != binding {
		return prooferr.Classify(queueprotocol.ErrBinding, err)
	}
	return nil
}

func (p Purpose) requireOriginalClosed(ctx context.Context, root string) (resultErr error) {
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	if err = restarthistory.ValidateRuntimeRestartReference(ctx, reader, p.from); err != nil {
		return err
	}
	if err = restarthistory.ValidateRuntimeRestartReference(ctx, reader, p.current); err != nil {
		return err
	}
	closed, err := ownerstatus.ObserveOwnerProcessClosed(ctx, reader, p.from.Startup)
	if err != nil {
		return err
	}
	if closed.State != ownerstatus.OwnerServingReleased || closed.ProcessClosure != ownerstatus.OwnerProcessClosed || closed.Startup != p.from.Startup {
		return &restartstate.PrivateRuntimeRestartError{ReasonCode: "original_owner_pending", Err: restartstate.ErrPrivateRuntimeRestartPending}
	}
	return ctx.Err()
}

func New(operation infrastructure.Operation, from, current infrarestart.RuntimeRestartReference) Purpose {
	return Purpose{operation: operation, from: from, current: current}
}
