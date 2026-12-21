package checkpoint

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspace/contract/closure"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/internal/operationfixture"
)

func TestCheckpointSuccessClosureRequiresDefaultNativeEncoding(t *testing.T) {
	native := operationfixture.LaunchedClosure()
	if err := validateCheckpointSuccessClosure(native); err != nil {
		t.Fatalf("native success closure rejected: %v", err)
	}
	digest := operationfixture.RepeatHex('3', 64)
	refused := map[string]workspaceclosure.ClosureEvidence{
		"recovery kind with native digests": {Kind: lifetimeclosure.LifetimeClosureLegacyPreviousBoot, TerminationSHA256: native.TerminationSHA256, WorkerWaitSHA256: native.WorkerWaitSHA256},
		"legacy termination only":           {Kind: lifetimeclosure.LifetimeClosureLegacyPreviousBoot, TerminationSHA256: digest},
		"unregistered worker wait only":     {Kind: lifetimeclosure.LifetimeClosureUnregisteredRecovered, WorkerWaitSHA256: digest},
		"termination without worker wait":   {TerminationSHA256: digest},
		"worker wait without termination":   {WorkerWaitSHA256: digest},
		"native digests and unlaunched":     {TerminationSHA256: digest, WorkerWaitSHA256: digest, UnlaunchedSHA256: digest},
		"unlaunched":                        {UnlaunchedSHA256: digest},
	}
	for name, closure := range refused {
		if err := validateCheckpointSuccessClosure(closure); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("%s: error=%v, want identity mismatch", name, err)
		}
	}
}

func checkpointReceipt(t *testing.T, request contract.OperationRequest) CheckpointReceipt {
	t.Helper()
	candidate := checkpointCandidate(t, request, ordinaryTarget())
	closure := operationfixture.LaunchedClosure()
	return CheckpointReceipt{
		SchemaVersion: task.SchemaVersion, OperationID: request.OperationID, RequestSHA256: candidateRequestSHA256,
		Status: CheckpointCheckpointed, Candidate: &candidate, TerminationSHA256: closure.TerminationSHA256, WorkerWaitSHA256: closure.WorkerWaitSHA256,
	}
}

func unavailable(reason string) func(*CheckpointReceipt) {
	return func(receipt *CheckpointReceipt) {
		receipt.Status, receipt.ReasonCode, receipt.Candidate = CheckpointUnavailable, reason, nil
	}
}

func notLaunched(receipt *CheckpointReceipt) {
	unavailable(CheckpointNotLaunched)(receipt)
	receipt.TerminationSHA256, receipt.WorkerWaitSHA256, receipt.UnlaunchedSHA256 = "", "", operationfixture.RepeatHex('3', 64)
}

// previousBoot records the legacy closure encoding: termination only.
func previousBoot(receipt *CheckpointReceipt) {
	receipt.LifetimeClosure, receipt.WorkerWaitSHA256 = lifetimeclosure.LifetimeClosureLegacyPreviousBoot, ""
}

func TestCheckpointReceiptRecordsHistoricalDisposition(t *testing.T) {
	valid := map[string]func(*CheckpointReceipt){
		"checkpointed": func(*CheckpointReceipt) {},
		"failed after previous boot": func(receipt *CheckpointReceipt) {
			unavailable(CheckpointFailed)(receipt)
			previousBoot(receipt)
		},
		"result unavailable after previous boot": func(receipt *CheckpointReceipt) {
			unavailable(CheckpointResultUnavailable)(receipt)
			previousBoot(receipt)
		},
		"failed":             unavailable(CheckpointFailed),
		"result unavailable": unavailable(CheckpointResultUnavailable),
		"not launched":       notLaunched,
		"unregistered intent": func(receipt *CheckpointReceipt) {
			unavailable(CheckpointNotLaunched)(receipt)
			receipt.LifetimeClosure, receipt.TerminationSHA256 = lifetimeclosure.LifetimeClosureUnregisteredRecovered, ""
		},
	}
	for name, mutate := range valid {
		request := operationfixture.CheckpointRequest(operationfixture.OrdinarySelection())
		receipt := checkpointReceipt(t, request)
		mutate(&receipt)
		if err := ValidateCheckpointReceipt(receipt, request, candidateRequestSHA256); err != nil {
			t.Fatalf("%s receipt rejected: %v", name, err)
		}
	}
}

func TestCheckpointReceiptSuccessRequiresNativeClosureEncoding(t *testing.T) {
	request := operationfixture.CheckpointRequest(operationfixture.OrdinarySelection())
	receipt := checkpointReceipt(t, request)
	previousBoot(&receipt)
	if _, err := workspaceclosure.ValidateClosureEvidence(receipt.Closure()); err != nil {
		t.Fatalf("shared legacy closure validation changed: %v", err)
	}
	if err := ValidateCheckpointReceipt(receipt, request, candidateRequestSHA256); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("checkpointed after previous boot error=%v, want identity mismatch", err)
	}
	unregistered := checkpointReceipt(t, request)
	unregistered.LifetimeClosure, unregistered.TerminationSHA256 = lifetimeclosure.LifetimeClosureUnregisteredRecovered, ""
	if err := ValidateCheckpointReceipt(unregistered, request, candidateRequestSHA256); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("checkpointed after unregistered recovery error=%v, want identity mismatch", err)
	}
}

func TestCheckpointReceiptRefusesMalformedDisposition(t *testing.T) {
	cases := map[string]func(*CheckpointReceipt, *contract.OperationRequest){
		"schema": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) { receipt.SchemaVersion = 0 },
		"operation": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) {
			receipt.OperationID = operationfixture.RepeatHex('9', 32)
		},
		"request digest": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) {
			receipt.RequestSHA256 = operationfixture.RepeatHex('9', 64)
		},
		"removal request": func(_ *CheckpointReceipt, request *contract.OperationRequest) {
			request.Kind = contract.OperationCheckpointRemove
		},
		"checkpointed without one": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) { receipt.Candidate = nil },
		"checkpointed with reason": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) { receipt.ReasonCode = CheckpointFailed },
		"checkpointed bad candidate": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) {
			receipt.Candidate.TreeOID = operationfixture.RepeatHex('f', 40)
		},
		"checkpointed not launched": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) {
			receipt.TerminationSHA256, receipt.WorkerWaitSHA256, receipt.UnlaunchedSHA256 = "", "", operationfixture.RepeatHex('3', 64)
		},
		"unavailable with candidate": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) {
			receipt.Status, receipt.ReasonCode = CheckpointUnavailable, CheckpointFailed
		},
		"unavailable without reason": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) { unavailable("")(receipt) },
		"unavailable unknown reason": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) { unavailable("capture_failed")(receipt) },
		"launched claims not launched": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) {
			unavailable(CheckpointNotLaunched)(receipt)
		},
		"unlaunched claims failure": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) {
			notLaunched(receipt)
			receipt.ReasonCode = CheckpointFailed
		},
		"open lifetime": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) {
			receipt.LifetimeClosure = lifetimeclosure.LifetimeClosureOpen
		},
		"unknown status": func(receipt *CheckpointReceipt, _ *contract.OperationRequest) { receipt.Status = "captured" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			request := operationfixture.CheckpointRequest(operationfixture.OrdinarySelection())
			receipt := checkpointReceipt(t, request)
			mutate(&receipt, &request)
			if err := ValidateCheckpointReceipt(receipt, request, candidateRequestSHA256); err == nil {
				t.Fatal("malformed receipt accepted")
			}
		})
	}
}
