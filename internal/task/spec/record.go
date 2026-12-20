package spec

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/pathwire"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
)

// PredecessorConflictError distinguishes a refusal based on saved evidence
// from a fault in the successor's own configuration. Both may carry the
// same identity error, but only the former depends on the predecessor.
type PredecessorConflictError struct{ cause error }

func (e *PredecessorConflictError) Error() string { return e.cause.Error() }
func (e *PredecessorConflictError) Unwrap() error { return e.cause }

// PredecessorConflict marks a failed comparison against the saved task.
func PredecessorConflict(err error) error {
	if err == nil {
		return nil
	}
	return &PredecessorConflictError{cause: err}
}

// PriorSession captures conversation continuity reference.
type PriorSession struct {
	Provider          string `json:"provider"`
	ConversationID    string `json:"conversation_id"`
	PredecessorTaskID string `json:"predecessor_task_id"`
}

// TaskRecord is stored in task.json (the immutable task request).
type TaskRecord struct {
	Origin             *taskorigin.GatewayOrigin       `json:"origin,omitempty"`
	ConnectorContext   *taskconnector.ConnectorContext `json:"connector_context,omitempty"`
	SchemaVersion      int                             `json:"schema_version"`
	RootID             string                          `json:"root_id"`
	TaskID             string                          `json:"task_id"`
	Provider           string                          `json:"provider"`
	Mode               string                          `json:"mode"`
	CanonicalCwd       string                          `json:"canonical_cwd"`
	CanonicalCwdBase64 string                          `json:"canonical_cwd_base64,omitempty"`
	RequestedConfig    taskrequest.TaskConfig          `json:"requested_config"`
	BudgetNanos        int64                           `json:"budget_nanos"`
	PriorSession       *PriorSession                   `json:"prior_session,omitempty"`
	BriefSHA256        string                          `json:"brief_sha256"`
	BriefLength        int64                           `json:"brief_length"`
	Workspace          *taskworkspace.WorkspaceBinding `json:"workspace,omitempty"`
	Team               *taskteam.TeamContext           `json:"team,omitempty"`
	Remote             *taskremote.RemoteBinding       `json:"remote,omitempty"`
}

type taskRecordJSON TaskRecord

func (r TaskRecord) MarshalJSON() ([]byte, error) {
	wire := taskRecordJSON(r)
	if wire.CanonicalCwdBase64 != "" {
		return nil, recordfault.ErrIdentityMismatch
	}
	var err error
	wire.CanonicalCwd, wire.CanonicalCwdBase64, err = pathwire.EncodePathJSON(r.CanonicalCwd)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (r *TaskRecord) UnmarshalJSON(data []byte) error {
	var wire taskRecordJSON
	if err := controlrecord.DecodeStrict(data, &wire); err != nil {
		return err
	}
	path, err := pathwire.DecodePathJSON(wire.CanonicalCwd, wire.CanonicalCwdBase64)
	if err != nil {
		return err
	}
	wire.CanonicalCwd, wire.CanonicalCwdBase64 = path, ""
	*r = TaskRecord(wire)
	return nil
}

// ValidateTaskRecord validates a task.json record.
func ValidateTaskRecord(r *TaskRecord) error {
	if r == nil {
		return errors.New("nil task record")
	}
	if r.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: task.json schema %d", recordfault.ErrUnsupportedSchema, r.SchemaVersion)
	}
	if err := recordid.ValidateRootID(r.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(r.TaskID); err != nil {
		return err
	}
	if err := r.ConnectorContext.Validate(r.Origin, r.CanonicalCwd); err != nil {
		return err
	}
	if err := taskworkspace.Validate(r.Workspace); err != nil {
		return err
	}
	if err := taskremote.Validate(r.Remote); err != nil {
		return err
	}
	if err := taskteam.ValidateTeamContext(r.Team); err != nil {
		return err
	}
	if err := validateTaskConfiguration(r); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(r.BriefSHA256); err != nil {
		return fmt.Errorf("task record brief_sha256: %w", err)
	}
	if r.BriefLength <= 0 || r.BriefLength > task.MaxBriefSize {
		return errors.New("brief_length must be positive and at most 8 MiB")
	}
	return nil
}
