package queuecleanup

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/custodypass"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Terminal task maintenance composition. Ownership:
//   - The elected private queue-maintenance owner owns optional row removal and
//     custody retry for a private supervisor. Pueue hands each capture to
//     ReleaseCustody outside bootstrap SH and queue identity.
//   - guardian.ReadDurableClosureProof and the exact recorded placement remain the
//     only release authority. Queue candidates, task-directory names, outcomes
//     and wake generations are discovery, never authority.
//   - A public status or collect of a private task never removes a row, binds
//     the supervisor for mutation, or releases custody. It reads its own task
//     and, for a positive remaining-work hint, persists one wake and starts the
//     existing independent owner.
//   - A validated saved external binding has no elected owner, so its public
//     observer keeps the synchronous custody retry.
//   - An ordinary private guardian removes no view after its run. It hands a
//     closed lifetime's custody to the elected owner through one durable full
//     wake and the existing launcher. Inspection and external guardians keep
//     their direct post-run release.

// ReleaseCustody is the application custody owner of one
// elected maintenance phase. Captured inspection candidates use the canonical
// inspection helper. The full-recovery phase has no candidates and reconciles
// ordinary task custody independently of queue rows, because a removed row, a
// lost callback or an unavailable queue must not strand a closed lifetime's
// views. Every task is attempted; faults are joined so the pass stays failed
// and a later full wake retries it.
func ReleaseCustody(ctx context.Context, root string, supervisor supervisorref.SupervisorRef, scope pueue.PrivateTerminalCustodyScope) error {
	return ReleaseCustodyWithReporter(ctx, root, supervisor, scope, nil)
}

func ReleaseCustodyWithReporter(ctx context.Context, root string, supervisor supervisorref.SupervisorRef, scope pueue.PrivateTerminalCustodyScope, report func(error)) error {
	err := WithReporter(report).ReleaseInspectionCustody(ctx, root, supervisor, scope.Candidates)
	if !scope.Full {
		return err
	}
	return errors.Join(err, custodypass.ReleaseClosed(ctx, root, report))
}
