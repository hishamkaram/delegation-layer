package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/leasefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retentionpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retirementfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementfault"
)

func TestRetirementReclaimVisitsEachEntryOnceAcrossBoundedPasses(t *testing.T) {
	s := retentionStore(t)
	var retired []string
	for range 3 {
		td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
		publishedRetirementTask(t, td)
		_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
		testassert.Must(t, err)
		retired = append(retired, td.TaskID)
	}
	unrecorded := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, unrecorded)
	testassert.Must(t, os.Rename(filepath.Join(s.Root, "tasks", unrecorded.TaskID), retentionpath.Entry(s.Root, unrecorded.TaskID)))
	all := append(slices.Clone(retired), unrecorded.TaskID)
	slices.Sort(all)

	if _, err := s.ReclaimRetiredTasksContext(t.Context(), "", 0, reclaimTestBudget); !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("zero limit = %v, want %v", err, task.ErrInvariantFault)
	}
	if _, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, 0); !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("zero budget = %v, want %v", err, task.ErrInvariantFault)
	}
	// An elapsed budget still visits one entry, then yields the rest.
	first, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, time.Nanosecond)
	testassert.Must(t, err)
	if !first.More || first.Last != all[0] || len(first.Reclaimed)+len(first.Pending) != 1 {
		t.Fatalf("budget-bounded pass = %+v, want only %s", first, all[0])
	}
	visitedFirst := append(slices.Clone(first.Reclaimed), pendingNames(first.Pending)...)
	visited := visitedFirst
	reclaimed := slices.Clone(first.Reclaimed)
	pending := slices.Clone(first.Pending)
	after := first.Last
	for pass := 0; ; pass++ {
		result, err := s.ReclaimRetiredTasksContext(t.Context(), after, 2, reclaimTestBudget)
		testassert.Must(t, err)
		visited = append(visited, append(slices.Clone(result.Reclaimed), pendingNames(result.Pending)...)...)
		reclaimed = append(reclaimed, result.Reclaimed...)
		pending = append(pending, result.Pending...)
		if want := pass == 0; result.More != want {
			t.Fatalf("pass %d More = %t, want %t", pass, result.More, want)
		}
		if !result.More {
			break
		}
		after = result.Last
	}
	slices.Sort(visited)
	slices.Sort(reclaimed)
	slices.Sort(retired)
	if !reflect.DeepEqual(visited, all) || !reflect.DeepEqual(reclaimed, retired) {
		t.Fatalf("visited %v reclaimed %v, want visited %v reclaimed %v", visited, reclaimed, all, retired)
	}
	if want := []ReclaimPending{{Name: unrecorded.TaskID, Reason: ReclaimPendingRecordMissing}}; !slices.Equal(pending, want) {
		t.Fatalf("pending = %+v, want %+v", pending, want)
	}
	for _, id := range retired {
		testfiles.RequireAbsent(t, retentionpath.Entry(s.Root, id))
	}
}

func pendingNames(pending []ReclaimPending) []string {
	names := make([]string, 0, len(pending))
	for _, entry := range pending {
		names = append(names, entry.Name)
	}
	return names
}

// A stray file in the trash is neither pending work nor removed. Anything else
// without an identity still is pending, because it might be a retired task.
func TestRetirementReclaimLeavesStrayFiles(t *testing.T) {
	s := retentionStore(t)
	id := retiredTrashEntry(t, s)
	trash := retentionpath.Removed(s.Root)
	testassert.Must(t, os.WriteFile(filepath.Join(trash, ".DS_Store"), []byte("stray"), 0o644))
	testassert.Must(t, os.Mkdir(filepath.Join(trash, "not-a-task"), 0o700))
	count, err := s.PendingRetirementReclamationContext(t.Context())
	testassert.Must(t, err)
	if count != 2 {
		t.Fatalf("pending count = %d, want the retired task and the odd directory", count)
	}
	result, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
	testassert.Must(t, err)
	if want := []ReclaimPending{{Name: "not-a-task", Reason: ReclaimPendingUnrecognized}}; !slices.Equal(result.Pending, want) || !slices.Equal(result.Reclaimed, []string{id}) {
		t.Fatalf("result = %+v, want %s reclaimed and %+v pending", result, id, want)
	}
	if data, err := os.ReadFile(filepath.Join(trash, ".DS_Store")); err != nil || string(data) != "stray" {
		t.Fatalf("stray file = %q, %v; want it unchanged", data, err)
	}
}

func TestRetirementReclaimResumesAfterPartialRemoval(t *testing.T) {
	s := retentionStore(t)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)
	_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	testassert.Must(t, err)
	injected := errors.New("injected reclaim fault")
	s.SetFaultInjector(&retirementfault.Persistent{ReclaimErr: injected})
	_, err = s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
	s.SetFaultInjector(nil)
	if !errors.Is(err, injected) {
		t.Fatalf("faulted reclaim = %v", err)
	}
	// A partial removal leaves the same directory inode behind.
	testassert.Must(t, os.RemoveAll(filepath.Join(retentionpath.Entry(s.Root, td.TaskID), "raw")))
	reopened := reopenRetentionStore(t, s)
	result, err := reopened.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
	testassert.Must(t, err)
	if !reflect.DeepEqual(result.Reclaimed, []string{td.TaskID}) {
		t.Fatalf("resumed reclaim = %+v", result)
	}
	testfiles.RequireAbsent(t, retentionpath.Entry(reopened.Root, td.TaskID))
	record, err := reopened.ReadTaskRetirementContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if record == nil {
		t.Fatal("reclamation removed the permanent ID fence")
	}
}

// A same-named directory that is not the recorded inode is never renamed or
// removed, in either the task namespace or trash.
func TestRetirementNeverDeletesARecreatedDirectory(t *testing.T) {
	t.Run("task namespace", func(t *testing.T) {
		s := retentionStore(t)
		td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
		publishedRetirementTask(t, td)
		s.SetFaultInjector(&retirementfault.Persistent{RenameErr: errors.New("injected rename failure")})
		_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
		s.SetFaultInjector(nil)
		if err == nil {
			t.Fatal("rename fault was not reported")
		}
		source := filepath.Join(s.Root, "tasks", td.TaskID)
		testassert.Must(t, os.Rename(source, filepath.Join(t.TempDir(), "original")))
		testassert.Must(t, os.Mkdir(source, 0o700))
		testfiles.Write(t, filepath.Join(source, "marker"), []byte("recreated"))
		_, err = s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
		if !errors.Is(err, taskretirement.ErrTaskRetirementConflict) {
			t.Fatalf("recreated directory retirement = %v", err)
		}
		if string(testfiles.Read(t, filepath.Join(source, "marker"))) != "recreated" {
			t.Fatal("recreated directory changed")
		}
		testfiles.RequireAbsent(t, retentionpath.Entry(s.Root, td.TaskID))
	})
	t.Run("trash", func(t *testing.T) {
		s := retentionStore(t)
		td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
		publishedRetirementTask(t, td)
		_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
		testassert.Must(t, err)
		trashed := retentionpath.Entry(s.Root, td.TaskID)
		testassert.Must(t, os.Rename(trashed, filepath.Join(t.TempDir(), "original")))
		testassert.Must(t, os.Mkdir(trashed, 0o700))
		result, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
		testassert.Must(t, err)
		want := []ReclaimPending{{Name: td.TaskID, Reason: ReclaimPendingIdentityMismatch}}
		if len(result.Reclaimed) != 0 || !slices.Equal(result.Pending, want) {
			t.Fatalf("reclaim of replaced trash = %+v", result)
		}
		if _, err = os.Lstat(trashed); err != nil {
			t.Fatalf("replaced trash entry was removed: %v", err)
		}
	})
	t.Run("trash without record", func(t *testing.T) {
		s := retentionStore(t)
		td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
		publishedRetirementTask(t, td)
		trashed := retentionpath.Entry(s.Root, td.TaskID)
		testassert.Must(t, os.MkdirAll(filepath.Dir(trashed), 0o700))
		testassert.Must(t, os.Rename(filepath.Join(s.Root, "tasks", td.TaskID), trashed))
		if _, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{}); !errors.Is(err, taskretirement.ErrTaskRetirementConflict) {
			t.Fatalf("trash without record = %v, want %v", err, taskretirement.ErrTaskRetirementConflict)
		}
		result, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
		testassert.Must(t, err)
		want := []ReclaimPending{{Name: td.TaskID, Reason: ReclaimPendingRecordMissing}}
		if !slices.Equal(result.Pending, want) {
			t.Fatalf("reclaim without record = %+v", result)
		}
		if _, err = os.Lstat(trashed); err != nil {
			t.Fatalf("unrecorded trash entry was removed: %v", err)
		}
	})
}

// An unreadable retirement record preserves its trash entry and carries the
// read failure as the pending cause. A namespace cleanup fault that ends the
// pass keeps that read failure beside it.
func TestRetirementReclaimCarriesTheUnreadableRecordCause(t *testing.T) {
	unreadable := func(t *testing.T) (*Store, string) {
		t.Helper()
		s := retentionStore(t)
		td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
		publishedRetirementTask(t, td)
		_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
		testassert.Must(t, err)
		record := retentionpath.Record(s.Root, td.TaskID)
		testassert.Must(t, os.Remove(record))
		testassert.Must(t, os.WriteFile(record, []byte(`{"schema_version":1,"schema_version":1}`), 0o600))
		return s, td.TaskID
	}
	t.Run("pending cause", func(t *testing.T) {
		s, id := unreadable(t)
		result, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
		testassert.Must(t, err)
		if len(result.Reclaimed) != 0 || len(result.Pending) != 1 || result.Pending[0].Name != id || result.Pending[0].Reason != ReclaimPendingRecordUnreadable || !errors.Is(result.Pending[0].Cause, controlrecord.ErrDuplicateKey) {
			t.Fatalf("reclaim over an unreadable record = %+v; want it pending with the duplicate-key cause", result)
		}
		if _, err = os.Lstat(retentionpath.Entry(s.Root, id)); err != nil {
			t.Fatalf("trash entry with an unreadable record was removed: %v", err)
		}
	})
	t.Run("beside a namespace cleanup fault", func(t *testing.T) {
		s, id := unreadable(t)
		fault := &leasefixture.Unlock{Name: id + ".lock", Failure: errors.New("fixture namespace unlock failure")}
		s.SetFaultInjector(fault)
		var cleanup *NamespaceCleanupError
		t.Cleanup(func() {
			fault.Failure = nil
			if cleanup != nil {
				testassert.Must(t, cleanup.Release())
			}
			s.SetFaultInjector(nil)
		})
		_, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
		if !errors.Is(err, fault.Failure) || !errors.Is(err, controlrecord.ErrDuplicateKey) || !errors.As(err, &cleanup) {
			t.Fatalf("reclaim with a namespace cleanup fault = %v; want the cleanup fault and the record read failure", err)
		}
	})
}

// reclaimProofFault fails the retirement barrier of one directory. With
// afterRemoval set it fails only once the reclaim removal has been reached.
type reclaimProofFault struct {
	faultfixture.BaseFaultInjector
	mu           sync.Mutex
	directory    string
	afterRemoval bool
	removing     bool
	failed       int
	vanish       func(path string)
}

func (f *reclaimProofFault) OnRetirementRename(string, string) error { return nil }
func (f *reclaimProofFault) OnRetirementReclaim(string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removing = true
	return nil
}

func (f *reclaimProofFault) OnRetirementBarrier(directory string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if directory != f.directory || (f.afterRemoval && !f.removing) {
		return nil
	}
	f.failed++
	return errors.New("injected retirement proof barrier fault")
}

func (f *reclaimProofFault) OnLockOpen(path string) error {
	if f.vanish != nil {
		f.vanish(path)
	}
	return nil
}

func retiredTrashEntry(t *testing.T, s *Store) string {
	t.Helper()
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)
	result, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	testassert.Must(t, err)
	if !result.Retired || !result.CleanupPending {
		t.Fatalf("fixture retirement = %+v", result)
	}
	return td.TaskID
}

func requireTrashIntact(t *testing.T, s *Store, id string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(retentionpath.Entry(s.Root, id), "task.json")); err != nil {
		t.Fatalf("reclaim removed retired contents before its proof: %v", err)
	}
}

// Reclamation deletes a retired tree only after the retirement record and
// both rename parents are proven: the retirement that moved it may have
// returned before any of them was durable.
func TestRetirementReclaimProvesEachPrerequisiteBeforeRemoval(t *testing.T) {
	prerequisites := map[string]func(*Store) string{
		"retirement record": func(s *Store) string { return retentionpath.Records(s.Root) },
		"tasks parent":      func(s *Store) string { return filepath.Join(s.Root, "tasks") },
		"trash parent":      func(s *Store) string { return retentionpath.Removed(s.Root) },
	}
	for name, directory := range prerequisites {
		t.Run(name, func(t *testing.T) {
			s := retentionStore(t)
			id := retiredTrashEntry(t, s)
			fault := &reclaimProofFault{directory: directory(s)}
			s.SetFaultInjector(fault)
			for attempt := range 2 {
				result, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
				if !errors.Is(err, prooferr.ErrUncertainDurability) || len(result.Reclaimed) != 0 || fault.removing {
					t.Fatalf("attempt %d with failing proof = %+v, %v (removal reached=%t)", attempt, result, err, fault.removing)
				}
				requireTrashIntact(t, s, id)
			}
			s.SetFaultInjector(nil)
			result, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
			testassert.Must(t, err)
			if len(result.Reclaimed) != 1 || result.Reclaimed[0] != id {
				t.Fatalf("reclaim after the fault cleared = %+v", result)
			}
			testfiles.RequireAbsent(t, retentionpath.Entry(s.Root, id))
		})
	}
}

// A failed barrier acknowledging a removal, or an entry that vanished under
// the namespace lease, is uncertain durability, never a reclaimed entry.
func TestRetirementReclaimClassifiesFailedRemovalAcknowledgement(t *testing.T) {
	t.Run("after removal", func(t *testing.T) {
		s := retentionStore(t)
		id := retiredTrashEntry(t, s)
		fault := &reclaimProofFault{directory: retentionpath.Removed(s.Root), afterRemoval: true}
		s.SetFaultInjector(fault)
		result, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
		s.SetFaultInjector(nil)
		if !errors.Is(err, prooferr.ErrUncertainDurability) || len(result.Reclaimed) != 0 || fault.failed != 1 {
			t.Fatalf("failed removal acknowledgement = %+v, %v (failures=%d)", result, err, fault.failed)
		}
		testfiles.RequireAbsent(t, retentionpath.Entry(s.Root, id))
	})
	t.Run("vanished entry", func(t *testing.T) {
		s := retentionStore(t)
		id := retiredTrashEntry(t, s)
		moved := filepath.Join(s.Root, "moved-"+id)
		fault := &reclaimProofFault{directory: retentionpath.Removed(s.Root)}
		fault.vanish = func(path string) {
			if filepath.Base(path) == id+".lock" {
				testassert.Must(t, os.Rename(retentionpath.Entry(s.Root, id), moved))
			}
		}
		s.SetFaultInjector(fault)
		result, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
		s.SetFaultInjector(nil)
		if !errors.Is(err, prooferr.ErrUncertainDurability) || len(result.Reclaimed) != 0 || fault.failed != 1 || fault.removing {
			t.Fatalf("vanished entry acknowledgement = %+v, %v (failures=%d)", result, err, fault.failed)
		}
		if _, statErr := os.Stat(filepath.Join(moved, "task.json")); statErr != nil {
			t.Fatalf("vanished entry was touched: %v", statErr)
		}
	})
}
