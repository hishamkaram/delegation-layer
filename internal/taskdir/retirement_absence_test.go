package taskdir

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestTaskDisappearanceAdmitsOnlyAbsenceCauses(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"plain absence", fs.ErrNotExist, true},
		{"evidence fault over absence", fmt.Errorf("%w: entry is not a private directory: %w", task.ErrEvidenceFault, fs.ErrNotExist), true},
		{"bare evidence fault", fmt.Errorf("%w: digest mismatch", task.ErrEvidenceFault), false},
		{"evidence fault joined to a concrete fault", errors.Join(fmt.Errorf("%w: digest mismatch", task.ErrEvidenceFault), fs.ErrNotExist), false},
		{"evidence fault over absence and I/O", fmt.Errorf("%w: read: %w", task.ErrEvidenceFault, errors.Join(fs.ErrNotExist, errors.New("injected I/O fault"))), false},
		{"identity mismatch", errors.Join(task.ErrIdentityMismatch, fs.ErrNotExist), false},
		{"cancellation", fmt.Errorf("%w: %w", task.ErrEvidenceFault, errors.Join(fs.ErrNotExist, context.Canceled)), false},
		{"concrete fault", errors.New("injected I/O fault"), false},
	} {
		if got := taskDisappearance(test.err); got != test.want {
			t.Errorf("%s: taskDisappearance = %t, want %t", test.name, got, test.want)
		}
	}
}

// retiredReaderTask retires a published task through the production store.
func retiredReaderTask(t *testing.T, s *Store) string {
	t.Helper()
	td := preparedTask(t, s)
	publishedRetirementTask(t, td)
	must(t, td.Close())
	result, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{})
	must(t, err)
	if !result.Retired {
		t.Fatalf("fixture task was not retired: %+v", result)
	}
	return td.TaskID
}

// vanishedTask removes a task directory without any retirement record.
func vanishedTask(t *testing.T, s *Store) string {
	t.Helper()
	td := preparedTask(t, s)
	must(t, td.Close())
	must(t, os.Rename(td.Dir, filepath.Join(t.TempDir(), "moved")))
	return td.TaskID
}

func TestRetiredTaskEnumeratedBeforeRetirementLeavesScans(t *testing.T) {
	s := retentionStore(t)
	retained := preparedTask(t, s)
	retired := retiredReaderTask(t, s)
	vanished := vanishedTask(t, s)
	parent := filepath.Join(s.Root, "tasks")
	// The candidate check is the step after enumeration; a retired entry that
	// was listed before it moved fails there exactly like this.
	retiredErr := s.requirePrivateDirectoryCandidate(parent, retired, "task")
	if !errors.Is(retiredErr, task.ErrEvidenceFault) || !s.retiredScanCandidate(t.Context(), parent, retired, retiredErr) {
		t.Fatalf("retired candidate = %v, want a skipped retirement", retiredErr)
	}
	vanishedErr := s.requirePrivateDirectoryCandidate(parent, vanished, "task")
	if vanishedErr == nil || s.retiredScanCandidate(t.Context(), parent, vanished, vanishedErr) {
		t.Fatalf("unrecorded vanished candidate = %v, want a kept fault", vanishedErr)
	}
	ids, err := s.TaskIDs(t.Context())
	must(t, err)
	if !slices.Equal(ids, []string{retained.TaskID}) {
		t.Fatalf("TaskIDs = %v, want only %s", ids, retained.TaskID)
	}
}

func TestReadOnlyTaskReadersReportRetiredTaskAsPruned(t *testing.T) {
	s := retentionStore(t)
	retired := retiredReaderTask(t, s)
	vanished := vanishedTask(t, s)
	never := newTaskID(t)
	reader, err := OpenReadOnlyStoreContext(t.Context(), s.Root, s.predicates)
	must(t, err)
	t.Cleanup(func() { must(t, reader.Close()) })
	ctx := t.Context()
	reads := map[string]func(string) error{
		"evidence": func(id string) error { _, readErr := reader.ReadTaskEvidence(ctx, id); return readErr },
		"index":    func(id string) error { _, readErr := reader.ReadTaskIndexMetadata(ctx, id); return readErr },
		"logs":     func(id string) error { _, readErr := reader.ReadTaskLogDescriptors(ctx, id); return readErr },
		"records":  func(id string) error { _, readErr := reader.ReadTaskReadRecords(ctx, id); return readErr },
		"payload": func(id string) error {
			_, readErr := reader.OpenTaskPayload(ctx, id, task.PayloadDescriptor{Basename: "result.txt", Length: 1, SHA256: task.ComputeSHA256([]byte("x"))})
			return readErr
		},
	}
	for name, read := range reads {
		if readErr := read(retired); !errors.Is(readErr, task.ErrTaskPruned) {
			t.Errorf("%s of retired task = %v, want %v", name, readErr, task.ErrTaskPruned)
		}
		if readErr := read(vanished); errors.Is(readErr, task.ErrTaskPruned) {
			t.Errorf("%s of unrecorded vanished task = %v, want its original failure", name, readErr)
		}
	}
	evidence, err := reader.ReadTaskEvidence(ctx, never)
	if err != nil || evidence.Exists {
		t.Fatalf("never-created task evidence = %+v, %v; want absent without error", evidence, err)
	}
}

func TestOriginAndRootContextInventoriesSkipRetiredTask(t *testing.T) {
	s := retentionStore(t)
	retired := retiredReaderTask(t, s)
	vanished := vanishedTask(t, s)
	entry, err := s.originTaskEntryContext(t.Context(), "gateway", retired)
	if err != nil || entry != nil {
		t.Fatalf("origin entry of retired task = %+v, %v; want skipped", entry, err)
	}
	if _, err = s.originTaskEntryContext(t.Context(), "gateway", vanished); err == nil {
		t.Fatal("origin entry of unrecorded vanished task was accepted")
	}
	// Only the retirement record turns the root-context reader's failure for a
	// vanished entry into a retired entry.
	_, readErr := s.rootContextHistoryEntry(t.Context(), "tasks", retired, "")
	if readErr == nil || !errors.Is(s.ClassifyTaskAbsence(t.Context(), retired, readErr), task.ErrTaskPruned) {
		t.Fatalf("root-context entry of retired task = %v, want a pruned classification", readErr)
	}
	_, readErr = s.rootContextHistoryEntry(t.Context(), "tasks", vanished, "")
	if readErr == nil || errors.Is(s.ClassifyTaskAbsence(t.Context(), vanished, readErr), task.ErrTaskPruned) {
		t.Fatalf("root-context entry of unrecorded vanished task = %v, want a kept fault", readErr)
	}
}

func TestDropRetiredTaskFailureKeepsEveryOtherFailure(t *testing.T) {
	s := retentionStore(t)
	retired := retiredReaderTask(t, s)
	vanished := vanishedTask(t, s)
	present := preparedTask(t, s)
	absent := fmt.Errorf("read task: %w", fs.ErrNotExist)
	vanishedMidRead := fmt.Errorf("%w: dependency: %w", task.ErrEvidenceFault, fs.ErrNotExist)
	for name, disappearance := range map[string]error{"absent": absent, "vanished mid-read": vanishedMidRead} {
		if err := s.DropRetiredTaskFailure(t.Context(), retired, disappearance); err != nil {
			t.Fatalf("retired task %s = %v, want dropped", name, err)
		}
	}
	for name, id := range map[string]string{"vanished": vanished, "present": present.TaskID} {
		if err := s.DropRetiredTaskFailure(t.Context(), id, absent); !errors.Is(err, absent) {
			t.Fatalf("%s task disappearance = %v, want kept", name, err)
		}
	}
	// Retirement proves closure, not that independent I/O succeeded.
	fault := fmt.Errorf("%w: injected", task.ErrEvidenceFault)
	closeFault := errors.New("injected close failure")
	for name, independent := range map[string]error{
		"concrete fault":         fault,
		"joined close fault":     errors.Join(absent, closeFault),
		"joined interruption":    errors.Join(absent, context.Canceled),
		"interruption":           context.Canceled,
		"fault beside vanishing": errors.Join(vanishedMidRead, fault),
	} {
		if err := s.DropRetiredTaskFailure(t.Context(), retired, independent); err == nil || !errors.Is(err, independent) {
			t.Fatalf("retired task %s = %v, want kept", name, err)
		}
	}
	writeTestFile(t, s.retirementRecordPath(retired), []byte("{"))
	_, recordErr := s.TaskRetiredContext(t.Context(), retired)
	if recordErr == nil {
		t.Fatal("corrupt retirement record read succeeded")
	}
	if err := s.DropRetiredTaskFailure(t.Context(), retired, absent); !errors.Is(err, absent) || !strings.Contains(err.Error(), recordErr.Error()) {
		t.Fatalf("unreadable record = %v, want the disappearance joined to the record fault %v", err, recordErr)
	}
}
