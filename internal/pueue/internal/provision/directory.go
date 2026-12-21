package provision

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/barrier"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Base(base string) error {
	if err := privatepath.RejectSymlinks(base); err != nil {
		return err
	}
	missing, err := missingDirectories(base)
	if err != nil {
		return err
	}
	for _, directory := range missing {
		if err := createDirectory(directory); err != nil {
			return err
		}
	}
	if err := privatepath.RejectSymlinks(base); err != nil {
		return err
	}
	// Auxiliary locks belong to their own mutation paths. A shared probe must
	// never create them: the transition election and task-status observation
	// lock are provisioned after lifecycle ownership is elected, and terminal
	// event state only when a ticket or event is written.
	if err := LockFile(base, "bootstrap.lock"); err != nil {
		return err
	}
	return nil
}

func LockFile(base, name string) (resultErr error) {
	path := filepath.Join(base, name)
	for {
		present, err := LockFilePresent(base, name)
		if err != nil {
			return err
		}
		if present {
			return nil
		}
		file, createErr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if errors.Is(createErr, os.ErrExist) {
			continue
		}
		if createErr != nil {
			return fmt.Errorf("%w: create private supervisor lock: %w", protocol.ErrConfiguration, createErr)
		}
		if closeErr := file.Close(); closeErr != nil {
			return errors.Join(fmt.Errorf("%w: close private supervisor lock: %w", protocol.ErrConfiguration, closeErr), os.Remove(path))
		}
		return recordfile.SyncDirectory(base)
	}
}

func LockFilePresent(base, name string) (bool, error) {
	if name == "" || filepath.Base(name) != name {
		return false, protocol.ErrConfiguration
	}
	path := filepath.Join(base, name)
	if err := privatepath.RejectSymlinks(path); err != nil {
		return false, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: inspect private supervisor lock: %w", protocol.ErrConfiguration, err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
		return false, fmt.Errorf("%w: private supervisor lock is not a protected regular file", protocol.ErrConfiguration)
	}
	return true, nil
}

func missingDirectories(base string) ([]string, error) {
	var missing []string
	current := base
	for {
		info, err := os.Lstat(current)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return nil, fmt.Errorf("%w: private supervisor path is not a directory", protocol.ErrConfiguration)
			}
			return missing, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: inspect private supervisor directory: %w", protocol.ErrConfiguration, err)
		}
		missing = append([]string{current}, missing...)
		parent := filepath.Dir(current)
		if parent == current {
			return missing, nil
		}
		current = parent
	}
}

func createDirectory(directory string) error {
	if err := os.Mkdir(directory, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%w: create private supervisor directory: %w", protocol.ErrConfiguration, err)
	}
	if err := barrier.Dir(directory); err != nil {
		return fmt.Errorf("%w: barrier private supervisor directory: %w", protocol.ErrConfiguration, err)
	}
	if err := barrier.Dir(filepath.Dir(directory)); err != nil {
		return fmt.Errorf("%w: barrier private supervisor parent: %w", protocol.ErrConfiguration, err)
	}
	return nil
}
