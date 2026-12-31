package attach

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/attach/cursor"
	"github.com/hishamkaram/delegation-layer/internal/attach/lines"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
)

// tailBytes is how much earlier output a new watch shows by default.
const tailBytes = 64 << 10

// The names of the captured files.
const (
	stdout = "stdout"
	stderr = "stderr"
)

// stream follows one captured file. position is its place in the session's
// cursor and always names the next unsent record.
type stream struct {
	name     string
	position *cursor.Position
	send     func(*stream, lines.Line) error

	file   *taskdir.CapturedFile
	finder *lines.Finder
	// searched is the largest size that the finder was given.
	searched int64
}

// open finds the stream's file, if the runner created it already.
func (s *stream) open(ctx context.Context, store *taskdir.ReadOnlyStore, id string) error {
	file, err := store.OpenCapturedFile(ctx, id, s.name)
	if err != nil {
		return err
	}
	if file == nil {
		if s.position.Object != "" {
			return logrange.ErrObjectReplaced
		}
		return nil
	}
	s.file = file
	switch {
	case s.position.Object != "" && s.position.Object != file.Object():
		return logrange.ErrObjectReplaced
	case file.Size() < s.position.Size:
		return logrange.ErrTruncated
	}
	s.position.Object, s.position.Size = file.Object(), file.Size()
	s.finder = lines.NewFinder(file, s.position.Offset)
	return nil
}

// tail returns where a new watch starts, near the end of the output so far.
func (s *stream) tail() (int64, error) {
	if s.file == nil {
		return 0, nil
	}
	return lines.TailStart(s.file, s.file.Size(), tailBytes)
}

// skipTo moves a new watch to a line of an open file.
func (s *stream) skipTo(start int64) {
	if s.file == nil {
		return
	}
	s.position.Offset = start
	s.finder = lines.NewFinder(s.file, start)
}

// observe returns the size of the captured output now, zero while it does not
// exist.
func (s *stream) observe(ctx context.Context, store *taskdir.ReadOnlyStore, id string) (int64, error) {
	if s.file == nil {
		if err := s.open(ctx, store, id); err != nil || s.file == nil {
			return 0, err
		}
	}
	size, err := s.file.Observe(ctx)
	if err != nil {
		return 0, err
	}
	s.position.Size = size
	return size, nil
}

// advance sends every finished line within the first size bytes, which were
// observed. Once the task can write nothing more, ended also sends a last line
// that has no newline.
func (s *stream) advance(ctx context.Context, size int64, ended bool) (moved bool, err error) {
	if s.file == nil || size < s.searched {
		return false, nil
	}
	s.searched = size
	for {
		if err = ctx.Err(); err != nil {
			return moved, err
		}
		line, found, err := s.finder.Next(size)
		if err != nil {
			return moved, err
		}
		if !found && ended {
			line, found = s.finder.Rest(size)
		}
		if !found {
			return moved, nil
		}
		if err = s.send(s, line); err != nil {
			return moved, err
		}
		s.position.Offset, s.position.Sent, moved = line.Next, 0, true
	}
}

func (s *stream) close() error {
	if s.file == nil {
		return nil
	}
	return s.file.Close()
}

func closeStreams(streams []*stream) error {
	var err error
	for _, s := range streams {
		err = errors.Join(err, s.close())
	}
	return err
}
