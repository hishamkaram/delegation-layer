package completionread_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/prooffault"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// A visible result whose completion is missing, read beside a failed proof,
// carries the proof failure with the missing read. Callers classify absence
// over the whole error (task.RecordAbsent), so this is uncertain durability and
// never an incomplete inspection a caller could act on; once the proof
// recovers the same read is a plain absence.
func TestCompletedEvidenceIsNoWholeAbsenceBesideAFailedProof(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := opjournal.OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.Complete(contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0)))
	opfixture.Must(t, os.Remove(filepath.Join(store.Root, "inspections", op.Request().TaskID, recordname.Completion)))

	fault := &prooffault.Counted{Fail: 1}
	store.SetFaultInjector(fault)
	_, _, err = op.ReadCompletedContext(t.Context())
	store.SetFaultInjector(nil)
	if fault.Seen() == 0 || !errors.Is(err, prooferr.ErrUncertainDurability) || task.RecordAbsent(err) {
		t.Fatalf("missing completion beside a failed proof = %q after %d proofs; want uncertain durability, not an absence", err, fault.Seen())
	}
	if _, _, err = op.ReadCompletedContext(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("missing completion after the proof recovered = %v, want a plain absence", err)
	}
}
