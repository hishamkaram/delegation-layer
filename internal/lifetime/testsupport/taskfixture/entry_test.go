package taskfixture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func nestedEntryTestStore(t *testing.T) (*taskdir.Store, nestedTaskEntryBinding) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return store, nestedTaskEntryBinding{rootID: pin.RootID(), device: pin.Device(), inode: pin.Inode()}
}

func TestNestedTaskEntryObservesAbsentEntryWithoutOpeningTask(t *testing.T) {
	store, binding := nestedEntryTestStore(t)
	id := strings.Repeat("a", 32)
	observed, err := readNestedTaskEntry(t.Context(), store.Root, id, binding)
	if err != nil {
		t.Fatal(err)
	}
	want := nestedTaskEntryObservation{RootID: store.RootID, TaskID: id, RootDevice: binding.device, RootInode: binding.inode}
	if observed != want {
		t.Fatalf("absent entry observation = %+v, want %+v", observed, want)
	}
	if _, err = os.Lstat(filepath.Join(store.Root, "tasks")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only observation created task state: %v", err)
	}
}

func TestNestedTaskEntryRetainsPresentPartialAndUnsafeEntries(t *testing.T) {
	for _, kind := range []string{"partial", "file", "symlink", "dangling", "unsafe-parent"} {
		t.Run(kind, func(t *testing.T) {
			store, binding := nestedEntryTestStore(t)
			id := strings.Repeat("a", 32)
			tasks := filepath.Join(store.Root, "tasks")
			if kind == "unsafe-parent" {
				if err := os.Symlink(t.TempDir(), tasks); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Mkdir(tasks, 0o700); err != nil {
					t.Fatal(err)
				}
				createNestedPartialEntry(t, filepath.Join(tasks, id), kind)
			}
			if observed, err := readNestedTaskEntry(t.Context(), store.Root, id, binding); err == nil {
				t.Fatalf("%s entry produced a successful observation: %+v", kind, observed)
			}
		})
	}
}

func createNestedPartialEntry(t *testing.T, path, kind string) {
	t.Helper()
	var err error
	switch kind {
	case "partial":
		err = os.Mkdir(path, 0o700)
	case "file":
		err = os.WriteFile(path, []byte("partial"), 0o600)
	case "symlink":
		err = os.Symlink(t.TempDir(), path)
	case "dangling":
		err = os.Symlink(filepath.Join(t.TempDir(), "missing"), path)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestNestedTaskEntryRejectsChangedBindingInvalidIDAndCanceledRead(t *testing.T) {
	store, binding := nestedEntryTestStore(t)
	id := strings.Repeat("a", 32)
	changed := binding
	changed.inode++
	if _, err := readNestedTaskEntry(t.Context(), store.Root, id, changed); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed root binding = %v", err)
	}
	if _, err := readNestedTaskEntry(t.Context(), store.Root, "invalid", binding); !errors.Is(err, recordid.ErrInvalidTaskID) {
		t.Fatalf("invalid task ID = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readNestedTaskEntry(ctx, store.Root, id, binding); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read = %v", err)
	}
}

func TestNestedTaskEntryRejectsReplacementWithIdenticalRootMetadata(t *testing.T) {
	store, binding := nestedEntryTestStore(t)
	metadata, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(store.Root, store.Root+"-retained"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(store.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(store.Root, "root.json"), metadata, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = readNestedTaskEntry(t.Context(), store.Root, strings.Repeat("a", 32), binding); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("replacement with copied root metadata was accepted: %v", err)
	}
}
