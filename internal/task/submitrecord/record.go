package submitrecord

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// SubmitRecord is stored in submit.json.
type SubmitRecord struct {
	SchemaVersion int                         `json:"schema_version"`
	RootID        string                      `json:"root_id"`
	TaskID        string                      `json:"task_id"`
	SpecSHA256    string                      `json:"spec_sha256"`
	MetaSHA256    string                      `json:"meta_sha256"`
	Label         string                      `json:"label"`
	Supervisor    supervisorref.SupervisorRef `json:"supervisor"`
	CreatedAt     string                      `json:"created_at"`
}

// ValidateSubmitRecord validates a submit.json record.
func ValidateSubmitRecord(r *SubmitRecord) error {
	if r == nil {
		return errors.New("nil submit record")
	}
	if r.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: submit.json schema %d", recordfault.ErrUnsupportedSchema, r.SchemaVersion)
	}
	if err := recordid.ValidateRootID(r.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(r.TaskID); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(r.SpecSHA256); err != nil {
		return fmt.Errorf("submit record spec_sha256: %w", err)
	}
	if err := taskdigest.ValidateSHA256(r.MetaSHA256); err != nil {
		return fmt.Errorf("submit record meta_sha256: %w", err)
	}
	if r.Label != "delegate:"+r.RootID+":"+r.TaskID {
		return errors.New("submit label must bind root and task identity")
	}
	if err := supervisorref.ValidateSupervisorRef(r.Supervisor); err != nil {
		return err
	}
	return recordtime.Validate(r.CreatedAt)
}
