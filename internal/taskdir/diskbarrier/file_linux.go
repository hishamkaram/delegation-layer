//go:build linux

package diskbarrier

import (
	"fmt"
	"os"
)

// BarrierFile flushes the open file to stable storage.
func BarrierFile(f *os.File) error {
	if err := f.Sync(); err != nil {
		return fmt.Errorf("syncing file %s: %w", f.Name(), err)
	}
	return nil
}
