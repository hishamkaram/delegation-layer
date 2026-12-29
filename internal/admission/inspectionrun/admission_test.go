package inspectionrun

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestRunAdmissionInspectionReplaysRecordedFactsAfterDeadline(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, _, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	// Replay must use local proof without waiting on the external fixture; a hang is a regression.
	synctest.Test(t, func(t *testing.T) {
		createdAt := time.Now().UTC().Add(-inspectioncontract.AdmissionTimeout - time.Second)
		operation := admissionpollfixture.NewInspectionPollTestOperationAt(t, store, bound, createdAt)
		admissionpollfixture.Complete(t, operation)
		if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
			t.Fatal(err)
		}
		admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
		admissionpollfixture.RewriteTerminationTime(t, store, operation, createdAt.Add(4*time.Millisecond))
		if err := operation.RecordWorkerSuccessContext(t.Context(), 7); err != nil {
			t.Fatal(err)
		}

		facts, deadline, err := RunInspection(operation, nil, "", "", admissionstagefixture.DiscardStageCleanup)
		if err != nil || string(facts) != "{\"eligible\":true}\n" {
			t.Fatalf("expired replay discarded validated admission facts: facts=%s deadline=%v err=%v", facts, deadline, err)
		}
		if !operation.Expired(time.Now()) {
			t.Fatal("replay fixture was not expired")
		}
	})
}

func TestRunAdmissionInspectionReplaysHistoricalRecordedFactsAfterDeadline(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, _, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	createdAt := time.Now().UTC().Add(-inspectioncontract.AdmissionTimeout - time.Second)
	operation := admissionpollfixture.NewInspectionPollTestOperationAt(t, store, bound, createdAt)
	admissionpollfixture.Complete(t, operation)
	if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	if err := operation.RecordWorkerSuccessContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}

	facts, deadline, err := RunInspection(operation, nil, "", "", admissionstagefixture.DiscardStageCleanup)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("historical replay discarded validated admission facts: facts=%s deadline=%v err=%v", facts, deadline, err)
	}
	if !operation.Expired(time.Now()) {
		t.Fatal("historical replay fixture was not expired")
	}
}

func TestRunAdmissionInspectionInitialReadUsesOperationDeadline(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, _, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	createdAt := time.Now().UTC().Add(-inspectioncontract.AdmissionTimeout + 2*time.Second)
	operation := admissionpollfixture.NewInspectionPollTestOperationAt(t, store, bound, createdAt)

	control, err := store.OpenInspection(operation.Request().TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	locked := make(chan struct{})
	release := make(chan struct{})
	lockDone := make(chan error, 1)
	lockJoined := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(func() {
		unblock()
		select {
		case <-lockJoined:
		case <-time.After(hanglimit.Duration):
			t.Error("inspection lock holder did not join")
		}
	})
	go func() {
		defer close(lockJoined)
		lockDone <- control.WithLock(context.Background(), func(_ *taskdir.ControlTransaction) error {
			close(locked)
			<-release
			return nil
		})
	}()
	select {
	case <-locked:
	case lockErr := <-lockDone:
		t.Fatalf("inspection lock failed before acquisition: %v", lockErr)
	case <-time.After(hanglimit.Duration):
		t.Fatal("inspection lock was not acquired")
	}
	result := make(chan error, 1)
	joined := make(chan struct{})
	t.Cleanup(func() {
		unblock()
		select {
		case <-joined:
		case <-time.After(hanglimit.Duration):
			t.Error("inspection admission did not join")
		}
	})
	go func() {
		defer close(joined)
		_, _, runErr := RunInspection(operation, nil, "", "", admissionstagefixture.DiscardStageCleanup)
		result <- runErr
	}()
	select {
	case runErr := <-result:
		if !errors.Is(runErr, inspectioncontract.ErrAdmissionExpired) {
			t.Fatalf("initial evidence read ignored deadline error: %v", runErr)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("initial evidence read outlived the operation deadline")
	}
	unblock()
	if err = <-lockDone; err != nil {
		t.Fatal(err)
	}
}
