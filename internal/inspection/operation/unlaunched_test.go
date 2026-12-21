package operation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func TestInspectionUnlaunchedFenceRefusesLateAuthority(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	binding.WorkerExitProof = contract.WorkerExitProofGuardianWaitV1
	created := time.Now().UTC().Add(-2 * contract.AdmissionTimeout)
	operation, err := OpenOperationContext(t.Context(), store, request, binding, created)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, operation.Close()) })
	fence, err := operation.SealLifetimeUnlaunchedContext(t.Context())
	opfixture.Must(t, err)
	if fence.OwnerKind != lifetimerecord.LifetimeOwnerInspection {
		t.Fatalf("wrong fence owner: %+v", fence)
	}
	for _, call := range []struct {
		name   string
		invoke func() error
	}{
		{"submission", func() error {
			_, invokeErr := operation.ClaimSubmissionContext(t.Context(), created.Add(time.Second))
			return invokeErr
		}},
		{"start", func() error {
			_, invokeErr := operation.ClaimStartContext(t.Context(), created.Add(time.Second))
			return invokeErr
		}},
		{"receipt", func() error { return operation.RecordReceiptContext(t.Context(), 7) }},
		{"native intent", func() error {
			_, invokeErr := operation.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "late-plan", BootID: "late-boot", Deadline: operation.Deadline()})
			return invokeErr
		}},
	} {
		t.Run(call.name, func(t *testing.T) {
			if invokeErr := call.invoke(); !errors.Is(invokeErr, lifetimerecord.ErrLifetimeUnlaunched) {
				t.Fatalf("late authority = %v, want unlaunched refusal", invokeErr)
			}
		})
	}
	for _, name := range []string{recordname.Submission, recordname.Start, recordname.Receipt, controlpath.IntentName, controlpath.RegistrationName} {
		if _, statErr := os.Lstat(filepath.Join(store.Root, "inspections", request.TaskID, name)); !os.IsNotExist(statErr) {
			t.Fatalf("fenced inspection created %s: %v", name, statErr)
		}
	}
	result, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if result != nil || succeeded || !errors.Is(err, contract.ErrAdmissionExpired) {
		t.Fatalf("unlaunched result = %+v, %t, %v", result, succeeded, err)
	}
}

func TestInspectionReceiptReplayAfterFenceRemainsReadbackOnly(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.RunnerOwnership, binding.WorkerExitProof = taskmeta.RunnerOwnershipManaged, contract.WorkerExitProofGuardianWaitV1
	created := time.Now().UTC().Add(-2 * contract.AdmissionTimeout)
	operation, err := OpenOperationContext(t.Context(), store, request, binding, created)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, operation.Close()) })
	opfixture.Must(t, operation.RecordReceiptContext(t.Context(), 7))
	_, err = operation.SealLifetimeUnlaunchedContext(t.Context())
	opfixture.Must(t, err)
	opfixture.Must(t, operation.RecordReceiptContext(t.Context(), 7))
	if err = operation.RecordReceiptContext(t.Context(), 8); err == nil {
		t.Fatal("closed inspection replaced its numeric receipt")
	}
	if _, err = operation.ClaimStartContext(t.Context(), created.Add(time.Second)); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("receipt readback reopened start authorization: %v", err)
	}
	receipt, err := operation.ReceiptContext(t.Context())
	opfixture.Must(t, err)
	if receipt.NumericTaskID == nil || *receipt.NumericTaskID != 7 {
		t.Fatalf("receipt readback changed immutable identity: %+v", receipt)
	}
}
