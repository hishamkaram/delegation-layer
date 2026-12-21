package stage

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stage/internal/content"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stage/internal/objectpath"
)

// Commit verifies every declared file before publishing complete byte objects.
// It is restartable; an error is never a complete-input receipt.
func (s *Stage) Commit(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, entry := range s.manifest.Entries {
		if err := s.commitEntry(ctx, entry); err != nil {
			return err
		}
	}
	return nil
}

func (s *Stage) commitEntry(ctx context.Context, entry manifest.Entry) error {
	partial, complete := objectpath.Names(entry)
	if _, err := s.root.Lstat(complete); err == nil {
		return s.recoverComplete(ctx, entry, partial, complete)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if entry.Size == 0 {
		if err := s.WriteChunk(ctx, entry.Path, 0, nil); err != nil {
			return err
		}
	}
	file, err := opened.OpenRegular(s.root, partial)
	if err != nil {
		return err
	}
	if err = content.VerifyOpened(ctx, file, entry); err == nil {
		// Commit may follow a lost or failed final chunk sync without Offset.
		err = s.syncFile(file)
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return s.publisher.Link(s.root, partial, complete)
}

// recoverComplete settles interruption between publishing the hard link and
// removing the partial name. Both names must refer to the same owned file.
func (s *Stage) recoverComplete(ctx context.Context, entry manifest.Entry, partial, complete string) error {
	return s.publisher.Recover(s.root, partial, complete, func(file *os.File) error {
		return content.VerifyOpened(ctx, file, entry)
	})
}
