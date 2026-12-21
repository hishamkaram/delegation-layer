package migrationlease

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

// Initialize supplies the existing generation
// lease boundary for data-only migration fixtures; it starts no supervisor.
func Initialize(t *testing.T, root string) {
	t.Helper()
	if err := pueue.WithBootstrapLock(t.Context(), root, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}
