package submission

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionid"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/runnertarget"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	supervisorrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/runner"
	supervisorrunneridentity "github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ValidateSubmissionRunner binds ordinary launches to immutable task metadata
// and, when present, the inspection request. A managed successor is accepted
// only after that exact request durably authorized its worker migration.
func ValidateSubmissionRunner(openStore SubmissionStoreOpener, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, runner, configuredRole string) (resultErr error) {
	return ValidateSubmissionRunnerContext(context.Background(), openStore, td, req, meta, runner, configuredRole)
}

func ValidateSubmissionRunnerContext(ctx context.Context, openStore SubmissionStoreOpener, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, runner, configuredRole string) (resultErr error) {
	if td == nil || req == nil {
		return task.ErrEvidenceFault
	}
	if meta != nil && meta.RunnerExecutable != "" && runner != meta.RunnerExecutable {
		return taskfault.ErrIdentityMismatch
	}
	root := filepath.Clean(filepath.Dir(filepath.Dir(td.Dir)))
	store, err := openStore(root)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	return validateSubmissionRunnerWithStoreContext(ctx, store, td, req, meta, runner, configuredRole)
}

// ValidateBorrowedSubmissionRunnerContext validates with the caller's open
// admission store instead of opening another one for the same root. The store
// stays owned by the caller. observe re-reads the root's current metadata, and
// the borrowed store is used only while it still binds that same root
// identity, so a replaced or changed root is refused before any permit.
func ValidateBorrowedSubmissionRunnerContext(ctx context.Context, store *taskdir.Store, observe SubmissionRootObserver, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, runner, configuredRole string) error {
	if store == nil || observe == nil || td == nil || req == nil {
		return task.ErrEvidenceFault
	}
	if meta != nil && meta.RunnerExecutable != "" && runner != meta.RunnerExecutable {
		return taskfault.ErrIdentityMismatch
	}
	root := filepath.Clean(filepath.Dir(filepath.Dir(td.Dir)))
	if root != store.Root {
		return taskfault.ErrIdentityMismatch
	}
	borrowed, err := store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	current, err := observe(ctx, root)
	if err != nil {
		return err
	}
	if !current.Equal(borrowed) {
		return taskfault.ErrIdentityMismatch
	}
	// A full reopen would refuse a root whose maintenance lock is gone or
	// replaced; the borrowed store keeps that refusal.
	if err = store.VerifyMaintenanceLockContext(ctx); err != nil {
		return err
	}
	return validateSubmissionRunnerWithStoreContext(ctx, store, td, req, meta, runner, configuredRole)
}

func validateSubmissionRunnerWithStoreContext(ctx context.Context, store *taskdir.Store, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, runner, configuredRole string) (resultErr error) {
	operation, err := inspectionid.LoadInspectionOperationContext(ctx, store, *req)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	return ValidateInspectionSubmissionRunnerContext(ctx, operation, store, td, req, meta, runner, configuredRole)
}

func ValidateManagedRetrySubmissionRunner(openStore SubmissionStoreOpener, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, runner, configuredRole string) error {
	return ValidateManagedRetrySubmissionRunnerContext(context.Background(), openStore, td, req, meta, runner, configuredRole)
}

func ValidateManagedRetrySubmissionRunnerContext(ctx context.Context, openStore SubmissionStoreOpener, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, runner, configuredRole string) error {
	if meta == nil {
		return task.ErrEvidenceFault
	}
	target, err := runnertarget.ManagedSuccessor(configuredRole, meta.RunnerExecutable, runner)
	if err != nil {
		return err
	}
	if err = supervisorrunner.ValidateManagedRetryRunnerContext(ctx, td, meta, runner, target); err != nil {
		return err
	}
	retryMeta := *meta
	// Carry the proven managed ownership while checking the selected executable.
	// The original metadata and inspection binding remain immutable.
	retryMeta.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	retryMeta.RunnerExecutable = runner
	return ValidateSubmissionRunnerContext(ctx, openStore, td, req, &retryMeta, runner, configuredRole)
}

func ValidateInspectionSubmissionRunner(operation *inspectionop.Operation, store *taskdir.Store, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, runner, configuredRole string) error {
	return ValidateInspectionSubmissionRunnerContext(context.Background(), operation, store, td, req, meta, runner, configuredRole)
}

func ValidateInspectionSubmissionRunnerContext(ctx context.Context, operation *inspectionop.Operation, store *taskdir.Store, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, runner, configuredRole string) error {
	request := operation.Request()
	requestBytes, err := controlrecord.MarshalCanonical(*req)
	if err != nil || request.RootID != store.RootID || request.TaskID != req.TaskID || request.TaskSHA256 != taskdigest.ComputeSHA256(requestBytes) {
		return task.ErrEvidenceFault
	}
	binding := request.Binding
	if meta != nil && !supervisorref.SameSupervisorIdentity(binding.Supervisor, meta.SupervisorConfig) {
		return task.ErrEvidenceFault
	}
	sameWorker := runner == binding.WorkerExecutable
	if sameWorker {
		return nil
	}

	return validateManagedInspectionSuccessor(ctx, operation, store.Root, td, meta, runner, configuredRole)
}

func validateManagedInspectionSuccessor(ctx context.Context, operation *inspectionop.Operation, root string, td *taskdir.TaskDir, meta *taskmeta.MetaRecord, runner, configuredRole string) error {
	binding := operation.Request().Binding
	if meta == nil || meta.RunnerOwnership != taskmeta.RunnerOwnershipManaged || !supervisorrunneridentity.ManagedInspectionBinding(root, binding) {
		return taskfault.ErrIdentityMismatch
	}
	target, err := runnertarget.ManagedSuccessor(configuredRole, binding.WorkerExecutable, runner)
	if err != nil {
		return err
	}
	if err = target.ValidateExecutable(runner); err != nil {
		return err
	}
	if err = supervisorrunner.ValidateManagedRetryRunnerContext(ctx, td, meta, runner, target); err != nil {
		return err
	}
	authorized := false
	if binding.RunnerOwnership == taskmeta.RunnerOwnershipManaged {
		authorized, err = operation.ManagedWorkerUpgradeAuthorizedContext(ctx)
		if err != nil {
			return err
		}
	}
	if !authorized {
		if _, proofErr := operation.ReadProofContext(ctx); proofErr != nil {
			if !task.RecordAbsent(proofErr) {
				return proofErr
			}
			return taskfault.ErrIdentityMismatch
		}
	}
	return nil
}
