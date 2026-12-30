package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/logfile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
)

// CapturedFile is one stream of a task's output, held open for reading while
// the runner may still append to it. It grants no publication authority.
type CapturedFile struct {
	reader     *ReadOnlyStore
	id, stream string
	file       *os.File
	object     string
	size       int64
}

// OpenCapturedFile returns nil while the runner has not created the stream.
func (r *ReadOnlyStore) OpenCapturedFile(ctx context.Context, id, stream string) (*CapturedFile, error) {
	if err := logrange.ValidateInput(id, stream, 0, 1); err != nil {
		return nil, err
	}
	file, object, size, err := r.openCaptured(ctx, id, stream)
	if err != nil || file == nil {
		return nil, err
	}
	return &CapturedFile{reader: r, id: id, stream: stream, file: file, object: object, size: size}, nil
}

func (r *ReadOnlyStore) openCaptured(ctx context.Context, id, stream string) (file *os.File, object string, size int64, resultErr error) {
	resultErr = r.readTaskView(ctx, id, func(td *TaskDir) error {
		opened, err := r.store.openFile(filepath.Join(td.Dir, "raw", stream), os.O_RDONLY)
		if task.RecordAbsent(err) {
			// Absence of the stream is an answer only while its task exists.
			_, err = td.RecordedRequest()
			return err
		}
		if err != nil {
			return err
		}
		info, identity, err := logfile.Identity(opened, r.store.RootID, id, stream)
		if err != nil {
			return errors.Join(err, opened.Close())
		}
		file, object, size = opened, identity, info.Size()
		return nil
	})
	if resultErr != nil && file != nil {
		return nil, "", 0, errors.Join(resultErr, file.Close())
	}
	return file, object, size, resultErr
}

// Object identifies the file itself, so a replacement can be recognized.
func (c *CapturedFile) Object() string { return c.object }

// Size is the size last observed.
func (c *CapturedFile) Size() int64 { return c.size }

func (c *CapturedFile) ReadAt(data []byte, offset int64) (int, error) {
	return c.file.ReadAt(data, offset)
}

// Observe looks at the stream's path again and returns its size. A file that
// was replaced, removed or shortened is an error, never fewer bytes.
func (c *CapturedFile) Observe(ctx context.Context) (int64, error) {
	file, object, size, err := c.reader.openCaptured(ctx, c.id, c.stream)
	if err != nil {
		return c.size, err
	}
	if file == nil {
		return c.size, logrange.ErrObjectReplaced
	}
	if err = file.Close(); err != nil {
		return c.size, err
	}
	if object != c.object {
		return c.size, logrange.ErrObjectReplaced
	}
	if size < c.size {
		return c.size, logrange.ErrTruncated
	}
	c.size = size
	return size, nil
}

func (c *CapturedFile) Close() error { return c.file.Close() }
