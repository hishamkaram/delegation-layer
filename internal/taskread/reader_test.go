package taskread_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	taskcollectattempt "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectattempt"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func nativeReader(t *testing.T) (*taskdir.Store, taskread.Reader, string) {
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
	if operationErr := store.EnableConnectorContext(t.Context(), true); operationErr != nil {
		t.Fatal(operationErr)
	}
	root, err := store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store, taskread.Reader{Store: reader, Registry: predicate.Default(), Environment: []string{"XDG_CACHE_HOME=" + t.TempDir(), "HOME=" + t.TempDir()}}, root
}

type readDeadlineQueue struct {
	parent        context.Context
	exhaustTotal  bool
	lateSuccess   bool
	called        bool
	queueDeadline time.Time
}

func (q *readDeadlineQueue) ObserveQueue(ctx context.Context, _ taskfacts.TaskReadRecords, _ *supervisorreceipt.SupervisorReceipt) (queueobservation.Observation, error) {
	q.called = true
	q.queueDeadline, _ = ctx.Deadline()
	if q.exhaustTotal {
		<-q.parent.Done()
	} else {
		<-ctx.Done()
	}
	if q.lateSuccess {
		return queueobservation.Observation{Matched: true, State: queueprotocol.StateRunning}, nil
	}
	return queueobservation.Observation{}, ctx.Err()
}

func TestTaskReadStatusDeadlineRetainsFactsOnlyInsideTotalGuardBudget(t *testing.T) {
	for _, test := range []struct {
		name                      string
		exhaustTotal, lateSuccess bool
	}{{name: "queue_phase"}, {name: "late_queue_success", lateSuccess: true}, {name: "total_budget", exhaustTotal: true}} {
		t.Run(test.name, func(t *testing.T) { checkTaskReadStatusDeadline(t, test.exhaustTotal, test.lateSuccess) })
	}
}

func checkTaskReadStatusDeadline(t *testing.T, exhaustTotal, lateSuccess bool) {
	t.Helper()
	store, reader, root := nativeReader(t)
	td, request := testsupport.NewAppTaskInStore(t, store, strings.Repeat("a", 32), false, nil)
	outcome := acceptedReadDeadlineTask(t, td)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	queue := &readDeadlineQueue{parent: ctx, exhaustTotal: exhaustTotal, lateSuccess: lateSuccess}
	reader.Queue = queue
	value, observed, err := reader.Read(ctx, taskread.Request{Operation: taskread.Status, ExpectedRoot: root, TaskID: request.TaskID})
	if !queue.called || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("test did not reach actual queue deadline: called=%t error=%v", queue.called, err)
	}
	if exhaustTotal {
		if observed != nil || value.Version != 0 {
			t.Fatalf("expired final guard released facts: %+v %+v", value, observed)
		}
		return
	}
	deadline, _ := ctx.Deadline()
	reserve := deadline.Sub(queue.queueDeadline)
	if reserve <= 0 || reserve > time.Second || ctx.Err() != nil {
		t.Fatalf("queue did not reserve a bounded live guard phase: reserve=%s parent=%v", reserve, ctx.Err())
	}
	if observed == nil || observed.Outcome == nil || observed.Outcome.EvidenceSHA256 != outcome.EvidenceSHA256 || observed.Publication != "committed" || observed.Queue != nil {
		t.Fatalf("validated accepted facts were lost or became current queue facts: %+v", observed)
	}
}

func acceptedReadDeadlineTask(t *testing.T, td *taskdir.TaskDir) *taskoutcome.OutcomeRecord {
	t.Helper()
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	submission, err := td.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(submission.Consume(), submission.Release()); err != nil {
		t.Fatal(err)
	}
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	for _, operation := range []func() error{permit.Consume, func() error { return td.RecordStarted(0) }, func() error { return td.WriteRawFiles("accepted answer\n", "") }} {
		if err = operation(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	outcome, err := taskcollectattempt.CollectAttemptContext(t.Context(), td, predicateref.FixturePredicateRef())
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

func TestTaskReadLocalTaskHasNoForgedOriginAndExactResultBytes(t *testing.T) {
	store, reader, root := nativeReader(t)
	td, request := testsupport.NewAppTaskInStore(t, store, strings.Repeat("a", 32), true, nil)
	outcome, err := taskcollectattempt.CollectAttemptContext(t.Context(), td, predicateref.FixturePredicateRef())
	if err != nil {
		t.Fatal(err)
	}
	shown, _, err := reader.Read(t.Context(), taskread.Request{Operation: taskread.Show, ExpectedRoot: root, TaskID: request.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	if shown.Task == nil || shown.Task.Request.Origin != nil || shown.Task.Request.TaskID != request.TaskID {
		t.Fatalf("local task attribution changed: %+v", shown)
	}
	var reconstructed []byte
	for offset := int64(0); ; {
		page, _, err := reader.Read(t.Context(), taskread.Request{Operation: taskread.Result, ExpectedRoot: root, TaskID: request.TaskID, Descriptor: &outcome.Payload, Offset: offset, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		if page.ResultRange == nil || page.ResultRange.Offset != offset {
			t.Fatalf("missing exact range: %+v", page)
		}
		reconstructed = append(reconstructed, page.ResultRange.Data...)
		offset = page.ResultRange.NextOffset
		if page.ResultRange.EOF {
			break
		}
	}
	if !bytes.Equal(reconstructed, []byte("answer\n")) || int64(len(reconstructed)) != outcome.Payload.Length || taskdigest.ComputeSHA256(reconstructed) != outcome.Payload.SHA256 {
		t.Fatalf("result ranges changed original bytes: %q %+v", reconstructed, outcome.Payload)
	}
}

func TestTaskHistoryCursorExcludesRemoteRowsAndDoesNotRepeat(t *testing.T) {
	store, reader, root := nativeReader(t)
	first := strings.Repeat("a", 32)
	second := strings.Repeat("b", 32)
	testsupport.NewAppTaskInStore(t, store, first, false, nil)
	testsupport.NewAppTaskInStore(t, store, second, false, nil)
	remote, err := store.OpenRemoteReferenceContext(t.Context(), strings.Repeat("c", 32), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.Close(); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	cursor := ""
	for {
		page, _, err := reader.Read(t.Context(), taskread.Request{Operation: taskread.List, ExpectedRoot: root, Cursor: cursor, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if page.History == nil || len(page.History.Entries) != 1 {
			t.Fatalf("unexpected local history page: %+v", page.History)
		}
		id := page.History.Entries[0].TaskID
		if (id != first && id != second) || seen[id] {
			t.Fatalf("remote or repeated task in local history: %s", id)
		}
		seen[id] = true
		if page.History.EOF {
			if page.History.NextCursor != "" || page.History.Complete == page.History.Progress.Incomplete {
				t.Fatalf("history completeness lost indexing state: %+v", page.History)
			}
			break
		}
		cursor = page.History.NextCursor
	}
	if len(seen) != 2 {
		t.Fatalf("local history omitted a known local task: %v", seen)
	}
}

func TestARefusedHistoryQueryBlamesTheCursorOnlyForItsOwnFault(t *testing.T) {
	_, reader, root := nativeReader(t)
	for want, request := range map[string]taskread.Request{
		"The cursor does not belong to this read.": {Cursor: "unknown"},
		"Check its filters and its cursor":         {Admission: "unknown filter"},
	} {
		request.Operation, request.ExpectedRoot, request.Limit = taskread.List, root, 1
		_, _, err := reader.Read(t.Context(), request)
		var failure *taskread.Error
		if !errors.As(err, &failure) || failure.Code != taskread.InvalidCursor || !strings.Contains(failure.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
}

// Damage of one task's records is the only fault that says the task exists.
func TestADamagedTaskSaysThatItsOwnRecordsAre(t *testing.T) {
	store, reader, root := nativeReader(t)
	id := strings.Repeat("a", 32)
	td, _ := testsupport.NewAppTaskInStore(t, store, id, false, nil)
	if err := os.WriteFile(filepath.Join(td.Dir, "meta.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := reader.Read(t.Context(), taskread.Request{Operation: taskread.Show, ExpectedRoot: root, TaskID: id})
	var failure *taskread.Error
	if !errors.As(err, &failure) || failure.Code != taskread.EvidenceInvalid || !strings.HasPrefix(failure.Error(), "The task exists, but its saved records") {
		t.Fatalf("%v", err)
	}
}

// A file that others can read is refused for its mode, which the reader can
// repair; its content is not called damaged.
func TestAnUnsafeTaskFileNamesItsModeAndNotItsContent(t *testing.T) {
	store, reader, root := nativeReader(t)
	id := strings.Repeat("a", 32)
	td, _ := testsupport.NewAppTaskInStore(t, store, id, true, nil)
	meta := filepath.Join(td.Dir, "meta.json")
	for _, test := range []struct {
		path, want string
		mode, kept os.FileMode
	}{
		{meta, "Delegate refuses the saved file meta.json: it must belong to you with mode 0600. Check its owner, then run chmod 0600 on it", 0o644, 0o600},
		// The reader of this record adds the evidence class to an error that has it.
		{filepath.Join(td.Dir, "provider.started.json"), "Delegate refuses the saved file provider.started.json", 0o644, 0o600},
		{td.Dir, "Delegate refuses the saved folder " + id + ": it must belong to you with mode 0700. Check its owner, then run chmod 0700 on it", 0o755, 0o700},
	} {
		if err := os.Chmod(test.path, test.mode); err != nil {
			t.Fatal(err)
		}
		requireInvalidEvidence(t, reader, root, id, test.want)
		if err := os.Chmod(test.path, test.kept); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := reader.Read(t.Context(), taskread.Request{Operation: taskread.Show, ExpectedRoot: root, TaskID: id}); err != nil {
		t.Fatalf("the named repair does not work: %v", err)
	}
}

// Each reader above the file adds a class of its own, and none of them hides
// what is wrong with the file.
func TestEveryUnsafeEntryOfAPublishedTaskIsNamed(t *testing.T) {
	store, reader, root := nativeReader(t)
	id := strings.Repeat("a", 32)
	td, _ := testsupport.NewAppTaskInStore(t, store, id, true, nil)
	if _, err := taskcollectattempt.CollectAttemptContext(t.Context(), td, predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	refused := 0
	for _, entry := range []string{"task.json", "meta.json", "brief.md", "provider.started.json", "provider.exit", "outcome.json", "result.txt", "raw/stdout", "raw/stderr", "raw"} {
		path := filepath.Join(td.Dir, entry)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(path, info.Mode().Perm()|0o044); err != nil {
			t.Fatal(err)
		}
		for _, operation := range []taskread.Operation{taskread.Show, taskread.Events, taskread.Logs} {
			_, _, err = reader.Read(t.Context(), taskread.Request{Operation: operation, ExpectedRoot: root, TaskID: id, Stream: "stdout", Limit: 64})
			var failure *taskread.Error
			if !errors.As(err, &failure) || failure.Code != taskread.EvidenceInvalid {
				// This view does not read the entry.
				continue
			}
			refused++
			if !strings.Contains(failure.Error(), " "+filepath.Base(entry)+": it must belong to you") {
				t.Errorf("%s of %s: %v", operation, entry, failure)
			}
		}
		if err = os.Chmod(path, info.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
	}
	if refused < 10 {
		t.Fatalf("only %d reads were refused", refused)
	}
}

// Only a read that found the task may say that it exists.
func TestDamageBeforeTheTaskWasFoundDoesNotSayThatItExists(t *testing.T) {
	store, reader, root := nativeReader(t)
	id := strings.Repeat("a", 32)
	retired := filepath.Join(store.Root, ".retention", "ids", id+".json")
	if err := errors.Join(os.MkdirAll(filepath.Dir(retired), 0o700), os.WriteFile(retired, []byte("{}"), 0o600)); err != nil {
		t.Fatal(err)
	}
	requireInvalidEvidence(t, reader, root, id, "Saved records that this command needs")
	tasks := filepath.Join(store.Root, "tasks")
	if err := errors.Join(os.Remove(retired), os.Mkdir(tasks, 0o700), os.Chmod(tasks, 0o755)); err != nil {
		t.Fatal(err)
	}
	requireInvalidEvidence(t, reader, root, id, "Delegate refuses the saved folder tasks")
}

func requireInvalidEvidence(t *testing.T, reader taskread.Reader, root, id, want string) {
	t.Helper()
	_, _, err := reader.Read(t.Context(), taskread.Request{Operation: taskread.Show, ExpectedRoot: root, TaskID: id})
	var failure *taskread.Error
	if !errors.As(err, &failure) || failure.Code != taskread.EvidenceInvalid || !strings.HasPrefix(failure.Error(), want) {
		t.Fatalf("%v, want %q", err, want)
	}
}

func TestTaskReadRejectsWrongRootAndUnknownTask(t *testing.T) {
	_, reader, root := nativeReader(t)
	for _, test := range []struct {
		root string
		code taskread.Code
	}{{strings.Repeat("f", 64), taskread.RootMismatch}, {root, taskread.TaskNotFound}} {
		_, _, err := reader.Read(t.Context(), taskread.Request{Operation: taskread.Show, ExpectedRoot: test.root, TaskID: strings.Repeat("a", 32)})
		var failure *taskread.Error
		if !errors.As(err, &failure) || failure.Code != test.code {
			t.Fatalf("wrong refusal: %v want %s", err, test.code)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := reader.Read(ctx, taskread.Request{Operation: taskread.Show, ExpectedRoot: root, TaskID: strings.Repeat("a", 32)})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("read ignored cancellation: %v", err)
	}
}
