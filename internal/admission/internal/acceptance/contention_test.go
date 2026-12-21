package acceptance

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"golang.org/x/sys/unix"
)

type busyWorkerExit struct {
	faultfixture.BaseFaultInjector
	locks int
	at    int
	lock  *filelease.LockFile
}

func (*busyWorkerExit) OnLockFileBarrier(string) error      { return nil }
func (*busyWorkerExit) OnLockParentDirBarrier(string) error { return nil }

func (f *busyWorkerExit) OnFlock(path string, operation int) error {
	if operation&unix.LOCK_EX == 0 || filepath.Base(path) != ".operation.lock" {
		return nil
	}
	f.locks++
	if f.locks == f.at {
		return f.lock.LockEXNonblocking()
	}
	return nil
}

func TestInspectionWorkerExitContentionNeverEndsObservation(t *testing.T) {
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, false)
	lock, err := filelease.OpenLockFileContext(t.Context(), filepath.Join(store.Root, "inspections", operation.Request().TaskID, ".operation.lock"), filelease.LockLevelAdmission)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if closeErr := lock.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	// Isolate the exit transaction after its two prerequisite checks.
	prerequisites := &busyWorkerExit{}
	store.SetFaultInjector(prerequisites)
	if err = inspectionqueue.RequireInspectionReceipt(t.Context(), operation, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = inspectionproof.RecordedInspectionFacts(t.Context(), operation); err != nil {
		t.Fatal(err)
	}
	hold := &busyWorkerExit{lock: lock, at: prerequisites.locks + 1}
	store.SetFaultInjector(hold)
	identity := operation.Request().SupervisorIdentity()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		facts, terminal, busyErr := acceptInspectionObservation(ctx, operation, nil, &identity, job)
		if hold.locks < hold.at || facts != nil || terminal || !errors.Is(busyErr, task.ErrLockBusy) || !errors.Is(busyErr, context.DeadlineExceeded) {
			t.Errorf("worker exit contention: locks=%d target=%d facts=%s terminal=%t err=%v", hold.locks, hold.at, facts, terminal, busyErr)
		}
	})
	store.SetFaultInjector(nil)
	if err = lock.Unlock(); err != nil {
		t.Fatal(err)
	}
	if facts, terminal, retryErr := acceptInspectionObservation(t.Context(), operation, nil, &identity, job); !terminal || facts != nil || !errors.Is(retryErr, admissionfailure.ErrInspectionWorkerUnavailable) {
		t.Fatalf("worker exit retry = %s, %t, %v", facts, terminal, retryErr)
	}
}
