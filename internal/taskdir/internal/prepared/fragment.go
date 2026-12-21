package prepared

import (
	"bytes"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

// ValidateStage recognizes a staged brief, the exact request, or its metadata.
func ValidateStage(rootID, taskID string, req *taskspec.TaskRecord, request, data []byte) error {
	if MatchesBrief(req, data) {
		return nil
	}
	if bytes.Equal(data, request) {
		return nil
	}
	return ValidateFragment(rootID, taskID, data, request)
}

// ValidateFragment checks metadata even when there is no request. A decoded
// request always has bytes. A nil request means the record was absent.
func ValidateFragment(rootID, taskID string, data, request []byte) error {
	var meta taskmeta.MetaRecord
	if err := controlrecord.DecodeStrict(data, &meta); err != nil {
		return recordfault.Content(err)
	}
	if err := taskmeta.ValidateMetaRecord(&meta); err != nil {
		return recordfault.Content(err)
	}
	if meta.RootID != rootID || meta.TaskID != taskID {
		return taskfault.ErrIdentityMismatch
	}
	if request == nil {
		return nil
	}
	if meta.SpecSHA256 != taskdigest.ComputeSHA256(request) {
		return task.ErrRequestConflict
	}
	return nil
}
