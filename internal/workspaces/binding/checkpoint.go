package binding

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wscheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
)

// checkpointIntent is the canonical caller intent of one checkpoint creation:
// the workspace (empty for an ordinary checkout), a fresh intent ID and the
// complete validated selection. Its digest is the creation request's admission
// subject; the request's own immutable fields carry it, so it needs no journal.
type checkpointIntent struct {
	WorkspaceID string                        `json:"workspace_id"`
	ID          string                        `json:"id"`
	Checkpoint  workspace.CheckpointSelection `json:"checkpoint"`
}

// CheckpointPurpose names the managed workspace purpose of one creation intent.
func CheckpointPurpose(intentID string) string {
	return "checkpoint-" + intentID + ".json"
}

// CheckpointIntentSubject is the one constructor of a creation's subject.
func CheckpointIntentSubject(workspaceID, intentID string, selection workspace.CheckpointSelection) (usecontract.Subject, error) {
	data, err := controlrecord.MarshalCanonical(checkpointIntent{WorkspaceID: workspaceID, ID: intentID, Checkpoint: selection})
	if err != nil {
		return usecontract.Subject{}, err
	}
	return usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: intentID, SHA256: taskdigest.ComputeSHA256(data)}, nil
}

// ValidateCheckpointCreation recomputes the creation subject from the
// request's own workspace and selection; a request whose subject was not
// derived from them is refused before scheduling, execution or acceptance.
func ValidateCheckpointCreation(request workspace.OperationRequest) error {
	if request.Kind != workspace.OperationCheckpoint || request.Checkpoint == nil || request.Subject.Kind != usecontract.SubjectAdmission {
		return taskfault.ErrIdentityMismatch
	}
	subject, err := CheckpointIntentSubject(request.WorkspaceID, request.Subject.ID, *request.Checkpoint)
	if err != nil {
		return err
	}
	if subject != request.Subject {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// CheckpointRemovalSubject names the original checkpoint and its exact
// creation request digest; every removal attempt of it carries this subject.
func CheckpointRemovalSubject(original *workspaceoperation.Operation) usecontract.Subject {
	return usecontract.Subject{Kind: usecontract.SubjectOperation, ID: original.Request().OperationID, SHA256: original.Digest()}
}

// LoadCheckpointCreation loads an authenticated checkpoint creation for a
// caller that acts on it.
func LoadCheckpointCreation(ctx context.Context, store *taskdir.Store, checkpointID string) (*workspaceoperation.Operation, error) {
	return loadCheckpointCreationWith(ctx, store, checkpointID, workspaceoperation.LoadOperation)
}

// LoadCheckpointCreationReport is loadCheckpointCreation for a description:
// the same authentication over a report handle, which issues no proof.
func LoadCheckpointCreationReport(ctx context.Context, store *taskdir.Store, checkpointID string) (*workspaceoperation.Operation, error) {
	return loadCheckpointCreationWith(ctx, store, checkpointID, workspaceoperation.LoadOperationReport)
}

func loadCheckpointCreationWith(ctx context.Context, store *taskdir.Store, checkpointID string, load func(context.Context, *taskdir.Store, string) (*workspaceoperation.Operation, error)) (*workspaceoperation.Operation, error) {
	operation, err := load(ctx, store, checkpointID)
	if err != nil {
		return nil, err
	}
	if err = ValidateCheckpointCreation(operation.Request()); err != nil {
		return nil, errors.Join(err, operation.Close())
	}
	return operation, nil
}

// validateRegisteredCheckpointRemoval accepts a removal only as an attempt
// registered in its original checkpoint journal. An unregistered request,
// such as a lost registration race, is refused even if invoked directly.
func validateRegisteredCheckpointRemoval(ctx context.Context, store *taskdir.Store, removal *workspaceoperation.Operation, load func(context.Context, *taskdir.Store, string) (*workspaceoperation.Operation, error)) (resultErr error) {
	original, err := loadCheckpointCreationWith(ctx, store, removal.Request().Subject.ID, load)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, original.Close()) }()
	_, err = RegisteredCheckpointRemoval(ctx, original, removal)
	return err
}

// RegisteredCheckpointRemoval returns removal's authenticated attempt in the
// original journal: same checkpoint subject, operation and request digest.
func RegisteredCheckpointRemoval(ctx context.Context, original, removal *workspaceoperation.Operation) (checkpointcontract.CheckpointRemovalReference, error) {
	if removal.Request().Kind != workspace.OperationCheckpointRemove || removal.Request().Subject != CheckpointRemovalSubject(original) {
		return checkpointcontract.CheckpointRemovalReference{}, taskfault.ErrIdentityMismatch
	}
	attempts, err := original.CheckpointRemovalAttempts(ctx)
	if err != nil {
		return checkpointcontract.CheckpointRemovalReference{}, err
	}
	for _, attempt := range attempts {
		if attempt.OperationID != removal.Request().OperationID {
			continue
		}
		if attempt.RequestSHA256 != removal.Digest() {
			return checkpointcontract.CheckpointRemovalReference{}, taskfault.ErrIdentityMismatch
		}
		return attempt, nil
	}
	return checkpointcontract.CheckpointRemovalReference{}, taskfault.ErrIdentityMismatch
}

// ValidateCheckpointAction applies the canonical stored-action policy to a
// checkpoint creation or removal before its worker performs any effect.
func ValidateCheckpointAction(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation) error {
	if !CheckpointOperationKind(operation.Request().Kind) {
		return taskfault.ErrIdentityMismatch
	}
	return ValidateStored(ctx, store, operation)
}

func CheckpointOperationKind(kind string) bool {
	return kind == workspace.OperationCheckpoint || kind == workspace.OperationCheckpointRemove
}

// OrdinaryCheckpointSelection pins an ordinary checkout directory the caller
// has already canonicalized, including actual directory-entry spelling. A
// path inside a managed workspace is refused: that workspace is selected only
// by its ID, so no path alias bypasses its reservation.
func OrdinaryCheckpointSelection(canonicalCwd string) (workspace.CheckpointSelection, error) {
	if err := wscheckout.RejectUnmanagedPath(canonicalCwd); err != nil {
		return workspace.CheckpointSelection{}, err
	}
	identity, err := wscheckout.DirectoryIdentity(canonicalCwd)
	if err != nil {
		return workspace.CheckpointSelection{}, config.CwdDenied(err)
	}
	return workspace.CheckpointSelection{Kind: workspace.CheckpointOrdinary, Cwd: canonicalCwd, CwdIdentity: &identity}, nil
}

func EqualCheckpointSelection(first, second *workspace.CheckpointSelection) bool {
	if first == nil || second == nil {
		return first == second
	}
	if (first.CwdIdentity == nil) != (second.CwdIdentity == nil) || (first.CwdIdentity != nil && *first.CwdIdentity != *second.CwdIdentity) {
		return false
	}
	return first.Kind == second.Kind && first.Cwd == second.Cwd
}

func CloneCheckpointSelection(selection *workspace.CheckpointSelection) *workspace.CheckpointSelection {
	if selection == nil {
		return nil
	}
	clone := *selection
	if selection.CwdIdentity != nil {
		identity := *selection.CwdIdentity
		clone.CwdIdentity = &identity
	}
	return &clone
}

// RequireCheckpointRemovalHistory enforces the registration invariant over
// one read inventory: an attempt registers only after its predecessor closed
// without success, so every attempt before the head holds a stored
// unavailable receipt. The head may hold any valid receipt or none. A missing
// or successful earlier receipt is an evidence fault; every other error is
// returned whole. It reads only the original's records.
func RequireCheckpointRemovalHistory(ctx context.Context, original *workspaceoperation.Operation, attempts []checkpointcontract.CheckpointRemovalReference) error {
	for index := 0; index+1 < len(attempts); index++ {
		receipt, err := original.CheckpointRemovalReceipt(ctx, attempts[index])
		if err != nil {
			return RequireCheckpointRemovalRecord(err)
		}
		if receipt.Status != checkpointcontract.CheckpointUnavailable {
			return task.ErrEvidenceFault
		}
	}
	return nil
}

// RequireCheckpointRemovalRecord classifies a missing required record as an
// evidence fault and keeps every other error unchanged.
func RequireCheckpointRemovalRecord(err error) error {
	if task.RecordAbsent(err) {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	return err
}
