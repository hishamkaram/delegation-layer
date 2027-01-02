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

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/indexrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/cancelpoint"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retentionpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retirementfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

// retiredReaderTask retires a published task through the production store.
func retiredReaderTask(t *testing.T, s *Store) string {
	t.Helper()
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)
	testassert.Must(t, td.Close())
	result, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	testassert.Must(t, err)
	if !result.Retired {
		t.Fatalf("fixture task was not retired: %+v", result)
	}
	return td.TaskID
}

// vanishedTask removes a task directory without any retirement record.
func vanishedTask(t *testing.T, s *Store) string {
	t.Helper()
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	testassert.Must(t, td.Close())
	testassert.Must(t, os.Rename(td.Dir, filepath.Join(t.TempDir(), "moved")))
	return td.TaskID
}

func TestRetiredTaskEnumeratedBeforeRetirementLeavesScans(t *testing.T) {
	s := retentionStore(t)
	retained := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	retired := retiredReaderTask(t, s)
	vanished := vanishedTask(t, s)
	tasks, err := s.openIdentityFolder("tasks")
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, tasks.Close()) })
	// The candidate check is the step after enumeration; a retired entry that
	// was listed before it moved fails there exactly like this.
	_, retiredErr := s.checkPrivateDirectoryEntry(tasks, tasksDirectory, retired)
	if !errors.Is(retiredErr, task.ErrEvidenceFault) || !prooferr.DecisionIs(s.classifyScanCandidate(t.Context(), "tasks", retired, retiredErr), taskretirement.ErrTaskPruned) {
		t.Fatalf("retired candidate = %v, want a skipped retirement", retiredErr)
	}
	_, vanishedErr := s.checkPrivateDirectoryEntry(tasks, tasksDirectory, vanished)
	classified := s.classifyScanCandidate(t.Context(), "tasks", vanished, vanishedErr)
	if vanishedErr == nil || !errors.Is(classified, vanishedErr) || prooferr.DecisionIs(classified, taskretirement.ErrTaskPruned) {
		t.Fatalf("unrecorded vanished candidate = %v, want a kept fault", vanishedErr)
	}
	ids, err := s.TaskIDs(t.Context())
	testassert.Must(t, err)
	if !slices.Equal(ids, []string{retained.TaskID}) {
		t.Fatalf("TaskIDs = %v, want only %s", ids, retained.TaskID)
	}
}

func TestReadOnlyTaskReadersReportRetiredTaskAsPruned(t *testing.T) {
	s := retentionStore(t)
	retired := retiredReaderTask(t, s)
	vanished := vanishedTask(t, s)
	never := taskfixture.ID(t)
	reader, err := OpenReadOnlyStoreContext(t.Context(), s.Root, s.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	ctx := t.Context()
	reads := map[string]func(string) error{
		"evidence": func(id string) error { _, readErr := reader.ReadTaskEvidence(ctx, id); return readErr },
		"index":    func(id string) error { _, readErr := reader.ReadTaskIndexMetadata(ctx, id); return readErr },
		"logs":     func(id string) error { _, readErr := reader.ReadTaskLogDescriptors(ctx, id); return readErr },
		"records":  func(id string) error { _, readErr := reader.ReadTaskReadRecords(ctx, id); return readErr },
		"payload": func(id string) error {
			_, readErr := reader.OpenTaskPayload(ctx, id, taskpayload.PayloadDescriptor{Basename: "result.txt", Length: 1, SHA256: taskdigest.ComputeSHA256([]byte("x"))})
			return readErr
		},
	}
	for name, read := range reads {
		if readErr := read(retired); !errors.Is(readErr, taskretirement.ErrTaskPruned) {
			t.Errorf("%s of retired task = %v, want %v", name, readErr, taskretirement.ErrTaskPruned)
		}
		if readErr := read(vanished); errors.Is(readErr, taskretirement.ErrTaskPruned) {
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
	if readErr == nil || !errors.Is(s.ClassifyTaskAbsence(t.Context(), retired, readErr), taskretirement.ErrTaskPruned) {
		t.Fatalf("root-context entry of retired task = %v, want a pruned classification", readErr)
	}
	_, readErr = s.rootContextHistoryEntry(t.Context(), "tasks", vanished, "")
	if readErr == nil || errors.Is(s.ClassifyTaskAbsence(t.Context(), vanished, readErr), taskretirement.ErrTaskPruned) {
		t.Fatalf("root-context entry of unrecorded vanished task = %v, want a kept fault", readErr)
	}
}

func TestDropRetiredTaskFailureKeepsEveryOtherFailure(t *testing.T) {
	s := retentionStore(t)
	retired := retiredReaderTask(t, s)
	vanished := vanishedTask(t, s)
	present := taskfixture.Prepared(t, s.RootID, s.CreateTask)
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
	testfiles.Write(t, retentionpath.Record(s.Root, retired), []byte("{"))
	_, recordErr := s.TaskRetiredContext(t.Context(), retired)
	if recordErr == nil {
		t.Fatal("corrupt retirement record read succeeded")
	}
	if err := s.DropRetiredTaskFailure(t.Context(), retired, absent); !errors.Is(err, absent) || !strings.Contains(err.Error(), recordErr.Error()) {
		t.Fatalf("unreadable record = %v, want the disappearance joined to the record fault %v", err, recordErr)
	}
}

// Reuse an interruption checkpoint to inject a storage fault during a
// specific lookup without canceling the reader.
type lookupFaultContext struct {
	context.Context
	checkpoint *cancelpoint.Cancellation
	inject     func()
}

func (fault *lookupFaultContext) Err() error {
	if !fault.checkpoint.Fired() && errors.Is(fault.checkpoint.Err(), context.Canceled) {
		fault.inject()
	}
	return fault.Context.Err()
}

func unreadableRetirementAt(t *testing.T, store *Store, td *TaskDir, checkpoint *cancelpoint.Cancellation) *lookupFaultContext {
	t.Helper()
	return &lookupFaultContext{
		Context:    t.Context(),
		checkpoint: checkpoint,
		inject: func() {
			_, err := store.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
			testassert.Must(t, err)
			testfiles.Write(t, retentionpath.Record(store.Root, td.TaskID), []byte(`{"schema_version":1,"schema_version":1}`))
			if classified := store.ClassifyTaskAbsence(t.Context(), td.TaskID, os.ErrNotExist); !errors.Is(classified, controlrecord.ErrDuplicateKey) {
				t.Fatalf("retirement fault not established: %v", classified)
			}
		},
	}
}

func TestIndexScanKeepsRetirementReadFault(t *testing.T) {
	store := retentionStore(t)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	publishedRetirementTask(t, td)
	scan, err := storefixture.ReadOnly(t, store.Root, OpenReadOnlyStoreContext).OpenIndexScan(t.Context(), indexrecord.IndexLocal)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, scan.Close()) })
	ctx := unreadableRetirementAt(t, store, td, cancelpoint.At(t.Context(), cancelpoint.Site{After: ".(*ReadOnlyStore).checkReadContext", Caller: ".(*IndexScan).Next"}))
	candidates, _, err := scan.Next(ctx, 1)
	testassert.Must(t, err)
	if !ctx.checkpoint.Fired() || len(candidates) != 1 || candidates[0].ID != td.TaskID {
		t.Fatalf("missing candidate after enumeration: %+v", candidates)
	}
	fault := candidates[0].Err
	if !errors.Is(fault, os.ErrNotExist) || !errors.Is(fault, controlrecord.ErrDuplicateKey) || errors.Is(fault, taskretirement.ErrTaskPruned) {
		t.Fatalf("retired candidate = %v, want both the missing task and the unreadable retirement record", fault)
	}
}
