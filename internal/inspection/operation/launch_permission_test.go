package operation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestInspectionLaunchPermissionSeparatesReceiptReplayFromExecution(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	binding.WorkerExitProof = contract.WorkerExitProofGuardianWaitV1
	operation, err := OpenOperationContext(t.Context(), store, request, binding, time.Now().UTC().Add(-2*contract.AdmissionTimeout))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, operation.Close()) })
	opfixture.Must(t, operation.CheckLaunchPermission(t.Context()))
	opfixture.Must(t, operation.RecordReceiptContext(t.Context(), 7))
	_, err = operation.SealLifetimeUnlaunchedContext(t.Context())
	opfixture.Must(t, err)
	// An exact immutable receipt remains readable after closure. It grants no
	// permission to enqueue the recorded row again.
	opfixture.Must(t, operation.RecordReceiptContext(t.Context(), 7))
	if err = operation.CheckLaunchPermission(t.Context()); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("fenced receipt replay granted execution permission: %v", err)
	}
	receipt, err := operation.ReceiptContext(t.Context())
	opfixture.Must(t, err)
	if receipt.NumericTaskID == nil || *receipt.NumericTaskID != 7 {
		t.Fatalf("permission refusal changed historical receipt: %+v", receipt)
	}
}

func TestInspectionLaunchPermissionPreservesCancellation(t *testing.T) {
	_, operation := opfixture.Open(t, OpenOperation, "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := operation.CheckLaunchPermission(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled execution permission check = %v", err)
	}
	var absent *Operation
	if err := absent.CheckLaunchPermission(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("missing operation granted execution permission: %v", err)
	}
}
