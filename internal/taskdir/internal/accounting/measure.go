package accounting

import (
	"context"
	"io/fs"
)

// LogicalBytes measures regular files under directory without following symlinks.
func LogicalBytes(ctx context.Context, root fs.FS, directory string) (int64, error) {
	var total int64
	err := fs.WalkDir(root, directory, func(_ string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}
