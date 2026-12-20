package earlyclose

import (
	"sync"
	"testing"
)

// Register registers close for test cleanup at acquisition and returns
// an idempotent early closer, so an abnormal exit (Fatal, Skip) still releases
// the handle exactly once while a recheck can still run after an early close.
func Register(t *testing.T, name string, handle interface{ Close() error }) func() {
	t.Helper()
	var once sync.Once
	closeHandle := func() {
		once.Do(func() {
			if err := handle.Close(); err != nil {
				t.Errorf("close %s: %v", name, err)
			}
		})
	}
	t.Cleanup(closeHandle)
	return closeHandle
}
