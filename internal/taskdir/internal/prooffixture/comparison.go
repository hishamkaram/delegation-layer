package prooffixture

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

// RequireComparison requires a disagreement decided from a read
// record to be released only once that read is proven: over a failed proof
// only uncertainty, then the evidence fault, bounded-read error kept when the
// saved record is oversized.
func RequireComparison(t *testing.T, label string, oversized bool, compare func() error, fail func() (clear func())) {
	t.Helper()
	clear := fail()
	err := compare()
	clear()
	causeassert.Reject(t, label, err, task.ErrEvidenceFault, controlrecord.ErrControlRecordTooBig)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("%s over an unproven read = %v; want uncertain durability, not a verdict", label, err)
	}
	err = compare()
	causeassert.Require(t, label, err, task.ErrEvidenceFault)
	if errors.Is(err, prooferr.ErrUncertainDurability) || oversized != errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("%s over a proven read = %v; want an evidence fault, oversized=%v", label, err, oversized)
	}
}
