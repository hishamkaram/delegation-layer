package window

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

const Budget = 5 * time.Minute

func Deadline(capturedAt, savedDeadline string) (time.Time, error) {
	began, err := time.Parse(time.RFC3339Nano, capturedAt)
	if err != nil {
		return time.Time{}, err
	}
	expected := began.Add(Budget)
	if savedDeadline == "" {
		return expected, nil
	}
	deadline, err := time.Parse(time.RFC3339Nano, savedDeadline)
	if err != nil {
		return time.Time{}, err
	}
	if !deadline.Equal(expected) {
		return time.Time{}, task.ErrEvidenceFault
	}
	return deadline, nil
}
