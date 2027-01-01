package rootpath

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/ancestorcreation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"golang.org/x/sys/unix"
)

func clean(ctx context.Context, rootPath string) (string, error) {
	if err := persisttime.Err(ctx); err != nil {
		return "", err
	}
	if !filepath.IsAbs(rootPath) {
		return "", fmt.Errorf("state root must be an absolute path: %s", rootPath)
	}
	return filepath.Clean(rootPath), nil
}

// Ensure persists missing ancestors before resolving the initialized path.
func Ensure(ctx context.Context, rootPath string) (string, error) {
	root, err := clean(ctx, rootPath)
	if err != nil {
		return "", err
	}
	if err = ancestorcreation.Create(ctx, root, nil); err != nil {
		return "", fmt.Errorf("creating state root %s: %w", root, err)
	}
	return filepath.EvalSymlinks(root)
}

// Existing resolves a root without creating directories or lock files.
func Existing(ctx context.Context, rootPath string) (string, error) {
	root, err := clean(ctx, rootPath)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(root)
}

// Create is exclusive. Never adopt a concurrent creator’s root.
func Create(ctx context.Context, path string) (string, error) {
	if err := persisttime.Err(ctx); err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("state root must be absolute")
	}
	path = filepath.Clean(path)
	if err := ancestorcreation.Create(ctx, filepath.Dir(path), nil); err != nil {
		return "", err
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		return "", err
	}
	if err := ancestorcreation.SyncEntry(path, nil); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

// Open transfers a pinned descriptor only after the final cancellation check.
func Open(ctx context.Context, cleanRoot string) (*os.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rootHandle, err := os.OpenRoot(cleanRoot)
	if err != nil {
		// os.OpenRoot reports a file as an untyped error; keep that cause matchable.
		if info, statErr := os.Stat(cleanRoot); statErr == nil && !info.IsDir() {
			err = &fs.PathError{Op: "open", Path: cleanRoot, Err: unix.ENOTDIR}
		}
		return nil, fmt.Errorf("opening root handle for %s: %w", cleanRoot, err)
	}
	if err = ctx.Err(); err != nil {
		return nil, errors.Join(err, rootHandle.Close())
	}
	return rootHandle, nil
}
