package interruption

import (
	"context"
	"errors"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ClosureInterruption reports eligibility for a closure-proven
// interruption: the canonical native lifetime closed, and publication is then
// still unknown with no seal or outcome. The closure is read first: the
// guardian closes the lifetime only after its runner exited, and the runner
// seals and publishes before exiting, so publication read after the closure is
// final. Read in the other order, a runner that published and was closed
// between the two reads would look interrupted. Sealed work is collected
// rather than handed off. Queue state, elapsed deadlines, and stop-readiness
// shortcuts are never closure proof. An eligible closure returns its validated
// proof so callers can read the recorded termination cause. Callers keep their
// own runner-lease checks.
func ClosureInterruption(ctx context.Context, td *taskdir.TaskDir) (guardianclosure.ClosureProof, bool, error) {
	return closureInterruptionFrom(ctx, td, td)
}

// closureInterruptionFrom reads the closure through records, which production
// callers supply as the task itself.
func closureInterruptionFrom(ctx context.Context, td *taskdir.TaskDir, records guardianclosure.ClosureRecords) (guardianclosure.ClosureProof, bool, error) {
	proof, err := guardianclosure.ReadClosureProof(ctx, records)
	if errors.Is(err, guardianclosure.ErrProofPending) {
		return guardianclosure.ClosureProof{}, false, nil
	}
	if err != nil {
		return guardianclosure.ClosureProof{}, false, err
	}
	inspection, err := td.InspectContext(ctx)
	if err != nil || inspection.HasPublication() {
		return guardianclosure.ClosureProof{}, false, err
	}
	return proof, true, nil
}
