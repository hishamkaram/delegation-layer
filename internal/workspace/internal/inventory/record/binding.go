// Package record owns the stored admission binding and its identity proof.
package record

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
)

// Record is the immutable task and workspace binding stored by the registry.
type Record struct {
	SchemaVersion int    `json:"schema_version"`
	RootID        string `json:"root_id"`
	WorkspaceID   string `json:"workspace_id"`
	TaskID        string `json:"task_id"`
	RequestSHA256 string `json:"request_sha256"`
}

// Validate checks the binding against its expected root.
func Validate(record Record, rootID string) error {
	if record.SchemaVersion != task.SchemaVersion || record.RootID != rootID {
		return taskfault.ErrIdentityMismatch
	}
	return errors.Join(recordid.ValidateRootID(record.RootID), recordid.ValidateTaskID(record.WorkspaceID), recordid.ValidateTaskID(record.TaskID), taskdigest.ValidateSHA256(record.RequestSHA256))
}

// ReadTx proves the binding and its root identity under the registry lock.
func ReadTx(tx *taskdir.ControlTransaction, name, rootID string) (record Record, resultErr error) {
	if err := tx.Read(name, &record); err != nil {
		return record, wrecord.Require(tx, err)
	}
	if err := Validate(record, rootID); err != nil {
		return record, wrecord.Refuse(tx, err)
	}
	if err := tx.Verify(name, record); err != nil {
		return record, err
	}
	return record, nil
}
