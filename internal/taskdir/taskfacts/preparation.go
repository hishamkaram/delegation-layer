package taskfacts

import (
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// TaskReadRecords contains validated immutable records for Native readers. Meta
// is internal execution data, never a public response or a second state owner.
type TaskReadRecords struct {
	StateRoot  string
	Request    *taskspec.TaskRecord
	Meta       *taskmeta.MetaRecord
	SpecSHA256 string
	MetaSHA256 string
}
