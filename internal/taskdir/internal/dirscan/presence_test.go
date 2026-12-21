package dirscan_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func requireEntryExists(t *testing.T, s *taskdir.Store, id string, want bool) {
	t.Helper()
	got, err := s.TaskEntryExists(id)
	testassert.Must(t, err)
	if got != want {
		t.Fatalf("TaskEntryExists(%s) = %t, want %t", id, got, want)
	}
}

func TestTaskEntryExistsReportsAbsenceAndLeavesStoreUnchanged(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	tasks := storefixture.TasksDir(t, s.Root)
	id := taskfixture.ID(t)
	before := testfiles.Snapshot(t, s.Root)
	requireEntryExists(t, s, id, false)
	if after := testfiles.Snapshot(t, s.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("absence check changed the store:\nbefore=%v\nafter=%v", before, after)
	}
	if _, err := os.Lstat(filepath.Join(tasks, id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absence check created the entry: %v", err)
	}
}

func TestTaskEntryExistsTreatsMissingTasksDirectoryAsAbsent(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	if _, err := os.Lstat(filepath.Join(s.Root, "tasks")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fresh store already has a tasks directory: %v", err)
	}
	before := testfiles.Snapshot(t, s.Root)
	requireEntryExists(t, s, taskfixture.ID(t), false)
	if after := testfiles.Snapshot(t, s.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("missing tasks directory check changed the store:\nbefore=%v\nafter=%v", before, after)
	}
}

func TestTaskEntryExistsReportsPreparedTask(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	before := testfiles.Snapshot(t, s.Root)
	requireEntryExists(t, s, td.TaskID, true)
	if after := testfiles.Snapshot(t, s.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("presence check changed the store:\nbefore=%v\nafter=%v", before, after)
	}
}

func TestTaskEntryExistsReportsPartialDirectoryMissingLocks(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	id := taskfixture.ID(t)
	testassert.Must(t, os.Mkdir(filepath.Join(storefixture.TasksDir(t, s.Root), id), 0o700))
	if _, err := s.OpenTask(id); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("OpenTask on a partial directory = %v, want not-exist", err)
	}
	before := testfiles.Snapshot(t, s.Root)
	requireEntryExists(t, s, id, true)
	if after := testfiles.Snapshot(t, s.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("presence check changed the store:\nbefore=%v\nafter=%v", before, after)
	}
}

func TestTaskEntryExistsReportsRegularFileAtID(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	id := taskfixture.ID(t)
	testassert.Must(t, os.WriteFile(filepath.Join(storefixture.TasksDir(t, s.Root), id), []byte("x"), 0o600))
	requireEntryExists(t, s, id, true)
}

func TestTaskEntryExistsNeverFollowsSymlinkAtID(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	tasks := storefixture.TasksDir(t, s.Root)
	outside := t.TempDir()
	cases := map[string]string{
		"dangling": filepath.Join(outside, "missing"),
		"live":     outside,
	}
	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			id := taskfixture.ID(t)
			link := filepath.Join(tasks, id)
			testassert.Must(t, os.Symlink(target, link))
			before := testfiles.Snapshot(t, outside)
			requireEntryExists(t, s, id, true)
			if after := testfiles.Snapshot(t, outside); !reflect.DeepEqual(before, after) {
				t.Fatalf("presence check touched the symlink target:\nbefore=%v\nafter=%v", before, after)
			}
			if got, err := os.Readlink(link); err != nil || got != target {
				t.Fatalf("symlink changed: %q, %v", got, err)
			}
		})
	}
}

func TestTaskEntryExistsRejectsInvalidID(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	for _, id := range []string{"", "short", "../" + taskfixture.ID(t), "ABCDEF0123456789ABCDEF0123456789", taskfixture.ID(t) + "0"} {
		got, err := s.TaskEntryExists(id)
		if !errors.Is(err, recordid.ErrInvalidTaskID) || got {
			t.Fatalf("TaskEntryExists(%q) = %t, %v; want false, ErrInvalidTaskID", id, got, err)
		}
	}
}

func TestTaskEntryExistsPreservesClosedStoreError(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	testassert.Must(t, s.Close())
	got, err := s.TaskEntryExists(taskfixture.ID(t))
	if err == nil || got {
		t.Fatalf("TaskEntryExists on a closed store = %t, %v; want error", got, err)
	}
	if errors.Is(err, os.ErrNotExist) {
		t.Fatalf("closed store was reported as absence: %v", err)
	}
}

func TestTaskEntryExistsPreservesUnsafeTasksDirectoryErrors(t *testing.T) {
	t.Run("symlinked tasks directory", func(t *testing.T) {
		s := storefixture.Open(t, taskdir.InitStore)
		tasks := filepath.Join(s.Root, "tasks")
		real := filepath.Join(t.TempDir(), "elsewhere")
		testassert.Must(t, os.Mkdir(real, 0o700))
		testassert.Must(t, os.Symlink(real, tasks))
		got, err := s.TaskEntryExists(taskfixture.ID(t))
		if err == nil || got {
			t.Fatalf("symlinked tasks directory = %t, %v; want error", got, err)
		}
	})
	t.Run("unsafe tasks directory mode", func(t *testing.T) {
		s := storefixture.Open(t, taskdir.InitStore)
		tasks := storefixture.TasksDir(t, s.Root)
		testassert.Must(t, os.Chmod(tasks, 0o755))
		t.Cleanup(func() { testassert.Must(t, os.Chmod(tasks, 0o700)) })
		got, err := s.TaskEntryExists(taskfixture.ID(t))
		if !errors.Is(err, task.ErrEvidenceFault) || got {
			t.Fatalf("unsafe tasks mode = %t, %v; want false, ErrEvidenceFault", got, err)
		}
	})
	t.Run("tasks is a regular file", func(t *testing.T) {
		s := storefixture.Open(t, taskdir.InitStore)
		testassert.Must(t, os.WriteFile(filepath.Join(s.Root, "tasks"), nil, 0o600))
		got, err := s.TaskEntryExists(taskfixture.ID(t))
		if err == nil || got {
			t.Fatalf("regular-file tasks = %t, %v; want error", got, err)
		}
	})
}
