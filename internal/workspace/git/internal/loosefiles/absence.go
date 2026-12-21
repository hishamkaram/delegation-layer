package loosefiles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
)

// Absent checks the validated common directory through one confined
// root handle. A missing component proves the files-backend name absent; any
// entry at the name, or a symlink or non-directory parent, is refused. No ref
// contents are read.
func Absent(ctx context.Context, commonDir string, refs []string) (resultErr error) {
	root, err := os.OpenRoot(commonDir)
	if err != nil {
		return errors.Join(ownedref.ErrRefUnreadable, fmt.Errorf("open Git common directory: %w", err))
	}
	defer func() {
		if closeErr := root.Close(); closeErr != nil {
			resultErr = errors.Join(resultErr, ownedref.ErrRefUnreadable, fmt.Errorf("close Git common directory: %w", closeErr))
		}
	}()
	for _, ref := range refs {
		if err = ctx.Err(); err != nil {
			return errors.Join(ownedref.ErrRefUnreadable, err)
		}
		if err = looseRefAbsent(root, ref); err != nil {
			return err
		}
	}
	return nil
}

func looseRefAbsent(root *os.Root, ref string) error {
	if err := ownedref.ValidateOwnedRef(ref); err != nil {
		return err
	}
	components := strings.Split(ref, "/")
	for index := range components {
		name := strings.Join(components[:index+1], "/")
		info, err := root.Lstat(filepath.FromSlash(name))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return errors.Join(ownedref.ErrRefUnreadable, fmt.Errorf("inspect Git ref path %q: %w", name, err))
		}
		if index == len(components)-1 {
			return fmt.Errorf("%w: %w: %q has mode %s", ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef, ref, info.Mode().Type())
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: Git ref path parent %q is not a plain directory", ownedref.ErrRefUnreadable, name)
		}
	}
	return nil
}
