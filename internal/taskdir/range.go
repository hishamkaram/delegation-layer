package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/logfile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
)

func (r *ReadOnlyStore) ReadTaskLogRange(ctx context.Context, id, stream string, offset, limit int64, expected string) (result logrange.Range, resultErr error) {
	defer r.classifyTaskRead(ctx, id, &resultErr)
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return result, err
	}
	if err := logrange.ValidateInput(id, stream, offset, limit); err != nil {
		return result, err
	}
	cursor, err := logrange.Bind(expected, r.store.RootID, id, stream, offset)
	if err != nil {
		return result, err
	}
	td := &TaskDir{store: r.store, TaskID: id, Dir: filepath.Join(r.store.Root, "tasks", id)}
	descriptor, err := td.logRangeDescriptor(ctx, stream)
	if err != nil {
		return result, err
	}
	file, err := r.store.openFile(filepath.Join(td.Dir, "raw", stream), os.O_RDONLY)
	if err != nil {
		return result, err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	info, object, err := logfile.Identity(file, r.store.RootID, id, stream)
	if err != nil {
		return result, err
	}
	if err = cursor.CheckObject(object, info.Size(), offset); err != nil {
		return result, err
	}
	if descriptor.Sealed && (descriptor.Size == nil || *descriptor.Size != info.Size()) {
		return result, task.ErrEvidenceFault
	}
	data, err := logfile.Read(file, offset, min(limit, info.Size()-offset))
	if err != nil {
		return result, err
	}
	result, err = logrange.Observe(r.store.RootID, id, stream, object, offset, info.Size(), descriptor.Sealed, descriptor.SHA256, data)
	return result, errors.Join(err, ctx.Err())
}

func (td *TaskDir) logRangeDescriptor(ctx context.Context, stream string) (logdescriptor.LogDescriptor, error) {
	descriptors, err := td.logObservationDescriptors(ctx)
	if err != nil {
		return logdescriptor.LogDescriptor{}, err
	}
	return logdescriptor.Available(descriptors, td.Dir, stream)
}
