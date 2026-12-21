package diskbarrier

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func Directory(dirPath string) error {
	dir, err := os.Open(dirPath)
	if err != nil {
		return fmt.Errorf("opening dir for barrier %s: %w", dirPath, err)
	}
	defer func() {
		if err := dir.Close(); err != nil {
			return
		}
	}()
	return BarrierFile(dir)
}

// SyncDirectoryEntry uses the same native durability barrier as control
// records for the managed container's journal-pointer directory entry.
func SyncDirectoryEntry(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return taskfault.ErrIdentityMismatch
	}
	return errors.Join(Directory(path), Directory(filepath.Dir(path)))
}
