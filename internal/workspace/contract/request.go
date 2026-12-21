package contract

import (
	"errors"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	workspaceartifact "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	workspacepath "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	workspaceuse "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

const (
	DefaultBudget = 5 * time.Minute

	OperationProvision = "provision"
	OperationCapture   = "capture"
	OperationVerify    = "verify"
	OperationRemove    = "remove"
	OperationForget    = "forget"

	// OperationCheckpoint records one Git checkpoint of an ordinary or managed
	// checkout; its operation ID is the checkpoint ID.
	OperationCheckpoint = "checkpoint"
	// OperationCheckpointRemove removes one checkpoint's owned ref.
	OperationCheckpointRemove = "checkpoint-remove"
)

var (
	ErrBusy     = prooferr.NewVerdict("workspace is in use")
	ErrReleased = prooferr.NewVerdict("workspace has been released")
	ErrIdentity = errors.New("workspace identity changed")
	ErrPending  = errors.New("workspace operation is pending")
)

// OperationRequest authorizes one finite helper, independently of task budget.
type OperationRequest struct {
	SchemaVersion      int                             `json:"schema_version"`
	RootID             string                          `json:"root_id"`
	OperationID        string                          `json:"operation_id"`
	WorkspaceID        string                          `json:"workspace_id"`
	Kind               string                          `json:"kind"`
	Subject            workspaceuse.Subject            `json:"subject"`
	Deadline           string                          `json:"deadline"`
	WorkerExecutable   string                          `json:"worker_executable"`
	WorkerSHA256       string                          `json:"worker_sha256,omitempty"`
	ExecutableIdentity execidentity.ExecutableIdentity `json:"executable_identity,omitempty"`
	Supervisor         supervisorref.SupervisorRef     `json:"supervisor"`
	Arguments          []string                        `json:"arguments,omitempty"`
	Discard            bool                            `json:"discard,omitempty"`
	// Checkpoint is present exactly for checkpoint creation; absent for every
	// earlier kind, so their canonical bytes and digests are unchanged.
	Checkpoint *CheckpointSelection `json:"checkpoint,omitempty"`
}

// OperationResult is the managed worker's candidate, qualified by the guardian
// before the coordinator accepts it as a completed workspace operation.
type OperationResult struct {
	SchemaVersion int                          `json:"schema_version"`
	OperationID   string                       `json:"operation_id"`
	RequestSHA256 string                       `json:"request_sha256"`
	Status        string                       `json:"status"`
	ReasonCode    string                       `json:"reason_code,omitempty"`
	CommandExit   *int                         `json:"command_exit,omitempty"`
	Artifacts     []workspaceartifact.Artifact `json:"artifacts,omitempty"`
}

func ValidateOperation(request OperationRequest, rootID string) (time.Time, error) {
	if request.SchemaVersion != task.SchemaVersion || request.RootID != rootID {
		return time.Time{}, taskfault.ErrIdentityMismatch
	}
	if err := errors.Join(recordid.ValidateRootID(rootID), recordid.ValidateTaskID(request.OperationID), validateOperationScope(request), workspaceuse.ValidateSubject(request.Subject)); err != nil {
		return time.Time{}, err
	}
	switch request.Kind {
	case OperationProvision, OperationCapture, OperationVerify, OperationRemove, OperationForget, OperationCheckpoint, OperationCheckpointRemove:
	default:
		return time.Time{}, taskfault.ErrIdentityMismatch
	}
	deadline, err := time.Parse(time.RFC3339Nano, request.Deadline)
	if err != nil || deadline.IsZero() || deadline.UTC().Format(time.RFC3339Nano) != request.Deadline {
		return time.Time{}, taskfault.ErrIdentityMismatch
	}
	if err = workspacepath.ValidateAbsoluteCleanPath(request.WorkerExecutable); err != nil {
		return time.Time{}, err
	}
	if err = validateOperationExecutableIdentity(request); err != nil {
		return time.Time{}, err
	}
	if err = supervisorref.ValidateFreshSupervisorRef(request.Supervisor); err != nil {
		return time.Time{}, err
	}
	if err = ValidateOperationArguments(request); err != nil {
		return time.Time{}, err
	}
	return deadline, nil
}

func validateOperationExecutableIdentity(request OperationRequest) error {
	if err := request.ExecutableIdentity.Validate(); err != nil {
		return err
	}
	if request.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 {
		if request.WorkerSHA256 != "" {
			return taskfault.ErrIdentityMismatch
		}
		return nil
	}
	return taskdigest.ValidateSHA256(request.WorkerSHA256)
}

func ValidateOperationArguments(request OperationRequest) error {
	if request.Kind == OperationVerify {
		if len(request.Arguments) == 0 || request.Arguments[0] == "" {
			return taskfault.ErrIdentityMismatch
		}
	} else if len(request.Arguments) != 0 {
		return taskfault.ErrIdentityMismatch
	}
	for _, argument := range request.Arguments {
		if strings.ContainsRune(argument, 0) {
			return taskfault.ErrIdentityMismatch
		}
	}
	if request.Discard && request.Kind != OperationRemove {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
