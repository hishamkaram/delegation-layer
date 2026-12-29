package retirement

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/retirement/eligibility"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

type retirementBarrierFailure struct {
	faultfixture.BaseFaultInjector
	target        string
	cause         error
	hits          int
	retry         bool
	directoryHits int
}

func (f *retirementBarrierFailure) OnDirBarrier(path string) error {
	if f.retry && path == filepath.Dir(f.target) {
		f.directoryHits++
		// The first journal open precedes the byte lease. Fail the second
		// open, whose barrier acknowledges the fence while holding EX.
		if f.directoryHits == 2 {
			f.hits++
			return f.cause
		}
	}
	return nil
}

func (f *retirementBarrierFailure) OnPostLinkDirBarrier(path string) error {
	if path == f.target {
		f.hits++
		return f.cause
	}
	return nil
}

func TestRetirementRetryRequiresDurableTombstoneBeforeDeleting(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	fault := errors.New("tombstone directory barrier failed")
	hook := &retirementBarrierFailure{target: filepath.Join(store.Root, "remote-refs", id, "retirement.json"), cause: fault}
	store.SetFaultInjector(hook)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	for attempt := range 2 {
		hook.retry = attempt > 0
		report, err := Retire(ctx, store, id, remotedata.Origin, true)
		if !errors.Is(err, fault) || report.Applied || hook.hits != attempt+1 {
			t.Fatalf("attempt %d acknowledged an unbarriered fence: %+v %v hits=%d", attempt, report, err, hook.hits)
		}
		root, openErr := remotedata.Open(2, store.Root, store.RootID, id, remotedata.Snapshot, false)
		if openErr != nil {
			t.Fatalf("deleted before durable fence: %v", openErr)
		}
		if closeErr := root.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	store.SetFaultInjector(nil)
	if report, err := Retire(ctx, store, id, remotedata.Origin, true); err != nil || !report.Applied {
		t.Fatalf("durable retry: %+v %v", report, err)
	}
}

func TestOriginSnapshotSameTaskIDStillRegistersConsumer(t *testing.T) {
	ctx := transferbudget.Context(t)
	owner, id := transferfixture.SentOrigin(t)
	_, _, template := lifecyclefixture.NewAppTestTask(t, false)
	request := *template
	request.TaskID = id
	path, err := remotedata.Path(2, owner.Root, owner.RootID, id, remotedata.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	request.CanonicalCwd = filepath.Join(path, "workspace")
	use, err := owner.BeginRemoteDataUse(ctx, request)
	if err != nil || use == nil {
		t.Fatalf("same-ID ordinary consumer lost its dependency: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := use.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = use.Register(ctx); err != nil {
		t.Fatal(err)
	}
	if err = use.Close(); err != nil {
		t.Fatal(err)
	}
	report, err := Retire(ctx, owner, id, remotedata.Origin, true)
	if !errors.Is(err, eligibility.ErrRetirementBlocked) || report.Applied || len(report.Blockers) != 1 {
		t.Fatalf("same-ID uncreated consumer did not fence retirement: %+v %v", report, err)
	}
}

func TestRetirementPreviewNeverOpensExecutionLock(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request := *original
	request.TaskID = strings.Repeat("e", 32)
	request.Remote = &taskremote.RemoteBinding{OriginRootID: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64)}
	meta.TaskID, meta.SpecSHA256 = request.TaskID, ""
	td, err := store.CreateTask(request.TaskID, &request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	// Read-only proof must not depend on opening .run.lock at all. The queued
	// task has no terminal closure, so apply cannot acquire it either.
	if err = os.Remove(filepath.Join(td.Dir, ".run.lock")); err != nil {
		t.Fatal(err)
	}
	reader := taskfixture.Reader(t, store)
	preview, err := PreviewRetirement(ctx, reader, request.TaskID, remotedata.Destination)
	if err != nil || preview.Retirable || len(preview.Blockers) != 1 || preview.Blockers[0] != "task_not_closed" {
		t.Fatalf("preview inspected execution lock: %+v %v", preview, err)
	}
	if report, applyErr := Retire(ctx, store, request.TaskID, remotedata.Destination, true); !errors.Is(applyErr, eligibility.ErrRetirementBlocked) || report.Applied {
		t.Fatalf("unclosed apply inspected execution lock: %+v %v", report, applyErr)
	}
}

// A retirement interrupted after its tombstone was linked resumes on that
// tombstone. Resuming deletes bytes, so the visible tombstone is proven
// durable first: a failed proof is uncertain durability and keeps the bytes,
// and the retry that proves it retires them.
func TestRetirementResumeProvesExistingTombstoneBeforeDeleting(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	journal := filepath.Join(store.Root, "remote-refs", id)
	interrupted := errors.New("interruption after tombstone publication")
	store.SetFaultInjector(&retirementInterruption{target: filepath.Join(journal, "retirement.json"), failure: interrupted})
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if report, err := Retire(ctx, store, id, remotedata.Origin, true); !errors.Is(err, interrupted) || report.Applied {
		t.Fatalf("interrupted retirement = %+v, %v; want the interruption", report, err)
	}
	fault := prooffixture.NewBarrier(journal, true)
	store.SetFaultInjector(fault)
	report, err := Retire(ctx, store, id, remotedata.Origin, true)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || report.Applied || fault.Refused() != 1 {
		t.Fatalf("resume over an unproven tombstone = %+v, %v after %d refused proofs; want uncertain durability from one", report, err, fault.Refused())
	}
	root, err := remotedata.Open(2, store.Root, store.RootID, id, remotedata.Snapshot, false)
	if err != nil {
		t.Fatalf("bytes deleted over an unproven tombstone: %v", err)
	}
	if err = root.Close(); err != nil {
		t.Fatal(err)
	}
	fault.Disarm()
	if report, err = Retire(ctx, store, id, remotedata.Origin, true); err != nil || !report.Applied {
		t.Fatalf("resume over a proven tombstone = %+v, %v; want applied", report, err)
	}
	if _, err = remotedata.Open(2, store.Root, store.RootID, id, remotedata.Snapshot, false); err == nil {
		t.Fatal("proven resume kept the retired bytes")
	}
}
