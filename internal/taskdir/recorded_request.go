package taskdir

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prepared"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

// RecordedRequest reads a validated immutable request even when initialization
// stopped before meta.json. It grants no launch authority: submission/recovery
// must still validate the complete prepared set and its guards.
func (td *TaskDir) RecordedRequest() (*taskspec.TaskRecord, error) {
	data, err := td.store.readBytes(filepath.Join(td.Dir, "task.json"), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, err
	}
	request, err := prepared.DecodeRequest(td.store.RootID, td.TaskID, data)
	if err != nil {
		return nil, recordfault.Content(err)
	}
	return &request, nil
}
