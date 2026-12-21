package handoff

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff/internal/leasefixture"
	"golang.org/x/sys/unix"
)

func TestContinuationSessionReleaseRetainsContentionWhenNextAttemptExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, td, request, outcome := leasefixture.Terminal(t)
		deadline := time.Now().Add(100 * time.Millisecond)
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()
		maintenanceCalls := 0
		fault := leasefixture.NewFault(leasefixture.Script{Failures: []error{unix.EWOULDBLOCK}, OnMaintenance: func() {
			maintenanceCalls++
			if maintenanceCalls == 2 {
				time.Sleep(time.Until(deadline))
				synctest.Wait()
			}
		}})
		store.SetFaultInjector(fault)
		err := ReleaseContext(ctx, td, request, outcome)
		store.SetFaultInjector(nil)
		if !errors.Is(err, task.ErrSessionBusy) || !errors.Is(err, task.ErrLockBusy) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("next-attempt deadline replaced the prior ownership cause: %v", err)
		}
		if maintenanceCalls != 2 || fault.RunCalls() != 1 {
			t.Fatalf("expiry did not occur at the next attempt boundary: maintenance=%d proof=%d", maintenanceCalls, fault.RunCalls())
		}
		assertSessionReleaseAbsent(t, store, request)
	})
}

func TestContinuationSessionReleaseDoesNotWaitForRealActiveRunner(t *testing.T) {
	for _, test := range []struct {
		name      string
		separate  bool
		published bool
	}{
		{name: "execution-owner"},
		{name: "separate-observer", separate: true},
		{name: "published-but-execution-owned", published: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store, observer, request, outcome := activeContinuationSession(t, test.separate, test.published)
				started := time.Now()
				err := Release(observer, request, outcome)
				if !errors.Is(err, task.ErrSessionBusy) || time.Since(started) != 0 {
					t.Fatalf("active execution lease received retry permission: elapsed=%s, err=%v", time.Since(started), err)
				}
				assertSessionReleaseAbsent(t, store, request)
			})
		})
	}
}

func activeContinuationSession(t *testing.T, separate, published bool) (*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord, *taskoutcome.OutcomeRecord) {
	t.Helper()
	store, td, request := leasefixture.Claimed(t, false)
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	outcome := &taskoutcome.OutcomeRecord{EvidenceSHA256: taskdigest.ComputeSHA256([]byte("unpublished"))}
	if published {
		outcome = finalizeActiveContinuation(t, td)
	}
	if !separate {
		return store, td, request, outcome
	}
	observer, err := store.OpenTask(td.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := observer.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store, observer, request, outcome
}

func finalizeActiveContinuation(t *testing.T, td *taskdir.TaskDir) *taskoutcome.OutcomeRecord {
	t.Helper()
	if err := td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if err := td.WriteRawFiles("answer", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	outcome, cleanupErr, collectErr := td.Finalize(predicateref.FixturePredicateRef())
	if err := errors.Join(cleanupErr, collectErr); err != nil || outcome == nil {
		t.Fatalf("active terminal fixture did not publish: %v", err)
	}
	return outcome
}

func TestContinuationSessionReleaseDoesNotAttachPriorContentionToIOFault(t *testing.T) {
	store, td, request, outcome := leasefixture.Terminal(t)
	fault := leasefixture.NewFault(leasefixture.Script{Failures: []error{unix.EWOULDBLOCK, unix.EIO}})
	store.SetFaultInjector(fault)
	err := ReleaseContext(context.Background(), td, request, outcome)
	store.SetFaultInjector(nil)
	if !errors.Is(err, unix.EIO) || errors.Is(err, task.ErrLockBusy) || fault.RunCalls() != 2 {
		t.Fatalf("prior contention changed the later I/O fault: %v; attempts=%d", err, fault.RunCalls())
	}
	assertSessionReleaseAbsent(t, store, request)
}

func TestContinuationSessionReleaseDoesNotRetryJoinedFaults(t *testing.T) {
	store, td, request, outcome := leasefixture.Terminal(t)
	fault := leasefixture.NewFault(leasefixture.Script{Failures: []error{errors.Join(task.ErrLockBusy, unix.EIO)}})
	store.SetFaultInjector(fault)
	err := ReleaseContext(context.Background(), td, request, outcome)
	store.SetFaultInjector(nil)
	if !errors.Is(err, unix.EIO) || !errors.Is(err, task.ErrLockBusy) || fault.RunCalls() != 1 {
		t.Fatalf("mixed contention/I/O fault was hidden or retried: %v; attempts=%d", err, fault.RunCalls())
	}
	assertSessionReleaseAbsent(t, store, request)
	if err = Release(td, request, outcome); err != nil {
		t.Fatalf("explicit release after the reported fault failed: %v", err)
	}
}

func TestContinuationSessionReleaseHonorsCanceledCaller(t *testing.T) {
	store, td, request, outcome := leasefixture.Terminal(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fault := leasefixture.NewFault(leasefixture.Script{Failures: []error{unix.EWOULDBLOCK}, OnRun: cancel})
	store.SetFaultInjector(fault)
	err := ReleaseContext(ctx, td, request, outcome)
	store.SetFaultInjector(nil)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, task.ErrLockBusy) || fault.RunCalls() != 1 {
		t.Fatalf("canceled release retried or lost its cause: %v; attempts=%d", err, fault.RunCalls())
	}
	assertSessionReleaseAbsent(t, store, request)
}

func TestContinuationSessionReleaseHonorsExpiredCaller(t *testing.T) {
	store, td, request, outcome := leasefixture.Terminal(t)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	fault := leasefixture.NewFault(leasefixture.Script{})
	store.SetFaultInjector(fault)
	err := ReleaseContext(ctx, td, request, outcome)
	store.SetFaultInjector(nil)
	if !errors.Is(err, context.DeadlineExceeded) || fault.RunCalls() != 0 {
		t.Fatalf("expired caller acquired a lease: %v; attempts=%d", err, fault.RunCalls())
	}
	assertSessionReleaseAbsent(t, store, request)
}

func assertSessionReleaseAbsent(t *testing.T, store *taskdir.Store, request *taskspec.TaskRecord) {
	t.Helper()
	directory := taskdigest.ComputeSHA256([]byte(request.Provider + ":" + request.PriorSession.ConversationID))
	path := filepath.Join(store.Root, "sessions", directory, request.TaskID+".release.json")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unsuccessful release changed durable session ownership: %v", err)
	}
}

func TestContinuationSessionReleaseRetriesOnlyTransientRunLockContention(t *testing.T) {
	for _, test := range []struct {
		name      string
		transient bool
	}{
		{name: "uncontended"},
		{name: "collector-contention", transient: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, td, request, outcome := leasefixture.Terminal(t)
			var script leasefixture.Script
			if test.transient {
				script.Failures = []error{unix.EWOULDBLOCK}
			}
			fault := leasefixture.NewFault(script)
			store.SetFaultInjector(fault)
			err := ReleaseContext(context.Background(), td, request, outcome)
			store.SetFaultInjector(nil)
			if err != nil {
				t.Fatalf("terminal continuation release failed: %v", err)
			}
			if test.transient && fault.RunCalls() < 2 {
				t.Fatal("one-shot run-lock contention was not retried")
			}
			assertSessionReleaseIdempotent(t, store, td, request, outcome)
		})
	}
}

func assertSessionReleaseIdempotent(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir, request *taskspec.TaskRecord, outcome *taskoutcome.OutcomeRecord) {
	t.Helper()
	directory := taskdigest.ComputeSHA256([]byte(request.Provider + ":" + request.PriorSession.ConversationID))
	path := filepath.Join(store.Root, "sessions", directory, request.TaskID+".release.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = Release(td, request, outcome); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("idempotent release changed canonical evidence: %v", err)
	}
}

// unpublishedReleaseFault counts record durability barriers after fixture setup.
type unpublishedReleaseFault struct {
	*leasefixture.LockFault
	acknowledgements int
}

func (f *unpublishedReleaseFault) OnPostLinkDirBarrier(string) error {
	f.acknowledgements++
	return nil
}

func TestContinuationSessionReleaseDoesNotWaitOnSealWithoutOutcome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, td, request := leasefixture.Claimed(t, true)
		data, err := os.ReadFile(filepath.Join(td.Dir, "provider.exit"))
		if err != nil {
			t.Fatal(err)
		}
		var seal exitrecord.ProviderExitRecord
		if err = controlrecord.DecodeStrict(data, &seal); err != nil {
			t.Fatal(err)
		}
		outcome := &taskoutcome.OutcomeRecord{EvidenceSHA256: seal.ManifestSHA256}
		fault := &unpublishedReleaseFault{LockFault: leasefixture.NewFault(leasefixture.Script{Failures: []error{unix.EWOULDBLOCK}})}
		store.SetFaultInjector(fault)
		started := time.Now()
		err = Release(td, request, outcome)
		store.SetFaultInjector(nil)
		if !errors.Is(err, task.ErrSessionBusy) || time.Since(started) != 0 || fault.RunCalls() != 1 {
			t.Fatalf("unpublished seal granted wait permission: elapsed=%s attempts=%d err=%v", time.Since(started), fault.RunCalls(), err)
		}
		if fault.acknowledgements != 0 {
			t.Fatalf("denied acquisition acknowledged evidence: %d", fault.acknowledgements)
		}
		assertSessionReleaseAbsent(t, store, request)
		// Waiting eligibility is narrower; the established EX-held seal proof
		// remains sufficient for an explicit release after contention settles.
		if err = td.ReleaseSession(request.Provider, request.PriorSession.ConversationID, seal.ManifestSHA256); err != nil {
			t.Fatalf("advisory guard changed actual seal release policy: %v", err)
		}
	})
}
