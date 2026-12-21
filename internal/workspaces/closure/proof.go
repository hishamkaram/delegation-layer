// Package closure owns workspace operation closure evidence, fencing and native recovery.
package closure

import (
	"context"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

// ReportOperationProof projects an operation's closure into a workspace
// description. It commits nothing on the proof, so it keeps the passive
// reader. Recovery and fencing remain owned by the workspace coordinator.
func ReportOperationProof(ctx context.Context, operation *workspaceoperation.Operation) (guardianclosure.ClosureProof, error) {
	proof, err := guardianclosure.ReadAuxiliaryClosureProof(ctx, operation)
	return proof, pendingClosure(err)
}

// ReadDurableProof proves the closure an acting caller commits on: the
// records it rests on, native or the unlaunched fence, are proven durable,
// and a report handle is refused.
func ReadDurableProof(ctx context.Context, records guardianclosure.DurableAuxiliaryClosureRecords) (guardianclosure.ClosureProof, error) {
	durable, err := guardianclosure.ReadDurableAuxiliaryClosureProof(ctx, records)
	if err != nil {
		return guardianclosure.ClosureProof{}, pendingClosure(err)
	}
	return durable.Proof()
}

func pendingClosure(err error) error {
	if guardianclosure.ProofPendingOnly(err) {
		return workspace.ErrPending
	}
	return err
}

// ReadOperationProof proves an operation's existing closure for a caller that
// acts on it. It never recovers: workspace recovery retains its separate
// lifetime-owner lease and never runs under a queue identity lease.
func ReadOperationProof(ctx context.Context, operation *workspaceoperation.Operation) (guardianclosure.ClosureProof, error) {
	return ReadDurableProof(ctx, operation)
}
