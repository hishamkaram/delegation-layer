package operation

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestCanceledWorkerSuccessContextCannotPublishAuthority(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	_, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, op.RecordReceipt(42))
	opfixture.Must(t, op.Complete(contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0)))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = op.RecordWorkerSuccessContext(ctx, 42); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled worker-success context returned %v", err)
	}
	var observation contract.WorkerObservationRecord
	if err = readControlRecord(op.control, recordname.WorkerObservation, &observation); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled worker-success context published authority: %v", err)
	}
}

func TestSuccessfulWorkerObservationRequiresLocalCompletion(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.RecordReceipt(42))

	if err = op.RecordWorkerExitContext(t.Context(), 42, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("successful worker without completion error = %v, want missing completion", err)
	}
	var observation contract.WorkerObservationRecord
	if err = readControlRecord(op.control, recordname.WorkerObservation, &observation); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("successful worker without completion published observation: %v", err)
	}
}

func TestMalformedWorkerObservationsFailClosed(t *testing.T) {
	for _, test := range []struct {
		name        string
		observation contract.WorkerObservationRecord
	}{
		{name: "success without completion digest", observation: contract.WorkerObservationRecord{SchemaVersion: task.SchemaVersion, State: "succeeded", NumericTaskID: 42}},
		{name: "failed with invalid completion digest", observation: contract.WorkerObservationRecord{SchemaVersion: task.SchemaVersion, State: "failed", NumericTaskID: 42, CompletionSHA256: "invalid"}},
		{name: "unknown state", observation: contract.WorkerObservationRecord{SchemaVersion: task.SchemaVersion, State: "unknown", NumericTaskID: 42}},
		{name: "wrong receipt", observation: contract.WorkerObservationRecord{SchemaVersion: task.SchemaVersion, State: "failed", NumericTaskID: 43}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, op := opfixture.Open(t, OpenOperation, "")
			permit, err := op.ClaimStart(time.Unix(101, 0))
			opfixture.Must(t, err)
			opfixture.Must(t, permit.Consume())
			opfixture.Must(t, op.RecordReceipt(42))
			test.observation.RequestSHA256 = op.Digest()
			if _, err = op.control.Put(recordname.WorkerObservation, test.observation); err != nil {
				t.Fatal(err)
			}
			if _, _, err = op.ReadWorkerResultContext(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("malformed observation error = %v, want evidence fault", err)
			}
		})
	}

	t.Run("wrong request", func(t *testing.T) {
		_, op := opfixture.Open(t, OpenOperation, "")
		permit, err := op.ClaimStart(time.Unix(101, 0))
		opfixture.Must(t, err)
		opfixture.Must(t, permit.Consume())
		opfixture.Must(t, op.RecordReceipt(42))
		_, err = op.control.Put(recordname.WorkerObservation, contract.WorkerObservationRecord{
			SchemaVersion: task.SchemaVersion,
			RequestSHA256: strings.Repeat("a", 64),
			NumericTaskID: 42,
			State:         "failed",
		})
		opfixture.Must(t, err)
		if _, _, err = op.ReadWorkerResultContext(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("wrong request observation error = %v, want evidence fault", err)
		}
	})
}

func TestWorkerObservationRequiresReceiptIdentity(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())

	if err = op.RecordWorkerExitContext(t.Context(), 42, false); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed worker without receipt error = %v, want missing receipt", err)
	}
	var observation contract.WorkerObservationRecord
	if err = readControlRecord(op.control, recordname.WorkerObservation, &observation); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing receipt published worker observation: %v", err)
	}
}
