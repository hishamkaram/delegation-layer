package rebindstore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/lifetimelease"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

func TestFixtureUsesShortRootAndRemovesFailedInitialization(t *testing.T) {
	parent, err := socketfixture.Parent()
	if err != nil {
		t.Fatal(err)
	}
	var created string
	t.Run("invalid root record", func(t *testing.T) {
		_, initErr := open(t, func(root string) (*taskdir.Store, error) {
			created = root
			// An existing root requires an existing maintenance lock.
			if writeErr := os.WriteFile(filepath.Join(root, "root.json"), []byte("{}"), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
			return taskdir.InitStore(root)
		})
		if !errors.Is(initErr, os.ErrNotExist) {
			t.Fatalf("expected missing maintenance lock, got %v", initErr)
		}
	})
	if filepath.Dir(created) != parent {
		t.Errorf("fixture %q outside the short root directory %q", created, parent)
	}
	if _, statErr := os.Stat(created); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("failed initialization retained %q: %v", created, statErr)
	}
}

func TestBusyStoreRetainsRootUntilLeaseReleased(t *testing.T) {
	var root string
	t.Run("store", func(t *testing.T) {
		store := New(t)
		root = store.Root
		lifetimelease.Acquire(t, store)
		var retained bool
		refuseRemoval := func(remove bool) error {
			if remove {
				t.Errorf("attempted to remove a busy store %q", root)
				return os.ErrPermission
			}
			retained = true
			return nil
		}
		if err := retire(root, store, refuseRemoval); !errors.Is(err, task.ErrLockBusy) {
			t.Fatalf("close with live owner: %v", err)
		}
		if !retained {
			t.Fatal("busy store did not release its pins with removal disabled")
		}
		if _, err := os.Stat(filepath.Join(root, "root.json")); err != nil {
			t.Fatalf("busy store lost its root record: %v", err)
		}
	})
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("released store still present: %v", err)
	}
}
