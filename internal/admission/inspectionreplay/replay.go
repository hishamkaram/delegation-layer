package inspectionreplay

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionbinding"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionid"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/scheduling"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	supervisorrunneridentity "github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func OpenInspectionOperationContext(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, binding inspectioncontract.Binding, now time.Time) (operation *inspectionop.Operation, resultErr error) {
	return OpenWithRuntime(ctx, store, request, binding, binding.Supervisor, now)
}

func OpenWithRuntime(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, binding inspectioncontract.Binding, runtime supervisorref.SupervisorRef, now time.Time) (operation *inspectionop.Operation, resultErr error) {
	operation, err := inspectionid.LoadInspectionOperationContext(ctx, store, request)
	if task.RecordAbsent(err) {
		return createInspectionOperationWithRuntime(ctx, store, request, binding, runtime, now)
	}
	if err != nil {
		return nil, err
	}
	keepOperation := false
	defer func() {
		if !keepOperation {
			resultErr = errors.Join(resultErr, operation.Close())
		}
	}()

	if err = validateAdmissionInspectionReplay(ctx, store, request, binding, operation); err != nil {
		return nil, err
	}
	keepOperation = true
	return operation, nil
}

func validateAdmissionInspectionReplay(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, binding inspectioncontract.Binding, operation *inspectionop.Operation) error {
	record := operation.Request()
	requestBytes, err := controlrecord.MarshalCanonical(request)
	if err != nil {
		return task.ErrEvidenceFault
	}
	if record.RootID != store.RootID || record.TaskID != request.TaskID || record.TaskSHA256 != taskdigest.ComputeSHA256(requestBytes) {
		return task.ErrEvidenceFault
	}
	identity, err := inspectionid.OperationID(ctx, store, request)
	if err != nil || record.IdentityID() != identity {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	allowMarkerlessReplay, err := allowIncompleteMarkerlessRuntimeReplay(ctx, operation, record.Binding, binding)
	if err != nil || allowMarkerlessReplay {
		// A permitted markerless replay keeps its original create-once request.
		// The worker establishes the refreshed capability contract in new facts.
		return err
	}
	switch inspectionbinding.Compare(store.Root, record.Binding, binding) {
	case inspectionbinding.Compatible:
		return nil
	case inspectionbinding.LegacyProof:
		_, err := operation.ReadProofContext(ctx)
		if task.RecordAbsent(err) {
			return task.ErrEvidenceFault
		}
		return err
	case inspectionbinding.ManagedAuthorization:
		return validateManagedInspectionReplay(ctx, operation, binding)
	case inspectionbinding.Incompatible:
		// Fail closed below, including for an unknown requirement.
	}
	return task.ErrEvidenceFault
}

func CreateAdmissionInspectionOperationContext(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, binding inspectioncontract.Binding, now time.Time) (operation *inspectionop.Operation, resultErr error) {
	return createInspectionOperationWithRuntime(ctx, store, request, binding, binding.Supervisor, now)
}

func createInspectionOperationWithRuntime(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, binding inspectioncontract.Binding, runtime supervisorref.SupervisorRef, now time.Time) (operation *inspectionop.Operation, resultErr error) {
	resultErr = supervisorscheduling.WithAdmissionCreation(ctx, store.Root, binding.Supervisor, runtime, func(locked context.Context) error {
		var err error
		operation, err = createAdmissionInspectionOperation(locked, store, request, binding, now)
		return err
	})
	return finishInspectionCreation(operation, resultErr)
}

func finishInspectionCreation(operation *inspectionop.Operation, resultErr error) (*inspectionop.Operation, error) {
	if resultErr != nil && operation != nil {
		return nil, errors.Join(resultErr, operation.Close())
	}
	return operation, resultErr
}

func createAdmissionInspectionOperation(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, binding inspectioncontract.Binding, now time.Time) (*inspectionop.Operation, error) {
	identity, err := inspectionid.OperationID(ctx, store, request)
	if err != nil {
		return nil, err
	}
	if scheduling.Concurrent(store.Root, binding) {
		if request.Workspace != nil {
			return inspectionop.OpenConcurrentOperationWithIdentityContext(ctx, store, request, binding, identity, now)
		}
		return inspectionop.OpenConcurrentOperationContext(ctx, store, request, binding, now)
	}
	if request.Workspace != nil {
		return inspectionop.OpenOperationWithIdentityContext(ctx, store, request, binding, identity, now)
	}
	return inspectionop.OpenOperationContext(ctx, store, request, binding, now)
}

// allowIncompleteMarkerlessRuntimeReplay lets a pre-capability-marker runtime
// journal survive a provider or probe-contract refresh while it is still
// incomplete. Its immutable worker, supervisor, and environment bindings must
// remain unchanged; only the runtime identity/definition may be re-probed.
// A completed markerless journal has no capability contract to compare, so
// its changed definition remains refused by the exact binding comparison.
func allowIncompleteMarkerlessRuntimeReplay(ctx context.Context, operation *inspectionop.Operation, saved, current inspectioncontract.Binding) (bool, error) {
	if operation == nil || !inspectionbinding.CanReprobe(saved, current) {
		return false, nil
	}
	_, _, err := operation.ReadCompletedContext(ctx)
	if task.RecordAbsent(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, nil
}

func validateManagedInspectionReplay(ctx context.Context, operation *inspectionop.Operation, binding inspectioncontract.Binding) error {
	if !supervisorrunneridentity.ManagedInspectionWorkerExecutable(binding) {
		return task.ErrEvidenceFault
	}
	authorized, err := operation.ManagedWorkerUpgradeAuthorizedContext(ctx)
	if err != nil {
		return err
	}
	if authorized {
		return nil
	}
	// A retry may reopen a completed operation after its queued worker is gone.
	// The later supervisor reconciliation still verifies the matching
	// successful job before these facts can admit the request.
	result, _, err := operation.ReadCompletedContext(ctx)
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return err
	}
	if err != nil || result.Reason != inspectioncontract.ResultEligible {
		return task.ErrEvidenceFault
	}
	return nil
}
