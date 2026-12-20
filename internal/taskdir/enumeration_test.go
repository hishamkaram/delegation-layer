package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/treefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/workspacepath"
	"golang.org/x/sys/unix"
)

func TestStopRecordDiscoveryKeepsAbsenceAndEntryIdentity(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
	ids, err := td.discoverStopRecordIDs()
	if err != nil || !ids.Empty() {
		t.Fatalf("absent stop directory = %+v, %v; want empty and nil", ids, err)
	}
	stopDir := filepath.Join(td.Dir, "stop")
	testassert.Must(t, os.Mkdir(stopDir, 0o700))
	ids, err = td.discoverStopRecordIDs()
	if err != nil || !ids.Empty() {
		t.Fatalf("empty stop directory = %+v, %v; want empty and nil", ids, err)
	}
	testassert.Must(t, os.WriteFile(filepath.Join(stopDir, "unexpected"), nil, 0o600))
	if _, err = td.discoverStopRecordIDs(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unexpected stop entry = %v, want evidence fault", err)
	}
}

func TestTaskIDsAbsentParentListsNothingAndCreatesNothing(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	before := testfiles.Snapshot(t, store.Root)
	ids, err := store.TaskIDs(t.Context())
	if err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("absent parent = %v, %v; want empty list and nil", ids, err)
	}
	if _, err = os.Lstat(filepath.Join(store.Root, "tasks")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("listing created the tasks parent: %v", err)
	}
	if after := testfiles.Snapshot(t, store.Root); !reflect.DeepEqual(after, before) {
		t.Fatalf("listing changed the store:\nbefore %v\nafter  %v", before, after)
	}
	requireMaintenanceReleased(t, store)
}

func TestTaskIDsEmptyParentListsNothing(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	storefixture.TasksDir(t, store.Root)
	ids, err := store.TaskIDs(t.Context())
	if err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("empty parent = %v, %v; want empty list and nil", ids, err)
	}
	requireMaintenanceReleased(t, store)
}

// Prepared tasks and a bare private directory with no locks or records are
// all candidates, returned in sorted order. Every prepared record is replaced
// by unreadable garbage, so a listing that read or validated any record would
// fail; the store tree is unchanged, so it created no directory, file or lock.
func TestTaskIDsListsSortedCandidatesWithoutReadingOrCreating(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	var want []string
	for range 3 {
		td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
		testassert.Must(t, filepath.WalkDir(td.Dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() || strings.HasSuffix(path, ".lock") {
				return err
			}
			if err = os.WriteFile(path, []byte("not a record"), 0o600); err != nil {
				return err
			}
			return os.Chmod(path, 0)
		}))
		want = append(want, td.TaskID)
	}
	partial := taskfixture.ID(t)
	testassert.Must(t, os.Mkdir(filepath.Join(store.Root, "tasks", partial), 0o700))
	want = append(want, partial)
	slices.Sort(want)
	before := testfiles.Snapshot(t, store.Root)

	ids, err := store.TaskIDs(t.Context())
	if err != nil || !slices.Equal(ids, want) {
		t.Fatalf("candidates = %v, %v; want %v and nil", ids, err, want)
	}
	if after := testfiles.Snapshot(t, store.Root); !reflect.DeepEqual(after, before) {
		t.Fatalf("listing changed the store:\nbefore %v\nafter  %v", before, after)
	}
	requireMaintenanceReleased(t, store)
}

func TestTaskIDsRefusesNonCanonicalEntries(t *testing.T) {
	directory := func(name string, mode os.FileMode) func(*testing.T, string, string) string {
		return func(t *testing.T, parent, _ string) string {
			path := filepath.Join(parent, name)
			testassert.Must(t, os.Mkdir(path, 0o700))
			testassert.Must(t, os.Chmod(path, mode))
			return name
		}
	}
	cases := []struct {
		name  string
		entry func(t *testing.T, parent, valid string) string
	}{
		{name: "malformed name", entry: directory("not-a-task", 0o700)},
		{name: "uppercase identity", entry: directory(strings.Repeat("A", 32), 0o700)},
		{name: "short identity", entry: directory(strings.Repeat("a", 31), 0o700)},
		{name: "unsafe directory mode", entry: func(t *testing.T, parent, _ string) string {
			return directory(taskfixture.ID(t), 0o755)(t, parent, "")
		}},
		{name: "regular file", entry: func(t *testing.T, parent, _ string) string {
			id := taskfixture.ID(t)
			testassert.Must(t, os.WriteFile(filepath.Join(parent, id), nil, 0o600))
			return id
		}},
		{name: "symlink to a task", entry: func(t *testing.T, parent, valid string) string {
			id := taskfixture.ID(t)
			testassert.Must(t, os.Symlink(filepath.Join(parent, valid), filepath.Join(parent, id)))
			return id
		}},
		{name: "dangling symlink", entry: func(t *testing.T, parent, _ string) string {
			id := taskfixture.ID(t)
			testassert.Must(t, os.Symlink(filepath.Join(parent, "missing"), filepath.Join(parent, id)))
			return id
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			valid := taskfixture.Prepared(t, store.RootID, store.CreateTask)
			name := test.entry(t, filepath.Join(store.Root, "tasks"), valid.TaskID)

			ids, err := store.TaskIDs(t.Context())
			if ids != nil || !errors.Is(err, task.ErrEvidenceFault) || !strings.Contains(err.Error(), "task entry "+`"`+name+`"`) {
				t.Fatalf("entry %q = %v, %v; want named task evidence fault and no list", name, ids, err)
			}
			requireMaintenanceReleased(t, store)
		})
	}
}

func TestTaskIDsRefusesUnusableParent(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, parent string)
	}{
		{name: "regular file", setup: func(t *testing.T, parent string) {
			testassert.Must(t, os.WriteFile(parent, nil, 0o600))
		}},
		{name: "dangling symlink", setup: func(t *testing.T, parent string) {
			testassert.Must(t, os.Symlink(filepath.Join(filepath.Dir(parent), "missing"), parent))
		}},
		{name: "symlink to a directory", setup: func(t *testing.T, parent string) {
			target := filepath.Join(filepath.Dir(parent), "elsewhere")
			testassert.Must(t, os.Mkdir(target, 0o700))
			testassert.Must(t, os.Symlink(target, parent))
		}},
		{name: "unsafe mode", setup: func(t *testing.T, parent string) {
			testassert.Must(t, os.Mkdir(parent, 0o700))
			testassert.Must(t, os.Chmod(parent, 0o755))
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			test.setup(t, filepath.Join(store.Root, "tasks"))
			ids, err := store.TaskIDs(t.Context())
			if ids != nil || err == nil || dirscan.Absent(err) {
				t.Fatalf("unusable parent = %v, %v; want a non-absence refusal", ids, err)
			}
			requireMaintenanceReleased(t, store)
		})
	}
}

func TestTaskIDsHonorsCallerLifetime(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	taskfixture.Prepared(t, store.RootID, store.CreateTask)

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if ids, listErr := store.TaskIDs(canceled); ids != nil || !errors.Is(listErr, context.Canceled) {
		t.Fatalf("canceled listing = %v, %v; want context.Canceled", ids, listErr)
	}
	var missing context.Context
	if ids, listErr := store.TaskIDs(missing); ids != nil || !errors.Is(listErr, context.Canceled) {
		t.Fatalf("nil-context listing = %v, %v; want context.Canceled", ids, listErr)
	}

	testassert.Must(t, store.maintLock.LockEX(t.Context()))
	deadline, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	ids, err := store.TaskIDs(deadline)
	testassert.Must(t, store.maintLock.Unlock())
	if ids != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("listing during maintenance = %v, %v; want deadline", ids, err)
	}
	requireMaintenanceReleased(t, store)
}

func TestTaskIDsRefusesClosedStore(t *testing.T) {
	store, err := InitStore(filepath.Join(t.TempDir(), "state"))
	testassert.Must(t, err)
	storefixture.TasksDir(t, store.Root)
	testassert.Must(t, store.Close())
	if ids, listErr := store.TaskIDs(t.Context()); ids != nil || listErr == nil {
		t.Fatalf("closed store listing = %v, %v; want refusal", ids, listErr)
	}
}

// A maintenance release fault invalidates the listing, whether the scan
// succeeded or refused an entry, and is joined to the scan's own fault rather
// than replacing it. The injected EIO replaces the store's exact maintenance
// LOCK_UN before the kernel call, so the native shared lease is still held
// afterwards; the listing's own reference is then released by retrying Unlock
// through the same store before Store.Close.
func TestTaskIDsJoinsMaintenanceReleaseFault(t *testing.T) {
	for name, malformed := range map[string]bool{"clean scan": false, "refused entry": true} {
		t.Run(name, func(t *testing.T) {
			store, err := InitStore(filepath.Join(t.TempDir(), "state"))
			testassert.Must(t, err)
			// retained marks the listing's shared reference whose release was
			// faulted; only that known reference is retried.
			retained := false
			t.Cleanup(func() {
				store.SetFaultInjector(nil)
				var releaseErr error
				if retained {
					releaseErr = store.maintLock.Unlock()
				}
				testassert.Must(t, errors.Join(releaseErr, store.Close()))
			})
			parent := storefixture.TasksDir(t, store.Root)
			testassert.Must(t, os.Mkdir(filepath.Join(parent, taskfixture.ID(t)), 0o700))
			if malformed {
				testassert.Must(t, os.Mkdir(filepath.Join(parent, "not-a-task"), 0o700))
			}
			fault := &lifetimeOwnerReleaseFault{failPath: ".maintenance.lock", failures: []error{unix.EIO}}
			store.SetFaultInjector(fault)
			ids, listErr := store.TaskIDs(t.Context())
			store.SetFaultInjector(nil)
			retained = len(fault.failures) == 0
			if ids != nil || !errors.Is(listErr, unix.EIO) || errors.Is(listErr, task.ErrEvidenceFault) != malformed {
				t.Fatalf("listing = %v, %v; want the joined maintenance release fault (entry fault %t)", ids, listErr, malformed)
			}
			if calls := fault.unlockCalls(".maintenance.lock"); calls != 1 || len(fault.failures) != 0 {
				t.Fatalf("maintenance unlock calls = %d with %d unused faults; want one injected release", calls, len(fault.failures))
			}

			other, err := OpenStore(store.Root)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, other.Close()) })
			if err = other.maintLock.LockEXNonblocking(); !errors.Is(err, task.ErrLockBusy) {
				t.Fatalf("maintenance lease after the failed release = %v; want it still held", err)
			}
			testassert.Must(t, store.maintLock.Unlock())
			retained = false
			testassert.Must(t, store.Close())
			testassert.Must(t, other.maintLock.LockEXNonblocking())
			testassert.Must(t, other.maintLock.Unlock())
		})
	}
}

func TestInspectionOperationIDsAbsentParentCreatesNothing(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	before := testfiles.Snapshot(t, store.Root)
	ids, err := store.InspectionOperationIDs(t.Context())
	if err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("absent inspections = %v, %v; want nonnil empty list", ids, err)
	}
	if after := testfiles.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("listing changed root: before %v, after %v", before, after)
	}
	requireMaintenanceReleased(t, store)
}

func TestInspectionOperationIDsIncludesOrphansWithoutReadingRecords(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	var expected []string
	for range 2 {
		id := taskfixture.ID(t)
		operation, err := store.OpenInspectionContext(t.Context(), id, true)
		testassert.Must(t, err)
		testassert.Must(t, operation.Close())
		testassert.Must(t, os.WriteFile(filepath.Join(store.Root, "inspections", id, "request.json"), []byte("unreadable request"), 0o600))
		expected = append(expected, id)
	}
	orphan := taskfixture.ID(t)
	testassert.Must(t, os.Mkdir(filepath.Join(store.Root, "inspections", orphan), 0o700))
	expected = append(expected, orphan)
	slices.Sort(expected)
	before := testfiles.Snapshot(t, store.Root)
	ids, err := store.InspectionOperationIDs(t.Context())
	if err != nil || !slices.Equal(ids, expected) {
		t.Fatalf("inspection candidates = %v, %v; want %v", ids, err, expected)
	}
	if after := testfiles.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("candidate listing modified records: before %v, after %v", before, after)
	}
	requireMaintenanceReleased(t, store)
}

func TestInspectionOperationIDsRefusesHiddenWorkEntries(t *testing.T) {
	for _, kind := range []string{"symlink", "malformed", "unsafe-mode", "regular-file"} {
		t.Run(kind, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			id := taskfixture.ID(t)
			operation, err := store.OpenInspectionContext(t.Context(), id, true)
			testassert.Must(t, err)
			testassert.Must(t, operation.Close())
			parent := filepath.Join(store.Root, "inspections")
			candidate := filepath.Join(parent, taskfixture.ID(t))
			switch kind {
			case "symlink":
				testassert.Must(t, os.Symlink(filepath.Join(parent, id), candidate))
			case "malformed":
				testassert.Must(t, os.Mkdir(filepath.Join(parent, "not-an-operation"), 0o700))
			case "unsafe-mode":
				testassert.Must(t, os.Mkdir(candidate, 0o700))
				testassert.Must(t, os.Chmod(candidate, 0o755))
			case "regular-file":
				testassert.Must(t, os.WriteFile(candidate, nil, 0o600))
			}
			ids, err := store.InspectionOperationIDs(t.Context())
			if ids != nil || !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("unsafe candidate = %v, %v; want evidence refusal and no partial list", ids, err)
			}
			requireMaintenanceReleased(t, store)
		})
	}
}

func TestInspectionOperationIDsHonorsCancellationAndClosedRoot(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if ids, err := store.InspectionOperationIDs(canceled); ids != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled listing = %v, %v", ids, err)
	}
	testassert.Must(t, store.Close())
	if ids, err := store.InspectionOperationIDs(t.Context()); ids != nil || err == nil {
		t.Fatalf("closed root listing = %v, %v", ids, err)
	}
}

func workspaceOperationsParent(store *Store) string {
	return filepath.Join(store.Root, workspacepath.OperationsDirectory)
}

// requireMaintenanceReleased proves the listing left no shared maintenance
// lease behind, whatever its result.
func requireMaintenanceReleased(t *testing.T, store *Store) {
	t.Helper()
	testassert.Must(t, store.maintLock.LockEXNonblocking())
	testassert.Must(t, store.maintLock.Unlock())
}

func TestWorkspaceOperationIDsAbsentParentListsNothingAndCreatesNothing(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	ids, err := store.WorkspaceOperationIDs(t.Context())
	if err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("absent parent = %v, %v; want empty list and nil", ids, err)
	}
	if _, err = os.Lstat(workspaceOperationsParent(store)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("listing created the operations parent: %v", err)
	}
	requireMaintenanceReleased(t, store)
}

func TestWorkspaceOperationIDsEmptyParentListsNothing(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	testassert.Must(t, os.Mkdir(workspaceOperationsParent(store), 0o700))
	ids, err := store.WorkspaceOperationIDs(t.Context())
	if err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("empty parent = %v, %v; want empty list and nil", ids, err)
	}
}

// Journals opened through the production port and a bare orphan directory
// with no request record are all candidates, returned in sorted order.
func TestWorkspaceOperationIDsListsSortedCandidatesIncludingOrphans(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	var want []string
	for range 3 {
		id := taskfixture.ID(t)
		operation, err := store.OpenWorkspaceOperation(t.Context(), id, true)
		testassert.Must(t, err)
		testassert.Must(t, operation.Close())
		want = append(want, id)
	}
	orphan := taskfixture.ID(t)
	testassert.Must(t, os.Mkdir(filepath.Join(workspaceOperationsParent(store), orphan), 0o700))
	want = append(want, orphan)
	slices.Sort(want)

	ids, err := store.WorkspaceOperationIDs(t.Context())
	if err != nil || !slices.Equal(ids, want) {
		t.Fatalf("candidates = %v, %v; want %v and nil", ids, err, want)
	}
	if _, err = os.Lstat(filepath.Join(workspaceOperationsParent(store), orphan, "request.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan request state changed: %v", err)
	}
	requireMaintenanceReleased(t, store)
}

type workspaceOperationEntryCase struct {
	name  string
	entry func(t *testing.T, parent, valid string) string
}

func TestWorkspaceOperationIDsRefusesNonCanonicalEntries(t *testing.T) {
	directory := func(name string, mode os.FileMode) func(*testing.T, string, string) string {
		return func(t *testing.T, parent, _ string) string {
			path := filepath.Join(parent, name)
			testassert.Must(t, os.Mkdir(path, 0o700))
			testassert.Must(t, os.Chmod(path, mode))
			return name
		}
	}
	cases := []workspaceOperationEntryCase{
		{name: "malformed name", entry: directory("not-an-operation", 0o700)},
		{name: "uppercase identity", entry: directory(strings.Repeat("A", 32), 0o700)},
		{name: "short identity", entry: directory(strings.Repeat("a", 31), 0o700)},
		{name: "unsafe directory mode", entry: func(t *testing.T, parent, _ string) string {
			return directory(taskfixture.ID(t), 0o755)(t, parent, "")
		}},
		{name: "regular file", entry: func(t *testing.T, parent, _ string) string {
			id := taskfixture.ID(t)
			testassert.Must(t, os.WriteFile(filepath.Join(parent, id), nil, 0o600))
			return id
		}},
		{name: "symlink to an operation", entry: func(t *testing.T, parent, valid string) string {
			id := taskfixture.ID(t)
			testassert.Must(t, os.Symlink(filepath.Join(parent, valid), filepath.Join(parent, id)))
			return id
		}},
		{name: "dangling symlink", entry: func(t *testing.T, parent, _ string) string {
			id := taskfixture.ID(t)
			testassert.Must(t, os.Symlink(filepath.Join(parent, "missing"), filepath.Join(parent, id)))
			return id
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			valid := taskfixture.ID(t)
			operation, err := store.OpenWorkspaceOperation(t.Context(), valid, true)
			testassert.Must(t, err)
			testassert.Must(t, operation.Close())
			name := test.entry(t, workspaceOperationsParent(store), valid)

			ids, err := store.WorkspaceOperationIDs(t.Context())
			if ids != nil || !errors.Is(err, task.ErrEvidenceFault) || !strings.Contains(err.Error(), name) {
				t.Fatalf("entry %q = %v, %v; want named evidence fault and no list", name, ids, err)
			}
			requireMaintenanceReleased(t, store)
		})
	}
}

func TestWorkspaceOperationIDsRefusesUnusableParent(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, parent string)
	}{
		{name: "regular file", setup: func(t *testing.T, parent string) {
			testassert.Must(t, os.WriteFile(parent, nil, 0o600))
		}},
		{name: "dangling symlink", setup: func(t *testing.T, parent string) {
			testassert.Must(t, os.Symlink(filepath.Join(filepath.Dir(parent), "missing"), parent))
		}},
		{name: "symlink to a directory", setup: func(t *testing.T, parent string) {
			target := filepath.Join(filepath.Dir(parent), "elsewhere")
			testassert.Must(t, os.Mkdir(target, 0o700))
			testassert.Must(t, os.Symlink(target, parent))
		}},
		{name: "unsafe mode", setup: func(t *testing.T, parent string) {
			testassert.Must(t, os.Mkdir(parent, 0o700))
			testassert.Must(t, os.Chmod(parent, 0o755))
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			test.setup(t, workspaceOperationsParent(store))
			ids, err := store.WorkspaceOperationIDs(t.Context())
			if ids != nil || err == nil || dirscan.Absent(err) {
				t.Fatalf("unusable parent = %v, %v; want a non-absence refusal", ids, err)
			}
			requireMaintenanceReleased(t, store)
		})
	}
}

func TestWorkspaceOperationIDsHonorsCallerLifetime(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	operation, err := store.OpenWorkspaceOperation(t.Context(), taskfixture.ID(t), true)
	testassert.Must(t, err)
	testassert.Must(t, operation.Close())

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if ids, listErr := store.WorkspaceOperationIDs(canceled); ids != nil || !errors.Is(listErr, context.Canceled) {
		t.Fatalf("canceled listing = %v, %v; want context.Canceled", ids, listErr)
	}
	var missing context.Context
	if ids, listErr := store.WorkspaceOperationIDs(missing); ids != nil || !errors.Is(listErr, context.Canceled) {
		t.Fatalf("nil-context listing = %v, %v; want context.Canceled", ids, listErr)
	}

	testassert.Must(t, store.maintLock.LockEX(t.Context()))
	deadline, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	ids, err := store.WorkspaceOperationIDs(deadline)
	testassert.Must(t, store.maintLock.Unlock())
	if ids != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("listing during maintenance = %v, %v; want deadline", ids, err)
	}
	requireMaintenanceReleased(t, store)
}

func TestWorkspaceOperationIDsRefusesClosedStore(t *testing.T) {
	store, err := InitStore(filepath.Join(t.TempDir(), "state"))
	testassert.Must(t, err)
	testassert.Must(t, store.Close())
	if ids, listErr := store.WorkspaceOperationIDs(t.Context()); ids != nil || listErr == nil {
		t.Fatalf("closed store listing = %v, %v; want refusal", ids, listErr)
	}
}

func TestWorkspaceResourceIDsAbsentParentCreatesNothing(t *testing.T) {
	fixture := newExistingControlFixture(t)
	before := treefixture.Snapshot(t, fixture.store.Root)
	ids, err := fixture.store.WorkspaceResourceIDs(t.Context())
	if err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("absent physical candidates: %v %v", ids, err)
	}
	if after := treefixture.Snapshot(t, fixture.store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("listing initialized workspace storage")
	}
	requireMaintenanceReleased(t, fixture.store)
}

func TestWorkspaceResourceIDsIncludesPartialCandidatesWithoutRecordReads(t *testing.T) {
	fixture := newExistingControlFixture(t)
	id := strings.Repeat("a", 32)
	control, err := fixture.store.OpenWorkspace(t.Context(), id, true)
	if control != nil {
		fixture.controls = append(fixture.controls, control)
	}
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(fixture.store.Root, "workspaces", id, "request.json"), []byte("invalid request bytes"), 0o600))
	orphan := strings.Repeat("b", 32)
	testassert.Must(t, os.Mkdir(filepath.Join(fixture.store.Root, "workspaces", orphan), 0o700))
	before := treefixture.Snapshot(t, fixture.store.Root)
	ids, err := fixture.store.WorkspaceResourceIDs(t.Context())
	if err != nil || !slices.Equal(ids, []string{id, orphan}) {
		t.Fatalf("physical workspace candidates: %v %v", ids, err)
	}
	if after := treefixture.Snapshot(t, fixture.store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("listing read/repaired candidate record state")
	}
}

func TestWorkspaceResourceIDsRefusesMalformedUnsafeAndSymlinkCandidates(t *testing.T) {
	for _, kind := range []string{"malformed", "symlink", "mode", "file"} {
		t.Run(kind, func(t *testing.T) {
			fixture := newExistingControlFixture(t)
			parent := filepath.Join(fixture.store.Root, "workspaces")
			testassert.Must(t, os.Mkdir(parent, 0o700))
			candidate := filepath.Join(parent, strings.Repeat("a", 32))
			switch kind {
			case "malformed":
				testassert.Must(t, os.Mkdir(filepath.Join(parent, "not-a-resource"), 0o700))
			case "symlink":
				testassert.Must(t, os.Symlink("..", candidate))
			case "mode":
				testassert.Must(t, os.Mkdir(candidate, 0o700))
				testassert.Must(t, os.Chmod(candidate, 0o755))
			case "file":
				testassert.Must(t, os.WriteFile(candidate, nil, 0o600))
			}
			ids, err := fixture.store.WorkspaceResourceIDs(t.Context())
			if ids != nil || !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("unsafe candidate hidden: ids=%v error=%v", ids, err)
			}
			requireMaintenanceReleased(t, fixture.store)
		})
	}
}

func TestWorkspaceResourceIDsHonorsCancellationAndClosedStore(t *testing.T) {
	fixture := newExistingControlFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ids, err := fixture.store.WorkspaceResourceIDs(ctx); ids != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled candidates: %v %v", ids, err)
	}
	testassert.Must(t, fixture.store.Close())
	if ids, err := fixture.store.WorkspaceResourceIDs(t.Context()); ids != nil || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed candidates: %v %v", ids, err)
	}
}
