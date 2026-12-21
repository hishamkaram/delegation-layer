package stage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stage/internal/objectpath"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stage/internal/replay"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stream"
)

// Offset reports only a durable prefix (writes sync before acknowledging).
func (s *Stage) Offset(ctx context.Context, name string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	entry, err := s.entry(name)
	if err != nil {
		return 0, err
	}
	prefix, err := s.durablePrefix(ctx, entry)
	return prefix.size, err
}

type prefix struct {
	size      int64
	partial   os.FileInfo
	committed bool
}

func (s *Stage) durablePrefix(ctx context.Context, entry manifest.Entry) (prefix, error) {
	if err := ctx.Err(); err != nil {
		return prefix{}, err
	}
	partial, complete := objectpath.Names(entry)
	if _, err := s.root.Lstat(complete); err == nil {
		if err = s.recoverComplete(ctx, entry, partial, complete); err != nil {
			return prefix{}, err
		}
		return prefix{size: entry.Size, committed: true}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return prefix{}, err
	}
	f, err := opened.OpenRegular(s.root, partial)
	if pathstate.OnlyMissing(err) {
		return prefix{}, nil
	}
	if err != nil {
		return prefix{}, err
	}
	info, statErr := f.Stat()
	err = errors.Join(statErr, s.syncFile(f), f.Close())
	if err != nil {
		return prefix{}, err
	}
	if info.Size() > entry.Size {
		return prefix{}, fmt.Errorf("%w: oversized partial %q", transferfault.ErrConflict, entry.Path)
	}
	// A writer may have stopped after syncing bytes but before syncing the
	// partial name. The next resume receipt must acknowledge both.
	if err = s.publisher.SyncDirectory(s.root, "."); err != nil {
		return prefix{}, err
	}
	return prefix{size: info.Size(), partial: info}, nil
}

func (s *Stage) WriteChunk(ctx context.Context, name string, offset int64, data []byte) (resultErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	entry, err := s.entry(name)
	if err != nil {
		return err
	}
	if len(data) > stream.MaxChunkBytes || offset < 0 || offset > entry.Size || int64(len(data)) > entry.Size-offset {
		return fmt.Errorf("invalid chunk bounds for %q", name)
	}
	current, err := s.durablePrefix(ctx, entry)
	if err != nil {
		return err
	}
	if current.size != offset {
		return replay.Verify(ctx, s.root, entry, offset, current.size, data)
	}
	partial, complete := objectpath.Names(entry)
	f, err := s.openPartial(partial, complete, current)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, f.Close()) }()
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	if err = s.writeSyncedChunk(f, data); err != nil {
		return err
	}
	return s.publisher.SyncDirectory(s.root, ".")
}

func (s *Stage) openPartial(name, complete string, current prefix) (*os.File, error) {
	_, err := s.root.Lstat(complete)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil || current.committed {
		return nil, fmt.Errorf("%w: file is already committed", transferfault.ErrConflict)
	}
	if current.partial == nil {
		return s.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	}
	f, err := s.reopen(s.root, name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && (!os.SameFile(current.partial, info) || current.size != info.Size()) {
		err = fmt.Errorf("%w: staged prefix changed before write", transferfault.ErrConflict)
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

func (s *Stage) writeSyncedChunk(file *os.File, data []byte) error {
	n, err := file.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	return s.syncFile(file)
}
