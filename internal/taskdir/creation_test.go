package taskdir

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retentionpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retirementfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/scenario"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func ownContextTask(t *testing.T, fixture *storefixture.Owner[*Store], td *TaskDir) {
	t.Helper()
	if td == nil {
		return
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			fixture.Retain()
			t.Error(closeErr)
		}
	})
}

func contextPreparedTask(t *testing.T, fixture *storefixture.Owner[*Store]) (*TaskDir, *taskspec.TaskRecord, *taskmeta.MetaRecord) {
	t.Helper()
	req, meta, brief := taskfixture.Input(t, fixture.Primary().RootID)
	td, err := fixture.Primary().CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	ownContextTask(t, fixture, td)
	testassert.Must(t, err)
	return td, req, meta
}

func TestTaskContextPortsRefuseCanceledMutation(t *testing.T) {
	fixture := storefixture.NewOwner(t, InitStore)
	td, req, meta := contextPreparedTask(t, fixture)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	permit, err := td.PrepareSubmissionContext(ctx, meta.SupervisorConfig)
	if permit != nil {
		t.Cleanup(func() { testassert.Must(t, permit.Release()) })
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled submission: %v", err)
	}
	if _, err = td.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled submission persisted: %v", err)
	}
	const conversation = "context-conversation"
	if err = td.ClaimSessionContext(ctx, req.Provider, conversation); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled claim: %v", err)
	}
	if _, err = os.Lstat(td.sessionDirectory(req.Provider, conversation)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled claim initialized its journal: %v", err)
	}
	testassert.Must(t, td.ClaimSessionContext(t.Context(), req.Provider, conversation))
	if err = td.ReleaseSessionContext(ctx, req.Provider, conversation, strings.Repeat("a", 64)); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled release: %v", err)
	}
	outcome, cleanupErr, collectErr := td.CollectContext(ctx, meta.Predicate)
	if outcome != nil || cleanupErr != nil || !errors.Is(collectErr, context.Canceled) {
		t.Fatalf("canceled collection: cleanup=%v error=%v", cleanupErr, collectErr)
	}
	outcome, cleanupErr, collectErr = td.CollectContext(t.Context(), meta.Predicate)
	if outcome != nil || cleanupErr != nil || !errors.Is(collectErr, task.ErrNoSeal) {
		t.Fatalf("cold collection policy changed: cleanup=%v error=%v", cleanupErr, collectErr)
	}
}

type taskRecordCancellation struct {
	faultfixture.BaseFaultInjector
	cancel context.CancelFunc
}

func (f *taskRecordCancellation) OnBeforeStageCreate(_, destination string) error {
	if filepath.Base(destination) == "task.json" {
		f.cancel()
	}
	return nil
}

func TestCreateTaskContextCancellationKeepsRecoverableFragments(t *testing.T) {
	fixture := storefixture.NewOwner(t, InitStore)
	req, meta, brief := taskfixture.Input(t, fixture.Primary().RootID)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fixture.Primary().SetFaultInjector(&taskRecordCancellation{cancel: cancel})
	td, err := fixture.Primary().CreateTaskContext(ctx, req.TaskID, req, brief, meta)
	ownContextTask(t, fixture, td)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation before task record was ignored: %v", err)
	}
	path := filepath.Join(fixture.Primary().Root, "tasks", req.TaskID)
	bytes, err := os.ReadFile(filepath.Join(path, "brief.md"))
	testassert.Must(t, err)
	if string(bytes) != string(brief) {
		t.Fatal("accepted brief fragment changed")
	}
	if _, err = os.Lstat(filepath.Join(path, "task.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled record published: %v", err)
	}
	fixture.Primary().SetFaultInjector(nil)
	recovered, err := fixture.Primary().CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	ownContextTask(t, fixture, recovered)
	testassert.Must(t, err)
	actual, _, err := recovered.PreparedRecords()
	testassert.Must(t, err)
	if actual.TaskID != req.TaskID || actual.BriefSHA256 != req.BriefSHA256 {
		t.Fatal("retry replaced accepted request")
	}
}

type initializationCreateResult struct {
	taskDir *TaskDir
	err     error
}

type initializationLockBarrier struct {
	faultfixture.BaseFaultInjector

	target string
	err    error

	entered     chan struct{}
	release     chan struct{}
	enteredOnce sync.Once
	releaseOnce sync.Once
}

func newInitializationLockBarrier(target string) *initializationLockBarrier {
	return &initializationLockBarrier{
		target:  target,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
}

func (b *initializationLockBarrier) OnLockFileBarrier(path string) error {
	if filepath.Base(path) != b.target {
		return nil
	}
	b.enteredOnce.Do(func() { close(b.entered) })
	<-b.release
	return b.err
}

func (b *initializationLockBarrier) OnLockParentDirBarrier(string) error {
	return nil
}

func (b *initializationLockBarrier) OnFlock(string, int) error {
	return nil
}

func (b *initializationLockBarrier) unblock() {
	b.releaseOnce.Do(func() { close(b.release) })
}

type preparedRecordSnapshot struct {
	brief []byte
	task  []byte
	meta  []byte
}

func startInitializationCreate(store *Store, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief []byte) <-chan initializationCreateResult {
	done := make(chan initializationCreateResult, 1)
	go func() {
		td, err := store.CreateTask(req.TaskID, req, brief, meta)
		done <- initializationCreateResult{taskDir: td, err: err}
	}()
	return done
}

func cloneInitializationInput(req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief []byte) (*taskspec.TaskRecord, *taskmeta.MetaRecord, []byte) {
	reqCopy := *req
	metaCopy := *meta
	return &reqCopy, &metaCopy, append([]byte(nil), brief...)
}

func awaitInitializationBarrier(t *testing.T, barrier *initializationLockBarrier) {
	t.Helper()
	select {
	case <-barrier.entered:
	case <-time.After(scenario.InitializationTimeout):
		barrier.unblock()
		t.Fatal("creator did not reach the requested lock-file initialization barrier")
	}
}

func receiveInitializationCreate(done <-chan initializationCreateResult) (initializationCreateResult, bool) {
	select {
	case result := <-done:
		return result, true
	case <-time.After(scenario.InitializationTimeout):
		return initializationCreateResult{}, false
	}
}

func snapshotPreparedRecords(t *testing.T, td *TaskDir) preparedRecordSnapshot {
	t.Helper()
	if td == nil {
		t.Fatal("successful task creation returned a nil task directory")
	}
	if _, _, err := td.PreparedRecords(); err != nil {
		t.Fatalf("validating prepared records: %v", err)
	}
	brief, err := td.store.readBytes(filepath.Join(td.Dir, "brief.md"), task.MaxBriefSize)
	if err != nil {
		t.Fatalf("reading prepared brief: %v", err)
	}
	taskBytes, err := td.store.readBytes(filepath.Join(td.Dir, "task.json"), controlrecord.MaxControlRecordSize)
	if err != nil {
		t.Fatalf("reading prepared task record: %v", err)
	}
	meta, err := td.store.readBytes(filepath.Join(td.Dir, "meta.json"), controlrecord.MaxControlRecordSize)
	if err != nil {
		t.Fatalf("reading prepared metadata: %v", err)
	}
	return preparedRecordSnapshot{
		brief: append([]byte(nil), brief...),
		task:  append([]byte(nil), taskBytes...),
		meta:  append([]byte(nil), meta...),
	}
}

func equalPreparedRecordSnapshots(left, right preparedRecordSnapshot) bool {
	return bytes.Equal(left.brief, right.brief) &&
		bytes.Equal(left.task, right.task) &&
		bytes.Equal(left.meta, right.meta)
}

func validateInitializationCreateResult(t *testing.T, label string, result initializationCreateResult, reference *preparedRecordSnapshot) (*preparedRecordSnapshot, bool) {
	t.Helper()
	if result.err != nil {
		if result.taskDir != nil {
			t.Fatalf("%s returned an error and a task directory: %v", label, result.err)
		}
		if errors.Is(result.err, os.ErrNotExist) {
			t.Fatalf("%s exposed an initialization ENOENT: %v", label, result.err)
		}
		if !errors.Is(result.err, task.ErrLockBusy) {
			t.Fatalf("%s returned an unexpected error: %v", label, result.err)
		}
		return reference, false
	}
	snapshot := snapshotPreparedRecords(t, result.taskDir)
	if reference != nil && !equalPreparedRecordSnapshots(*reference, snapshot) {
		t.Fatalf("%s wrote prepared records different from the concurrent creator", label)
	}
	return &snapshot, true
}

func openInitializationStores(t *testing.T, root string) (*Store, *Store) {
	t.Helper()
	first, err := OpenStore(root)
	if err != nil {
		t.Fatalf("opening first concurrent store: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := first.Close(); closeErr != nil {
			t.Errorf("closing first concurrent store: %v", closeErr)
		}
	})
	second, err := OpenStore(root)
	if err != nil {
		t.Fatalf("opening second concurrent store: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := second.Close(); closeErr != nil {
			t.Errorf("closing second concurrent store: %v", closeErr)
		}
	})
	return first, second
}

func runConcurrentCreateDuringLockInitialization(t *testing.T, target string) {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	first, second := openInitializationStores(t, store.Root)

	req, meta, brief := taskfixture.Input(t, store.RootID)
	barrier := newInitializationLockBarrier(target)
	first.SetFaultInjector(barrier)
	var firstDone, secondDone <-chan initializationCreateResult
	var firstResult, secondResult initializationCreateResult
	var firstReceived, secondReceived bool
	defer func() {
		barrier.unblock()
		if firstDone != nil && !firstReceived {
			firstResult = <-firstDone
			firstReceived = true
		}
		if secondDone != nil && !secondReceived {
			secondResult = <-secondDone
			secondReceived = true
		}
		closeInitializationTask(t, "first", firstResult)
		closeInitializationTask(t, "second", secondResult)
	}()

	firstReq, firstMeta, firstBrief := cloneInitializationInput(req, meta, brief)
	firstDone = startInitializationCreate(first, firstReq, firstMeta, firstBrief)
	awaitInitializationBarrier(t, barrier)

	secondReq, secondMeta, secondBrief := cloneInitializationInput(req, meta, brief)
	secondDone = startInitializationCreate(second, secondReq, secondMeta, secondBrief)
	secondResult, secondReceived = receiveInitializationCreate(secondDone)
	barrier.unblock()
	firstResult, firstReceived = receiveInitializationCreate(firstDone)
	if !secondReceived || !firstReceived {
		t.Fatalf("concurrent creators did not both finish (second=%t, first=%t)", secondReceived, firstReceived)
	}

	var reference *preparedRecordSnapshot
	var successes int
	if snapshot, ok := validateInitializationCreateResult(t, "second", secondResult, reference); ok {
		reference = snapshot
		successes++
	}
	if snapshot, ok := validateInitializationCreateResult(t, "first", firstResult, reference); ok {
		reference = snapshot
		successes++
	}
	if successes == 0 {
		t.Fatal("concurrent creators both failed with lock-busy")
	}

	opened, err := store.OpenTask(req.TaskID)
	if err != nil {
		t.Fatalf("opening the prepared task after concurrent creation: %v", err)
	}
	defer func() {
		if err := opened.Close(); err != nil {
			t.Errorf("closing the prepared task: %v", err)
		}
	}()
	finalSnapshot := snapshotPreparedRecords(t, opened)
	if reference == nil || !equalPreparedRecordSnapshots(*reference, finalSnapshot) {
		t.Fatal("final prepared records do not match the successful concurrent creator")
	}
}

func closeInitializationTask(t *testing.T, label string, result initializationCreateResult) {
	t.Helper()
	if result.taskDir == nil {
		return
	}
	if err := result.taskDir.Close(); err != nil {
		t.Errorf("closing %s created task: %v", label, err)
	}
}

func TestConcurrentCreateTaskDuringAdmissionLockInitialization(t *testing.T) {
	runConcurrentCreateDuringLockInitialization(t, ".admission.lock")
}

func TestConcurrentCreateTaskDuringRunLockInitialization(t *testing.T) {
	runConcurrentCreateDuringLockInitialization(t, ".run.lock")
}

var _ filelease.LockFaultInjector = (*initializationLockBarrier)(nil)

func TestCreateTaskPreservesInitializationErrorContext(t *testing.T) {
	for _, testCase := range []struct {
		cause  error
		reason string
	}{
		{cause: os.ErrNotExist, reason: "evidence_missing"},
		{cause: task.ErrLockBusy, reason: "evidence_unreadable"},
	} {
		injected := testCase.cause
		t.Run(injected.Error(), func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			req, meta, brief := taskfixture.Input(t, store.RootID)
			barrier := newInitializationLockBarrier(".admission.lock")
			barrier.err = injected
			barrier.unblock()
			store.SetFaultInjector(barrier)
			td, err := store.CreateTask(req.TaskID, req, brief, meta)
			if td != nil {
				closeInitializationTask(t, "unexpected", initializationCreateResult{taskDir: td})
				t.Fatal("failed initialization returned a task handle")
			}
			if !errors.Is(err, injected) {
				t.Fatalf("error identity lost: %v", err)
			}
			if errors.Is(injected, os.ErrNotExist) {
				if !strings.Contains(err.Error(), "opening task locks") {
					t.Fatalf("missing initialization stage: %v", err)
				}
			}
			var fact *controlfact.ControlFactError
			if !errors.As(err, &fact) || fact.ResourceKind != "task" || fact.ResourceID != req.TaskID || fact.FactKind != "evidence_record" || fact.Name != ".admission.lock" || fact.ReasonCode != testCase.reason || fact.NextAction != "inspect_evidence" {
				t.Fatalf("initialization failure lost its named lock fact: %v", err)
			}
		})
	}
}

// Creation applies the same fence under the ID's namespace lease.
func TestCreationProvesTheRetirementRecordItRefusesOn(t *testing.T) {
	s := retentionStore(t)
	req, meta, brief := taskfixture.Input(t, s.RootID)
	meta.SupervisorConfig.ClientExecutable = "/fake/pueue"
	meta.SupervisorConfig.ClientSHA256 = taskdigest.ComputeSHA256([]byte("client"))
	meta.SupervisorConfig.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("resolved"))
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	neverStartedRetirementTask(t, td)
	testassert.Must(t, td.Close())
	_, err = s.RetireTaskContext(t.Context(), req.TaskID, futureCutoff(), &retirementfixture.Guard{})
	testassert.Must(t, err)

	s.SetFaultInjector(prooffixture.FailRecords(retentionpath.Records(s.Root)))
	recreated, err := s.CreateTask(req.TaskID, req, brief, meta)
	s.SetFaultInjector(nil)
	if recreated != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskretirement.ErrTaskPruned) {
		t.Fatalf("recreation over an unproven retirement record = %v, %v; want uncertain durability only", recreated, err)
	}
	testfiles.RequireAbsent(t, filepath.Join(s.Root, "tasks", req.TaskID))
	if recreated, err = s.CreateTask(req.TaskID, req, brief, meta); recreated != nil || !errors.Is(err, taskretirement.ErrTaskPruned) {
		t.Fatalf("recreation after the proof succeeds = %v, %v; want %v", recreated, err, taskretirement.ErrTaskPruned)
	}
}

// A creation that finds every prepared record already linked publishes
// nothing, so it proves the records before it reports the task as created.
func TestRepeatedCreationProvesThePreparedSetItFinds(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	req, meta, brief := taskfixture.Input(t, s.RootID)
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	directory := td.Dir
	testassert.Must(t, td.Close())

	// Entering the task directory barriers it once before any record is read.
	s.SetFaultInjector(prooffixture.FailAfter(directory, 1))
	repeated, err := s.CreateTask(req.TaskID, req, brief, meta)
	s.SetFaultInjector(nil)
	if repeated != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("repeated creation over an unproven prepared set = %v, %v; want %v and no task", repeated, err, prooferr.ErrUncertainDurability)
	}
	repeated, err = s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	testassert.Must(t, repeated.Close())
}

func TestRepeatedCreationProvesTheConflictItRefusesOn(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	req, meta, brief := taskfixture.Input(t, s.RootID)
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	dir := td.Dir
	testassert.Must(t, td.Close())
	other := []byte("different brief")
	req.BriefSHA256 = taskdigest.ComputeSHA256(other)
	req.BriefLength = int64(len(other))
	// The entry barrier precedes the reads and cannot prove a later winner.
	s.SetFaultInjector(prooffixture.FailAfter(dir, 1))
	repeated, err := s.CreateTask(req.TaskID, req, other, meta)
	s.SetFaultInjector(nil)
	if repeated != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("unproven brief conflict returned %v, %v", repeated, err)
	}
	if repeated, err = s.CreateTask(req.TaskID, req, other, meta); repeated != nil || !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("proven brief conflict returned %v, %v", repeated, err)
	}
}
