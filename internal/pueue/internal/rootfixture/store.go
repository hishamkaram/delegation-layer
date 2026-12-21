package rootfixture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Store(t *testing.T, base string) *taskdir.Store {
	t.Helper()
	store, err := taskdir.InitStoreWithPredicatesContext(t.Context(), filepath.Join(base, "state"), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store
}

func SupervisorDirectory(t *testing.T, store *taskdir.Store) string {
	t.Helper()
	path := filepath.Join(store.Root, privatepath.SupervisorDirectory)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}
