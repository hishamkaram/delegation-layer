package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/leasefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestControlCanceledWaitDoesNotAbsorbUnlockOrInternalDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := storefixture.Open(t, InitStore)
		control, err := store.OpenSchedulerHostContext(t.Context(), true)
		testassert.Must(t, err)
		t.Cleanup(func() {
			store.SetFaultInjector(nil)
			// The blocking transaction retains its shared lease on failed
			// unlock. Release the exact test-owned handles before store close.
			testassert.Must(t, store.maintLock.Unlock())
			testassert.Must(t, control.Close())
		})
		testassert.Must(t, control.lock.LockEXNonblocking())
		never := func(*ControlTransaction) error {
			t.Fatal("unexpected transaction entry")
			return nil
		}
		internal := control.WithLock(t.Context(), never)
		if !errors.Is(internal, context.DeadlineExceeded) || !errors.Is(internal, task.ErrLockBusy) || filelease.InterruptedWait(t.Context(), internal) {
			t.Fatalf("internal timeout reported as caller interruption: %v", internal)
		}
		ctx, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		store.SetFaultInjector(&leasefixture.Unlock{Name: ".maintenance.lock", Failure: os.ErrPermission})
		err = control.WithLock(ctx, never)
		if !errors.Is(err, os.ErrPermission) || !errors.Is(err, task.ErrLockBusy) || !errors.Is(err, context.DeadlineExceeded) || filelease.InterruptedWait(ctx, err) {
			t.Fatalf("wait lost maintenance release fault: %v", err)
		}
	})
}

func TestControlUnlockFailureIsNotCleanCancellation(t *testing.T) {
	for _, name := range []string{".maintenance.lock", ".operation.lock"} {
		t.Run(name, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			control, err := store.OpenSchedulerHostContext(t.Context(), true)
			testassert.Must(t, err)
			t.Cleanup(func() {
				store.SetFaultInjector(nil)
				// Release the failed operation or maintenance lease we still own.
				testassert.Must(t, errors.Join(control.Close(), store.maintLock.Unlock()))
			})
			fault := &leasefixture.Unlock{Name: name, Failure: context.Canceled, CountCalls: true}
			store.SetFaultInjector(fault)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err = control.WithLock(ctx, func(*ControlTransaction) error {
				cancel()
				return nil
			})
			if fault.Calls() != 1 || !errors.Is(err, context.Canceled) || prooferr.ContextInterruptionOnly(err) {
				t.Fatalf("release fault misclassified: unlocks=%d err=%v", fault.Calls(), err)
			}
		})
	}
}

func TestInspectionControlIsCreateOnceAndOutsideTasks(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	id := strings.Repeat("a", 32)
	d, err := s.OpenInspection(id, true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	record := controlfixture.Record{Request: "request-digest"}
	created, err := d.Put("submission.json", record)
	testassert.Must(t, err)
	if !created {
		t.Fatal("first guard was not created")
	}
	created, err = d.Put("submission.json", record)
	testassert.Must(t, err)
	if created {
		t.Fatal("identical replay obtained another submission guard")
	}
	created, err = d.Put("submission.json", controlfixture.Record{Request: "changed-digest"})
	if created || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting winner was accepted: created=%v err=%v", created, err)
	}
	var got controlfixture.Record
	testassert.Must(t, d.Read("submission.json", &got))
	if got != record {
		t.Fatal("winner changed")
	}
	if _, err = s.OpenTask(id); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("control operation admitted an ordinary task: %v", err)
	}
}

func TestInspectionControlRejectsTraversalAndSymlinks(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	if _, err := s.OpenInspection("../tasks", true); err == nil {
		t.Fatal("unsafe operation ID accepted")
	}
	d, err := s.OpenInspection(strings.Repeat("a", 32), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	for _, name := range []string{"../request.json", ".operation.lock", ".json", "request/data.json"} {
		if _, err = d.Put(name, controlfixture.Record{}); err == nil {
			t.Fatalf("unsafe record name accepted: %s", name)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	testassert.Must(t, os.WriteFile(outside, []byte("{\"request\":\"outside\"}\n"), 0o600))
	testassert.Must(t, os.Symlink(outside, filepath.Join(d.dir, "result.json")))
	var got controlfixture.Record
	if err = d.Read("result.json", &got); err == nil {
		t.Fatal("symlink record read escaped the journal")
	}
	if _, err = d.Put("result.json", controlfixture.Record{Request: "replacement"}); err == nil {
		t.Fatal("symlink record was accepted as an immutable winner")
	}
}

func TestInspectionControlConcurrentClaimsHaveOneWinner(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	id := strings.Repeat("b", 32)
	var dirs [2]*ControlDir
	for i := range dirs {
		var err error
		dirs[i], err = s.OpenInspection(id, true)
		testassert.Must(t, err)
		t.Cleanup(func() { testassert.Must(t, dirs[i].Close()) })
	}
	var wg sync.WaitGroup
	created := make([]bool, len(dirs))
	errs := make([]error, len(dirs))
	for i, d := range dirs {
		wg.Go(func() {
			errs[i] = d.WithLock(context.Background(), func(tx *ControlTransaction) error {
				var err error
				created[i], err = tx.Put("submission.json", controlfixture.Record{Request: "one"})
				return err
			})
		})
	}
	wg.Wait()
	for _, err := range errs {
		testassert.Must(t, err)
	}
	if created[0] == created[1] {
		t.Fatalf("wanted exactly one guard winner: %v", created)
	}
}

func TestInspectionControlUncertainLinkCannotGrantReplay(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	d, err := s.OpenInspectionGroup(true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	s.SetFaultInjector(stagefixture.Track("request.json", "post-link"))
	created, err := d.Put("request.json", controlfixture.Record{Request: "group-binding"})
	if created || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("uncertain commit granted authority: created=%v err=%v", created, err)
	}
	s.SetFaultInjector(nil)
	created, err = d.Put("request.json", controlfixture.Record{Request: "group-binding"})
	testassert.Must(t, err)
	if created {
		t.Fatal("replay granted a second mutation after an uncertain commit")
	}
}

func TestInspectionControlClosedHandleRefusesWithoutWriting(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	d, err := s.OpenInspection(strings.Repeat("c", 32), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	testassert.Must(t, d.Close())

	created, err := d.Put("submission.json", controlfixture.Record{Request: "closed"})
	if created || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed control accepted Put: created=%v err=%v", created, err)
	}
	var got controlfixture.Record
	if err = d.Read("submission.json", &got); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed control accepted Read: %v", err)
	}
	if err = d.WithLock(context.Background(), func(_ *ControlTransaction) error {
		t.Fatal("closed control ran a transaction")
		return nil
	}); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed control accepted WithLock: %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(d.dir, "submission.json"))
}

func TestInspectionControlCloseWaitsForActiveTransaction(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	d, err := s.OpenInspection(strings.Repeat("d", 32), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })

	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseTransaction := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseTransaction()

	transactionDone := make(chan error, 1)
	go func() {
		transactionDone <- d.WithLock(context.Background(), func(tx *ControlTransaction) error {
			close(entered)
			<-release
			created, putErr := tx.Put("submission.json", controlfixture.Record{Request: "transaction"})
			if putErr != nil {
				return putErr
			}
			if !created {
				return errors.New("transaction Put did not create its record")
			}
			return nil
		})
	}()
	<-entered

	closeDone := make(chan error, 1)
	go func() { closeDone <- d.Close() }()
	select {
	case err = <-closeDone:
		t.Fatalf("Close invalidated active transaction: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	releaseTransaction()
	testassert.Must(t, <-transactionDone)
	testassert.Must(t, <-closeDone)

	created, err := d.Put("after-close.json", controlfixture.Record{Request: "closed"})
	if created || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed control accepted post-transaction Put: created=%v err=%v", created, err)
	}
}

func TestInspectionControlDrainsTransactionOperationsBeforeUnlock(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	d, err := s.OpenInspection(strings.Repeat("f", 32), true)
	testassert.Must(t, err)
	d2, err := s.OpenInspection(strings.Repeat("f", 32), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	t.Cleanup(func() { testassert.Must(t, d2.Close()) })

	started := make(chan struct{})
	release := make(chan struct{})
	fault := &blockingLinkFault{started: started, release: release}
	s.SetFaultInjector(fault)
	defer func() {
		s.SetFaultInjector(nil)
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	var retained *ControlTransaction
	putDone := make(chan error, 1)
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- d.WithLock(context.Background(), func(tx *ControlTransaction) error {
			retained = tx
			go func() {
				_, putErr := tx.Put("submission.json", controlfixture.Record{Request: "blocked"})
				putDone <- putErr
			}()
			<-started
			return nil
		})
	}()
	<-started

	secondEntered := make(chan struct{})
	secondDone := make(chan error, 1)
	go func() {
		secondDone <- d2.WithLock(context.Background(), func(_ *ControlTransaction) error {
			close(secondEntered)
			return nil
		})
	}()
	select {
	case <-secondEntered:
		t.Fatal("second transaction entered while first transaction Put was blocked")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	testassert.Must(t, <-firstDone)
	testassert.Must(t, <-putDone)
	select {
	case <-secondEntered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("second transaction did not enter after first operation drained")
	}
	testassert.Must(t, <-secondDone)
	if retained == nil {
		t.Fatal("transaction was not retained for the scope check")
	}
	if _, err = retained.Put("after.json", controlfixture.Record{Request: "late"}); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("retained transaction remained usable: %v", err)
	}
}

func TestControlTransactionPreservesFiniteCallerDeadline(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	d, err := s.OpenInspection(strings.Repeat("d", 32), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })

	want := time.Now().Add(time.Hour).Round(0)
	ctx, cancel := context.WithDeadline(context.Background(), want)
	defer cancel()
	err = d.WithLock(ctx, func(tx *ControlTransaction) error {
		got, ok := tx.ctx.Deadline()
		if !ok || !got.Equal(want) {
			t.Fatalf("transaction deadline = %v, %v; want %v", got, ok, want)
		}
		return nil
	})
	testassert.Must(t, err)
}

func TestControlTransactionBoundsBackgroundCaller(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	d, err := s.OpenInspection(strings.Repeat("e", 32), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })

	started := time.Now()
	err = d.WithLock(context.Background(), func(tx *ControlTransaction) error {
		deadline, ok := tx.ctx.Deadline()
		if !ok {
			t.Fatal("background transaction has no local deadline")
		}
		remaining := deadline.Sub(started)
		if remaining <= 0 || remaining > persisttime.Fallback+time.Second {
			t.Fatalf("background transaction deadline = %v", deadline)
		}
		return nil
	})
	testassert.Must(t, err)
}

func TestInspectionControlReplayCleansOnlyOwnedStage(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	d, err := s.OpenInspectionGroup(true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	sentinel := filepath.Join(d.dir, "stage."+strings.Repeat("e", 32)+".tmp")
	testfiles.Write(t, sentinel, []byte("unrelated stage"))

	created, err := d.Put("request.json", controlfixture.Record{Request: "replay"})
	if !created {
		t.Fatalf("initial control record was not created: %v", err)
	}

	fault := &controlCleanupFault{fail: true}
	s.SetFaultInjector(fault)
	created, err = d.Put("request.json", controlfixture.Record{Request: "replay"})
	if created || err == nil {
		t.Fatalf("cleanup failure was hidden: created=%v err=%v", created, err)
	}
	if len(fault.stages) != 1 {
		t.Fatalf("cleanup hook count=%d, want one owned stage", len(fault.stages))
	}
	if fault.stages[0] == sentinel {
		t.Fatal("replay cleanup targeted an unrelated stage")
	}
	if got := string(testfiles.Read(t, sentinel)); got != "unrelated stage" {
		t.Fatalf("unrelated stage changed: %q", got)
	}
	if _, err = os.Stat(fault.stages[0]); err != nil {
		t.Fatalf("owned stage was removed despite cleanup fault: %v", err)
	}

	s.SetFaultInjector(nil)
	created, err = d.Put("request.json", controlfixture.Record{Request: "replay"})
	if created || err != nil {
		t.Fatalf("replay after cleanup recovery failed: created=%v err=%v", created, err)
	}
	if got := string(testfiles.Read(t, sentinel)); got != "unrelated stage" {
		t.Fatalf("unrelated stage changed after recovery: %q", got)
	}
	entries, err := os.ReadDir(d.dir)
	testassert.Must(t, err)
	stageCount := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "stage.") && strings.HasSuffix(entry.Name(), ".tmp") {
			stageCount++
		}
	}
	if stageCount != 2 {
		t.Fatalf("stage count=%d after replay recovery, want sentinel plus failed owned stage", stageCount)
	}
}

type controlCleanupFault struct {
	faultfixture.BaseFaultInjector
	fail   bool
	stages []string
}

func (f *controlCleanupFault) OnCleanupUnlink(stage string) error {
	f.stages = append(f.stages, stage)
	if f.fail {
		return errors.New("injected cleanup failure")
	}
	return nil
}

type blockingLinkFault struct {
	faultfixture.BaseFaultInjector
	started chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (f *blockingLinkFault) OnLink(_, dest string) error {
	if filepath.Base(dest) != "submission.json" {
		return nil
	}
	f.once.Do(func() { close(f.started) })
	<-f.release
	return nil
}

func TestControlPutRetainsCallerCancellation(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	d, err := s.OpenInspection(strings.Repeat("c", 32), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	created, err := d.PutContext(ctx, "cancelled.json", controlfixture.Record{Request: "cancelled"})
	if created || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled write acquired authority: created=%v err=%v", created, err)
	}
	var record controlfixture.Record
	if err = d.Read("cancelled.json", &record); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled write left a record: %v", err)
	}
}

func TestControlTransactionPutRetainsCallerCancellation(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	d, err := s.OpenInspection(strings.Repeat("d", 32), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err = d.WithLock(ctx, func(tx *ControlTransaction) error {
		cancel()
		created, putErr := tx.Put("cancelled.json", controlfixture.Record{Request: "cancelled"})
		if created {
			t.Error("cancelled transaction acquired authority")
		}
		return putErr
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("transaction lost caller cancellation: %v", err)
	}
}

type cancelBeforeControlStage struct {
	faultfixture.BaseFaultInjector
	cancel context.CancelFunc
	stage  string
}

func (f *cancelBeforeControlStage) OnBeforeStageCreate(stage, _ string) error {
	f.stage = stage
	f.cancel()
	return nil
}

type cancelDuringControlDirectoryCreate struct {
	faultfixture.BaseFaultInjector
	cancel context.CancelFunc
	once   sync.Once
}

func (f *cancelDuringControlDirectoryCreate) OnDirBarrier(_ string) error {
	f.once.Do(f.cancel)
	return nil
}

func TestOpenInspectionCancellationStopsDirectoryCreation(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	id := strings.Repeat("9", 32)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hook := &cancelDuringControlDirectoryCreate{cancel: cancel}
	s.SetFaultInjector(hook)
	t.Cleanup(func() { s.SetFaultInjector(nil) })

	d, err := s.OpenInspectionContext(ctx, id, true)
	if d != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled directory creation returned dir=%v err=%v", d, err)
	}
	if _, statErr := os.Lstat(filepath.Join(s.Root, "inspections", id)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("cancelled directory creation reached the operation directory: %v", statErr)
	}
}

func TestControlCancellationBeforeStageDoesNotConsumeGuard(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	d, err := s.OpenInspection(strings.Repeat("e", 32), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hook := &cancelBeforeControlStage{cancel: cancel}
	s.SetFaultInjector(hook)
	created, err := d.PutContext(ctx, "submission.json", controlfixture.Record{Request: "request"})
	if created || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled staging consumed guard: created=%v err=%v", created, err)
	}
	if hook.stage == "" {
		t.Fatal("cancellation did not reach staging boundary")
	}
	if _, err = os.Lstat(hook.stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled staging left a stage: %v", err)
	}
	var record controlfixture.Record
	if err = d.Read("submission.json", &record); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled staging published a guard: %v", err)
	}
	s.SetFaultInjector(nil)
	created, err = d.Put("submission.json", controlfixture.Record{Request: "request"})
	testassert.Must(t, err)
	if !created {
		t.Fatal("cancelled staging consumed the only claim")
	}
}

func TestOpenInspectionRetainsCallerDeadline(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	id := strings.Repeat("f", 32)
	testassert.Must(t, s.maintLock.LockEX(context.Background()))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	completed := make(chan error, 1)
	go func() {
		d, err := s.OpenInspectionContext(ctx, id, true)
		if d != nil {
			err = errors.Join(err, d.Close())
		}
		completed <- err
	}()
	var got error
	select {
	case got = <-completed:
		testassert.Must(t, s.maintLock.Unlock())
	case <-time.After(hanglimit.Duration):
		testassert.Must(t, s.maintLock.Unlock())
		<-completed
		t.Fatal("inspection open ignored caller deadline while maintenance was held")
	}
	if !errors.Is(got, context.DeadlineExceeded) {
		t.Fatalf("inspection open lost deadline: %v", got)
	}
	if _, err := os.Lstat(filepath.Join(s.Root, "inspections", id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired open created inspection state: %v", err)
	}
	d, err := s.OpenInspectionContext(context.Background(), id, true)
	testassert.Must(t, err)
	testassert.Must(t, d.Close())
}

func TestControlRecordNamesUsePinnedRoot(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	control, err := store.OpenInspectionGroup(true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	_, err = control.Put("original.json", controlfixture.Record{Request: "original"})
	testassert.Must(t, err)
	testassert.Must(t, os.Rename(store.Root, store.Root+"-retained"))
	testassert.Must(t, os.MkdirAll(filepath.Join(store.Root, "inspection-group"), 0o700))
	testassert.Must(t, os.WriteFile(filepath.Join(store.Root, "inspection-group", "replacement.json"), []byte("{}"), 0o600))
	names, err := control.RecordNamesContext(t.Context())
	testassert.Must(t, err)
	if !slices.Contains(names, "original.json") || slices.Contains(names, "replacement.json") {
		t.Fatalf("record enumeration escaped its pinned root: %v", names)
	}
}

func TestControlRecordNamesRejectCanceledContext(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	control, err := store.OpenInspectionGroup(true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = control.RecordNamesContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("record enumeration lost cancellation: %v", err)
	}
}

// Read decodes one record without a lease, for tests of this package only:
// production reads go through a control transaction, which owns their proof.
func (d *ControlDir) Read(name string, record any) error {
	if err := d.begin(); err != nil {
		return err
	}
	defer d.end()
	return d.read(name, record)
}

// RecordNamesContext lists names without a lease, for tests of this package
// only.
func (d *ControlDir) RecordNamesContext(ctx context.Context) ([]string, error) {
	if err := d.begin(); err != nil {
		return nil, err
	}
	defer d.end()
	return d.recordNamesContext(ctx)
}
