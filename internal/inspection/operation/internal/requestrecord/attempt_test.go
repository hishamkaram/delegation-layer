package requestrecord_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func TestAdmissionAttemptsKeepLogicalTaskAndIndependentDeadlines(t *testing.T) {
	store, request, binding := opfixture.New(t)
	firstID, secondID := strings.Repeat("e", 32), strings.Repeat("f", 32)
	first, err := opjournal.OpenOperationWithIdentityContext(t.Context(), store, request, binding, firstID, time.Now().Add(-2*contract.AdmissionTimeout))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, first.Close()) })
	firstPath := filepath.Join(store.Root, "inspections", firstID, recordname.Request)
	before, err := os.ReadFile(firstPath)
	opfixture.Must(t, err)
	second, err := opjournal.OpenOperationWithIdentityContext(t.Context(), store, request, binding, secondID, time.Now())
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, second.Close()) })
	if !first.Expired(time.Now()) || second.Expired(time.Now()) {
		t.Fatal("a fresh attempt reused or renewed the old deadline")
	}
	if second.Request().TaskID != request.TaskID || second.Request().Task.TaskID != request.TaskID || second.Request().TaskSHA256 != first.Request().TaskSHA256 {
		t.Fatal("separate inspection identity changed the logical task")
	}
	after, err := os.ReadFile(firstPath)
	opfixture.Must(t, err)
	if string(before) != string(after) {
		t.Fatal("new attempt rewrote earlier immutable inspection evidence")
	}
	assertInspectionAttemptQueueIdentity(t, second, secondID)
	if _, err = store.OpenTask(request.TaskID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("inspection attempt created an ordinary task: %v", err)
	}
}

func assertInspectionAttemptQueueIdentity(t *testing.T, operation *opjournal.Operation, id string) {
	t.Helper()
	identity := operation.Request().SupervisorIdentity()
	if identity.TaskID != id || identity.Label() != operation.Request().Label {
		t.Fatalf("queue identity used logical task rather than attempt: %+v", identity)
	}
	permit, err := operation.ClaimSubmissionContext(t.Context(), time.Now())
	opfixture.Must(t, err)
	if permit.InspectionSubmissionTaskID() != id {
		t.Fatalf("submission permit used wrong inspection identity: %s", permit.InspectionSubmissionTaskID())
	}
	opfixture.Must(t, permit.ConsumeInspectionSubmission())
	opfixture.Must(t, operation.RecordReceiptContext(t.Context(), 7))
	stop, _, err := operation.ClaimStop(operation.Deadline())
	opfixture.Must(t, err)
	if stop.InspectionStopTaskID() != id {
		t.Fatalf("stop permit used wrong inspection identity: %s", stop.InspectionStopTaskID())
	}
}

func TestAdmissionAttemptLifetimeUsesInternalOperationIdentity(t *testing.T) {
	store, request, binding := opfixture.New(t)
	id := strings.Repeat("e", 32)
	operation, err := opjournal.OpenOperationWithIdentityContext(t.Context(), store, request, binding, id, time.Now())
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, operation.Close()) })
	intent, err := operation.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "fixture-plan", BootID: "fixture-boot", Deadline: operation.Deadline(),
	})
	opfixture.Must(t, err)
	if intent.TaskID != id || intent.OwnerSHA256 != operation.Digest() || operation.Request().TaskID != request.TaskID {
		t.Fatalf("lifetime lost its independent inspection identity: %+v", intent)
	}
	loaded, err := opjournal.LoadOperationContext(t.Context(), store, id)
	opfixture.Must(t, err)
	opfixture.Must(t, loaded.Close())
	if _, err = opjournal.LoadOperationContext(t.Context(), store, request.TaskID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("logical task alias unexpectedly opened the attempt: %v", err)
	}
}
