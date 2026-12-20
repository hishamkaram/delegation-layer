package inspectionsettlement

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionsettlement/eligibility"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionsettlement/queueproof"
	"github.com/hishamkaram/delegation-layer/internal/app/settlementbootstrap"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"

	"github.com/hishamkaram/delegation-layer/internal/app/settlementview"

	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Runtime struct {
	Options func() pueue.Options
	Lookup  func() installation.ExecutableLookup
}

func (runtime Runtime) Settle(ctx context.Context, a commandinput.Values, store *taskdir.Store, response controlresponse.Envelope) (result controlresponse.Envelope, exitCode int, resultErr error) {
	operation, err := inspectionop.LoadOperationContext(ctx, store, a.TaskID)
	if err != nil {
		var fact *controlfact.ControlFactError
		if !errors.As(err, &fact) {
			err = &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: a.TaskID, FactKind: "inspection_record", Name: "inspections/" + a.TaskID, ReasonCode: "inspection_evidence_unavailable", NextAction: "inspect_inspection", Cause: err}
		}
		return commandfailure.Result(response, err, 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, operation.Close())
	}()
	err = settlementbootstrap.With(ctx, store, func(locked context.Context) error {
		var actionErr error
		response.Settlement, actionErr = runtime.locked(locked, a, store, operation)
		return actionErr
	})
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	return response, 0, nil
}

func (runtime Runtime) locked(ctx context.Context, a commandinput.Values, store *taskdir.Store, operation *inspectionop.Operation) (*settlementview.Response, error) {
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return nil, err
	}
	if a.SettlementConfirm != "" {
		existing, readErr := confirmed(ctx, operation, pin, a.SettlementConfirm)
		if readErr != nil || existing != nil {
			return existing, readErr
		}
	}
	if err = eligibility.Require(ctx, store, a.TaskID); err != nil {
		return nil, err
	}
	queue, err := queueproof.Observe(ctx, store, operation, runtime.Options, runtime.Lookup)
	if err != nil {
		return nil, err
	}
	if a.SettlementPrepare {
		_, challenge, prepareErr := operation.PrepareMaintenanceDispositionContext(ctx, pin, queue, processwatch.NativeObservation{})
		if prepareErr != nil {
			return nil, prepareErr
		}
		return settlementview.Inspection(challenge, a.TaskID), nil
	}
	// A failed confirmation reports no settlement, even beside a proven
	// winner: a retry reads that winner and reports it settled.
	record, err := operation.ConfirmMaintenanceDispositionContext(ctx, pin, queue, a.SettlementConfirm, processwatch.NativeObservation{})
	if err != nil || record == nil {
		return nil, err
	}
	response := settlementview.Inspection(record.Challenge, a.TaskID)
	response.AdministrativeState = "settled"
	response.ConfirmedAt = record.ConfirmedAt
	return response, nil
}

func confirmed(ctx context.Context, operation *inspectionop.Operation, pin taskdir.RootPin, challenge string) (*settlementview.Response, error) {
	existing, err := operation.ReadMaintenanceDispositionContext(ctx, pin)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if existing.Challenge != challenge {
		return nil, taskfault.ErrIdentityMismatch
	}
	response := settlementview.Inspection(existing.Challenge, existing.Subject.OperationID)
	response.AdministrativeState = "settled"
	response.ConfirmedAt = existing.ConfirmedAt
	return response, nil
}
