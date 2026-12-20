package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/artifact"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/streamread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/workspacepath"
)

// VerifyWorkspaceArtifact validates one exact workspace artifact through the
// store's pinned root and streams its content into a bounded digest. It is
// shared by readers and the forget owner so structural and content checks have
// one implementation.
func (s *Store) VerifyWorkspaceArtifact(ctx context.Context, operationID, name string, length int64, digest string) error {
	path, err := s.workspaceArtifactPath(operationID, name, length, digest)
	if err != nil {
		return err
	}
	return s.verifyWorkspaceArtifact(ctx, path, length, digest)
}

// RemoveWorkspaceArtifact removes only an exact inventory entry through the
// pinned store. The workspace owner must first commit its forget intent and
// prove all relevant native lifetimes closed. Provider evidence is out of scope.
func (s *Store) RemoveWorkspaceArtifact(ctx context.Context, operationID, name string, length int64, digest string) error {
	path, err := s.workspaceArtifactPath(operationID, name, length, digest)
	if err != nil {
		return err
	}
	verification := s.verifyWorkspaceArtifact(ctx, path, length, digest)
	if verification != nil && !artifact.Absent(verification) {
		return verification
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	directory := filepath.Dir(path)
	if verification != nil {
		// A prior forget may have unlinked the exact file without completing
		// its barrier. The helper lease excludes a competing writer. A missing
		// optional directory needs no work, but a visible one must be synced.
		dir, openErr := s.openDir(directory)
		if dirscan.Absent(openErr) {
			return nil
		}
		if openErr != nil {
			return openErr
		}
		return prooferr.JoinOutcome(dir.Close(), s.acknowledgeDirectory(directory))
	}
	relative, err := privatefile.Relative(s.Root, path)
	if err != nil {
		return err
	}
	if err = s.rootHandle.Remove(relative); err != nil && !artifact.Absent(err) {
		return err
	}
	return s.acknowledgeDirectory(directory)
}

func (s *Store) workspaceArtifactPath(operationID, name string, length int64, digest string) (string, error) {
	if s == nil || s.rootHandle == nil {
		return "", task.ErrInvalidPermit
	}
	if err := artifact.Validate(operationID, name, length, digest); err != nil {
		return "", err
	}
	return filepath.Join(workspacepath.WorkspaceArtifactDirectory(s.Root, operationID), name), nil
}

func (s *Store) verifyWorkspaceArtifact(ctx context.Context, path string, length int64, expectedDigest string) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := s.openFile(path, os.O_RDONLY)
	if err != nil {
		return err
	}
	reader := streamread.New(ctx, file)
	measurement, readErr := artifact.Measure(reader, length)
	closeErr := file.Close()
	if err = errors.Join(readErr, closeErr, ctx.Err()); err != nil {
		return err
	}
	return measurement.Match(length, expectedDigest)
}
