package ancestorcreation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"

	"golang.org/x/sys/unix"
)

// Hooks injects a failure at the new directory or its parent entry.
type Hooks interface {
	OnDirBarrier(path string) error
	OnParentDirBarrier(path string) error
}

func findDirectoriesToCreate(cleanTarget string) ([]string, error) {
	var toCreate []string
	cur := cleanTarget
	for {
		lInfo, statErr := os.Lstat(cur)
		if statErr == nil {
			if lInfo.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("ancestor %s is a symlink", cur)
			}
			break
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return nil, fmt.Errorf("stat %s: %w", cur, statErr)
		}
		toCreate = append([]string{cur}, toCreate...)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return toCreate, nil
}

func SyncEntry(dir string, injector Hooks) error {
	if injector != nil {
		if bErr := injector.OnDirBarrier(dir); bErr != nil {
			return fmt.Errorf("injected dir barrier error: %w", bErr)
		}
	}
	if err := diskbarrier.Directory(dir); err != nil {
		return fmt.Errorf("syncing newly created dir %s: %w", dir, err)
	}
	parent := filepath.Dir(dir)
	if injector != nil {
		if pbErr := injector.OnParentDirBarrier(parent); pbErr != nil {
			return fmt.Errorf("injected parent dir barrier error: %w", pbErr)
		}
	}
	if err := diskbarrier.Directory(parent); err != nil {
		return fmt.Errorf("syncing parent dir %s: %w", parent, err)
	}
	return nil
}

func Create(ctx context.Context, targetDir string, injector Hooks) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cleanTarget := filepath.Clean(targetDir)
	info, err := os.Lstat(cleanTarget)
	if err == nil {
		return validateExistingDirectory(cleanTarget, info, injector)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	toCreate, fErr := findDirectoriesToCreate(cleanTarget)
	if fErr != nil {
		return fErr
	}
	return createMissingDirectoriesContext(ctx, toCreate, injector)
}

func validateExistingDirectory(path string, info os.FileInfo, injector Hooks) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink: %w", path, unix.ELOOP)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: %w", path, unix.ENOTDIR)
	}
	return SyncEntry(path, injector)
}

func createMissingDirectoriesContext(ctx context.Context, toCreate []string, injector Hooks) error {
	// The first existing ancestor may have been created by an earlier failed
	// attempt. Repair its own parent entry before relying on new descendants.
	if len(toCreate) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := SyncEntry(filepath.Dir(toCreate[0]), injector); err != nil {
			return err
		}
	}
	for _, dir := range toCreate {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("creating directory %s: %w", dir, err)
		}
		if err := SyncEntry(dir, injector); err != nil {
			return err
		}
	}
	return nil
}
