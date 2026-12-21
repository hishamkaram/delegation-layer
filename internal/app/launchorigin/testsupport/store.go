package testsupport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Store(t *testing.T) *taskdir.Store {
	t.Helper()
	parent := ""
	var store *taskdir.Store
	retain := false
	t.Cleanup(func() {
		if store != nil {
			if err := store.Close(); err != nil {
				t.Errorf("close operational fixture; retain %s: %v", parent, err)
				return
			}
		}
		if !retain && parent != "" {
			if err := os.RemoveAll(parent); err != nil {
				t.Errorf("remove operational fixture %s: %v", parent, err)
			}
		}
	})
	directory, err := os.MkdirTemp("", "dl-origin-")
	if err != nil {
		t.Fatal(err)
	}
	parent = directory
	canonical, err := filepath.EvalSymlinks(parent)
	if err != nil {
		t.Fatal(err)
	}
	store, err = taskdir.InitStore(filepath.Join(canonical, "state"))
	if err != nil {
		retain = true
		t.Fatalf("initialize operational fixture; retain %s: %v", parent, err)
	}
	return store
}

func ReplaceRoot(t *testing.T, store *taskdir.Store) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(store.Root, store.Root+"-original"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(store.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(store.Root, "root.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	// Both directories belong to Store's parent. Its actual root
	// handle closes before that parent's cleanup, even when the path was replaced.
}

func AssertOrigin(t *testing.T, environment []string, store *taskdir.Store) {
	t.Helper()
	origin, found, err := infraorigin.ReadOrigin(environment)
	if err != nil || !found || origin.Root() != store.Root || origin.RootID() != store.RootID {
		t.Fatal("launch did not carry its actual owning root locator")
	}
}

func WithoutOrigin(environment []string) []string {
	result := []string{}
	for _, entry := range environment {
		key, _, _ := strings.Cut(entry, "=")
		if key != infraorigin.OriginEnvironment {
			result = append(result, entry)
		}
	}
	return result
}
