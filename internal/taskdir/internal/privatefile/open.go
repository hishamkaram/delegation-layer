package privatefile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"golang.org/x/sys/unix"
)

// Descend takes ownership of current and walks a validated local relative path.
// Each step closes the previous descriptor immediately after the open attempt.
// A successful close must preserve a lone native absence for artifact readers.
func Descend(current *os.File, rel, path string) (*os.File, error) {
	if err := Validate(current, true); err != nil {
		return nil, withClose(err, current.Close())
	}
	if rel == "." {
		return current, nil
	}
	// Each step keeps its own path, so a refusal names the directory it is about.
	step := strings.TrimSuffix(path, rel)
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		step = filepath.Join(step, part)
		next, err := openDirectoryAt(current, part, step, true)
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
}

// OpenDirectoryAt opens one private child without following a symlink.
// The caller retains ownership of the parent.
func OpenDirectoryAt(parent *os.File, name, path string) (*os.File, error) {
	return openDirectoryAt(parent, name, path, false)
}

func openDirectoryAt(parent *os.File, name, path string, releaseParent bool) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	var closeErr error
	if releaseParent {
		closeErr = parent.Close()
	}
	if err != nil {
		return nil, withClose(err, closeErr)
	}
	directory := os.NewFile(uintptr(fd), path)
	if err = Validate(directory, true); err != nil || closeErr != nil {
		return nil, withClose(err, closeErr, directory.Close())
	}
	return directory, nil
}

// OpenLeafAt opens one entry relative to an already pinned directory without
// following a symlink. The caller validates and owns the returned descriptor;
// the open error is returned unwrapped so the caller can classify it.
func OpenLeafAt(dir *os.File, name, path string, flags int) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// FinishOpen consumes the parent after opening and validating a leaf. The
// leaf transfers only if the open, validation and parent close all succeeded.
func FinishOpen(parent, leaf *os.File, err error) (*os.File, error) {
	if err != nil {
		var leafErr error
		if leaf != nil {
			leafErr = leaf.Close()
		}
		return nil, withClose(err, leafErr, parent.Close())
	}
	if closeErr := parent.Close(); closeErr != nil {
		return nil, prooferr.JoinOutcome(closeErr, leaf.Close())
	}
	return leaf, nil
}

// FinishRead releases a record descriptor and labels only the close failure.
func FinishRead(file *os.File, readErr error, classify func(error) error) error {
	if closeErr := file.Close(); closeErr != nil {
		return withClose(readErr, classify(closeErr))
	}
	return readErr
}

// A refused read and a failure releasing its descriptors have different
// authority. Only this owner can identify which causes came from Close.
type readFailureError struct {
	finding error
	cleanup error
}

func (e *readFailureError) Error() string   { return e.finding.Error() + "\n" + e.cleanup.Error() }
func (e *readFailureError) Unwrap() []error { return []error{e.finding, e.cleanup} }

func withClose(finding error, closes ...error) error {
	cleanup := prooferr.JoinOutcome(closes...)
	if finding == nil || cleanup == nil {
		return prooferr.JoinOutcome(finding, cleanup)
	}
	return prooferr.JoinOutcome(&readFailureError{finding: finding, cleanup: cleanup})
}

// MarkCleanup applies a caller's fault policy to the actual descriptor
// failures only. An arbitrary join is never evidence of a failed close.
func MarkCleanup(err error, mark func(error) error) (error, bool) {
	var failure *readFailureError
	if !errors.As(err, &failure) || !prooferr.ExactCause(err, failure) {
		return err, false
	}
	return withClose(failure.finding, mark(failure.cleanup)), true
}

// Relative refuses to walk a path outside the pinned root.
func Relative(root, path string) (string, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("path escapes state root: %s", path)
	}
	return rel, nil
}
