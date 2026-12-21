package inspectionqueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorstaged "github.com/hishamkaram/delegation-layer/internal/supervisor/staged"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestInspectionRecoveryRechecksPermissionAfterReceipt(t *testing.T) {
	for _, joinedUnknown := range []bool{false, true} {
		name := "canonical refusal"
		if joinedUnknown {
			name = "refusal joined with queue uncertainty"
		}
		t.Run(name, func(t *testing.T) { assertInspectionRecoveryRechecksPermission(t, joinedUnknown) })
	}
}

func assertInspectionRecoveryRechecksPermission(t *testing.T, joinedUnknown bool) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, bound, time.Now().UTC().Add(-2*inspectioncontract.AdmissionTimeout), taskmeta.RunnerOwnershipManaged)
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	admissionpollfixture.WriteInspectionPollTestState(t, statusPath, operation, map[string]any{
		"Stashed": map[string]any{"enqueue_at": nil},
	})
	client := admissionpollfixture.NewClient(t, bound, logPath, nil)
	observation, err := client.ReconcileInspection(t.Context(), operation.Request().SupervisorIdentity())
	if err != nil || !observation.Matched || observation.Job.State != queueprotocol.StateStashed {
		t.Fatalf("stashed setup = %+v, %v", observation, err)
	}
	check := func(ctx context.Context) error {
		permissionErr := operation.CheckLaunchPermission(ctx)
		if permissionErr != nil && joinedUnknown {
			return errors.Join(permissionErr, queueprotocol.ErrUnknown)
		}
		return permissionErr
	}
	commits := 0
	receipt := func(current queueobservation.InspectionObservation) error {
		commits++
		if receiptErr := operation.RecordReceiptContext(t.Context(), current.Job.ID); receiptErr != nil {
			return receiptErr
		}
		_, fenceErr := operation.SealLifetimeUnlaunchedContext(t.Context())
		return fenceErr
	}
	fallbacks := 0
	match := func(int64) error { fallbacks++; return nil }
	_, err = supervisorstaged.RecoverStagedAuxiliaryObservationChecked(t.Context(), client, store.Root, observation, receipt, match, nil, check)
	if !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) || commits != 1 || fallbacks != 0 {
		t.Fatalf("closed recovery err=%v receipt commits=%d uncertainty fallbacks=%d", err, commits, fallbacks)
	}
	assertInspectionRecoveryHasNoEnqueue(t, logPath)
	// The receipt remains historical evidence after the failed launch.
	if replayErr := operation.RecordReceiptContext(t.Context(), observation.Job.ID); replayErr != nil {
		t.Fatal(replayErr)
	}
}

func assertInspectionRecoveryHasNoEnqueue(t *testing.T, logPath string) {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, invocation := range strings.Split(string(data), "---\n") {
		if strings.Contains(invocation, "arg=enqueue\n") && !strings.Contains(invocation, "arg=--help\n") {
			t.Fatalf("closed inspection launched enqueue: %s", invocation)
		}
	}
}
