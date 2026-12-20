package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/outputactivity"
)

func (td *TaskDir) ReadOutputActivityContext(ctx context.Context) (*outputactivity.OutputActivity, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if _, err := td.readStartedEvidence(); task.RecordAbsent(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var last time.Time
	for _, name := range []string{"stdout", "stderr"} {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		file, err := td.store.openFile(filepath.Join(td.Dir, "raw", name), os.O_RDONLY)
		if task.RecordAbsent(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		info, statErr := file.Stat()
		closeErr := file.Close()
		if err = errors.Join(statErr, closeErr); err != nil {
			return nil, err
		}
		last = outputactivity.Latest(last, info)
	}
	return outputactivity.From(last), nil
}
