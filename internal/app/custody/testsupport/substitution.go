package testsupport

import (
	"os"
	"sync"
	"testing"

	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
)

// SubstitutePool puts another prepared pool at the recorded root,
// so the root exists with a different identity, and returns the restore step;
// cleanup restores both pools if the test did not.
func SubstitutePool(t *testing.T, placement *lifetimeplacement.LifetimeCustodyPlacement) func() {
	t.Helper()
	foreign := NewPlacement(t)
	restoreRecorded := MovePool(t, placement)
	if err := os.Rename(foreign.PoolRoot, placement.PoolRoot); err != nil {
		t.Fatal(err)
	}
	restore := sync.OnceFunc(func() {
		if err := os.Rename(placement.PoolRoot, foreign.PoolRoot); err != nil {
			t.Error(err)
		}
		restoreRecorded()
	})
	t.Cleanup(restore)
	return restore
}
