package observedproof_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestCompletedInspectionRequiresIndependentWorkerSuccess(t *testing.T) {
	_, op := opfixture.Open(t, opjournal.OpenOperation, "")
	_, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, op.RecordReceipt(42))
	opfixture.Must(t, op.Complete(contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0)))
	if _, err = op.ReadProof(); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("local completion qualified without worker success")
	}
	if err = op.RecordWorkerSuccess(43); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatal("wrong worker qualified")
	}
	opfixture.Must(t, op.RecordWorkerSuccess(42))
	facts, err := op.ReadProof()
	opfixture.Must(t, err)
	if string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("unexpected facts: %s", facts)
	}
	opfixture.Must(t, op.RecordWorkerSuccess(42))
}

func TestFailedInspectionCannotBePromotedByWorkerExit(t *testing.T) {
	_, op := opfixture.Open(t, opjournal.OpenOperation, "")
	_, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, op.RecordReceipt(42))
	opfixture.Must(t, op.Complete(contract.ResultUnavailable, nil, time.Unix(102, 0)))
	if err = op.RecordWorkerSuccess(42); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatal("failed inspection promoted")
	}
}

func TestCanceledProofContextDoesNotReadProof(t *testing.T) {
	_, op := opfixture.Open(t, opjournal.OpenOperation, "")
	_, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, op.RecordReceipt(42))
	opfixture.Must(t, op.Complete(contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0)))
	opfixture.Must(t, op.RecordWorkerSuccess(42))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = op.ReadProofContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled proof context returned %v", err)
	}
}

func TestFailedWorkerObservationNeverGrantsAdmission(t *testing.T) {
	for _, reason := range []contract.ResultReason{contract.ResultEligible, contract.ResultUnavailable} {
		t.Run(string(reason), func(t *testing.T) {
			_, op := opfixture.Open(t, opjournal.OpenOperation, "")
			_, err := op.ClaimStart(time.Unix(101, 0))
			opfixture.Must(t, err)
			opfixture.Must(t, op.RecordReceipt(42))
			var facts []byte
			if reason == contract.ResultEligible {
				facts = []byte(`{"eligible":true}`)
			}
			opfixture.Must(t, op.Complete(reason, facts, time.Unix(102, 0)))
			if _, _, err = op.ReadWorkerResultContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("local completion supplied independent exit evidence: %v", err)
			}
			if err = op.RecordWorkerExitContext(t.Context(), 43, false); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("wrong worker supplied terminal evidence: %v", err)
			}
			opfixture.Must(t, op.RecordWorkerExitContext(t.Context(), 42, false))
			opfixture.Must(t, op.RecordWorkerExitContext(t.Context(), 42, false))
			result, succeeded, readErr := op.ReadWorkerResultContext(t.Context())
			opfixture.Must(t, readErr)
			if succeeded || result.Reason != reason {
				t.Fatalf("terminal result changed: reason=%s succeeded=%t", result.Reason, succeeded)
			}
			if _, err = op.ReadProofContext(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("failed worker granted admission: %v", err)
			}
			if err = op.RecordWorkerSuccessContext(t.Context(), 42); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("failed observation was replaced by success: %v", err)
			}
		})
	}
}

func TestFailedWorkerObservationDoesNotRequireLocalCompletion(t *testing.T) {
	_, op := opfixture.Open(t, opjournal.OpenOperation, "")
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.RecordReceipt(42))
	opfixture.Must(t, op.RecordWorkerExitContext(t.Context(), 42, false))
	opfixture.Must(t, op.RecordWorkerExitContext(t.Context(), 42, false))

	result, succeeded, err := op.ReadWorkerResultContext(t.Context())
	opfixture.Must(t, err)
	if succeeded || result != nil {
		t.Fatalf("failed worker result = %#v, succeeded=%t; want exact failure without fabricated completion", result, succeeded)
	}
	if _, err = op.ReadProofContext(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("failed worker without completion granted admission: %v", err)
	}
	if err = op.RecordWorkerExitContext(t.Context(), 42, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("successful worker without completion error = %v, want missing completion", err)
	}
}
