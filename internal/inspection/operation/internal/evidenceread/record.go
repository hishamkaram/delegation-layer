package evidenceread

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Optional[T any](tx *taskdir.ControlTransaction, name string) (*T, error) {
	var record T
	err := tx.Read(name, &record)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspection evidence %s: %w", name, err)
	}
	return &record, nil
}
