package operation

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
)

// A record derived from earlier records of the same journal is written only
// after those records are proven: a failed proof is uncertain durability and
// the derived record is not linked.
func TestDerivedRecordsAreWrittenOnlyOverProvenPrerequisites(t *testing.T) {
	type derivation struct {
		prepare func(*testing.T, *Operation)
		record  string
		write   func(*Operation) error
	}
	claimStop := func(t *testing.T, op *Operation) {
		t.Helper()
		_, _, err := op.ClaimStop(op.Deadline())
		opfixture.Must(t, err)
	}
	cases := map[string]derivation{
		"worker observation over the receipt": {
			record: recordname.WorkerObservation,
			write:  func(op *Operation) error { return op.RecordWorkerExitContext(t.Context(), 42, false) },
		},
		"stop request over the receipt": {
			record: recordname.StopRequest,
			write: func(op *Operation) error {
				_, _, err := op.ClaimStop(op.Deadline())
				return err
			},
		},
		"stop reply over the stop request": {
			prepare: claimStop,
			record:  recordname.StopReply,
			write:   func(op *Operation) error { return op.RecordStopReplyContext(t.Context(), 42, "kill", true) },
		},
		"stop observation over the stop request": {
			prepare: claimStop,
			record:  recordname.StopObservation,
			write:   func(op *Operation) error { return op.RecordStopObservationContext(t.Context(), 42) },
		},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			store, request, binding := opfixture.New(t)
			op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
			opfixture.Must(t, err)
			t.Cleanup(func() { opfixture.Must(t, op.Close()) })
			opfixture.Must(t, op.RecordReceipt(42))
			if test.prepare != nil {
				test.prepare(t, op)
			}
			dir := filepath.Join(store.Root, "inspections", request.TaskID)
			journaltest.RequireProofBeforeEffect(t, store, dir, 0, filepath.Join(dir, test.record), func() error { return test.write(op) })
		})
	}
}
